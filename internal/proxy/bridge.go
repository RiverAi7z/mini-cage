package proxy

// The bridge keeps an upstream proxy from filtering by domain name, as
// proxymanager does: names are resolved with DNS over HTTPS through the
// proxy itself, and the proxy is only ever asked for IP addresses.
//
//	mihomo -> bridge (SOCKS5 on loopback) -> upstream

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

var dohServers = []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"}

type answer struct {
	ips     []netip.Addr
	expires time.Time
}

// Bridge is a loopback SOCKS5 server in front of an upstream proxy.
type Bridge struct {
	upstream Proxy
	listener net.Listener
	client   *http.Client
	servers  []string

	mu      sync.Mutex
	cache   map[string]answer
	down    func(since time.Time)
	suspect func()
}

// Watch has the bridge report connections it could not make: down when the
// proxy itself failed, with when that attempt began, suspect otherwise.
func (b *Bridge) Watch(down func(since time.Time), suspect func()) {
	b.mu.Lock()
	b.down, b.suspect = down, suspect
	b.mu.Unlock()
}

func (b *Bridge) report(since time.Time, err error) {
	b.mu.Lock()
	down, suspect := b.down, b.suspect
	b.mu.Unlock()
	switch {
	case errors.Is(err, ErrProxy) && down != nil:
		down(since)
	case suspect != nil:
		suspect()
	}
}

// NewBridge starts a bridge on a free loopback port.
func NewBridge(upstream Proxy) (*Bridge, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := newBridge(upstream, l, dohServers, nil)
	go b.serve()
	return b, nil
}

func newBridge(upstream Proxy, l net.Listener, servers []string, tlsConfig *tls.Config) *Bridge {
	b := &Bridge{upstream: upstream, listener: l, servers: servers, cache: map[string]answer{}}
	b.client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig:   tlsConfig,
		ForceAttemptHTTP2: true,
		IdleConnTimeout:   60 * time.Second,
		DialContext:       DialContext(upstream.Dial),
	}}
	return b
}

// Port is where the bridge listens on 127.0.0.1.
func (b *Bridge) Port() int { return b.listener.Addr().(*net.TCPAddr).Port }

func (b *Bridge) Close() error {
	// Or the connections kept for name lookups outlive the bridge.
	b.client.CloseIdleConnections()
	return b.listener.Close()
}

// DialContext fits dial to what an http.Transport asks for.
func DialContext(dial func(ctx context.Context, host string, port int) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		n, _ := strconv.Atoi(port)
		return dial(ctx, host, n)
	}
}

func (b *Bridge) serve() {
	for {
		c, err := b.listener.Accept()
		if err != nil {
			return
		}
		go b.handle(c)
	}
}

func readRequest(c net.Conn) (host string, port int, err error) {
	head := make([]byte, 2)
	if _, err = io.ReadFull(c, head); err != nil || head[0] != 5 {
		return "", 0, errors.New("not socks5")
	}
	if _, err = io.ReadFull(c, make([]byte, head[1])); err != nil {
		return "", 0, err
	}
	if _, err = c.Write([]byte{5, 0}); err != nil {
		return "", 0, err
	}
	req := make([]byte, 4)
	if _, err = io.ReadFull(c, req); err != nil || req[1] != 1 {
		return "", 0, errors.New("only CONNECT")
	}
	var size int
	switch req[3] {
	case 1:
		size = 4
	case 4:
		size = 16
	case 3:
		n := make([]byte, 1)
		if _, err = io.ReadFull(c, n); err != nil {
			return "", 0, err
		}
		size = int(n[0])
	default:
		return "", 0, errors.New("bad address type")
	}
	buf := make([]byte, size+2)
	if _, err = io.ReadFull(c, buf); err != nil {
		return "", 0, err
	}
	if req[3] == 3 {
		host = string(buf[:size])
	} else {
		a, _ := netip.AddrFromSlice(buf[:size])
		host = a.String()
	}
	return host, int(buf[size])<<8 | int(buf[size+1]), nil
}

func (b *Bridge) handle(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	host, port, err := readRequest(c)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	since := time.Now()
	up, err := b.Dial(ctx, host, port)
	if err != nil {
		b.report(since, err)
		c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	c.SetDeadline(time.Time{})
	splice(c, up)
}

// Dial reaches host:port through the upstream, by address when the name resolves.
func (b *Bridge) Dial(ctx context.Context, host string, port int) (net.Conn, error) {
	if _, err := netip.ParseAddr(host); err == nil {
		return b.upstream.Dial(ctx, host, port)
	}
	ips, err := b.Resolve(ctx, host)
	if err != nil {
		// No A record to be had: ask by name, as a proxy normally is.
		return b.upstream.Dial(ctx, host, port)
	}
	var last error
	for i, ip := range ips {
		if i == 3 {
			break
		}
		c, err := b.upstream.Dial(ctx, ip.String(), port)
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

// Resolve looks a name up with DNS over HTTPS through the upstream.
func (b *Bridge) Resolve(ctx context.Context, name string) ([]netip.Addr, error) {
	b.mu.Lock()
	a, ok := b.cache[name]
	b.mu.Unlock()
	if ok && time.Now().Before(a.expires) {
		return a.ips, nil
	}
	fqdn, err := dnsmessage.NewName(name + ".")
	if err != nil {
		return nil, err
	}
	query, err := (&dnsmessage.Message{
		Header:    dnsmessage.Header{RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: fqdn, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}).Pack()
	if err != nil {
		return nil, err
	}
	var last error
	for _, server := range b.servers {
		ips, ttl, err := b.ask(ctx, server, query)
		if err != nil {
			last = err
			continue
		}
		ttl = min(max(ttl, 30*time.Second), 10*time.Minute)
		b.mu.Lock()
		b.cache[name] = answer{ips, time.Now().Add(ttl)}
		b.mu.Unlock()
		return ips, nil
	}
	return nil, last
}

func (b *Bridge) ask(ctx context.Context, server string, query []byte) ([]netip.Addr, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server, bytes.NewReader(query))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	res, err := b.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil || res.StatusCode != http.StatusOK {
		return nil, 0, errors.New("DNS 查询失败")
	}
	var msg dnsmessage.Message
	if err := msg.Unpack(body); err != nil {
		return nil, 0, err
	}
	var ips []netip.Addr
	ttl := uint32(600)
	for _, rr := range msg.Answers {
		if record, ok := rr.Body.(*dnsmessage.AResource); ok {
			ip := netip.AddrFrom4(record.A)
			// Never follow a name into the proxy's own private network.
			if ip.IsGlobalUnicast() && !ip.IsPrivate() {
				ips = append(ips, ip)
				ttl = min(ttl, rr.Header.TTL)
			}
		}
	}
	if len(ips) == 0 {
		return nil, 0, errors.New("没有可用的地址")
	}
	return ips, time.Duration(ttl) * time.Second, nil
}

type closeWriter interface{ CloseWrite() error }

func splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	half := func(dst, src net.Conn) {
		io.Copy(dst, src)
		if w, ok := dst.(closeWriter); ok {
			w.CloseWrite()
		} else {
			dst.Close()
		}
		done <- struct{}{}
	}
	go half(a, b)
	go half(b, a)
	<-done
	// One side is finished; give the other a while to drain.
	select {
	case <-done:
	case <-time.After(30 * time.Second):
	}
}
