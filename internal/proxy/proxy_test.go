package proxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestParse(t *testing.T) {
	want := Proxy{"socks5", "proxy.example.com", 1080, "alice", "s3cret"}
	for _, in := range []string{
		"proxy.example.com:1080:alice:s3cret",
		"proxy.example.com:1080@alice:s3cret",
		"alice:s3cret:proxy.example.com:1080",
		"alice:s3cret@proxy.example.com:1080",
		"socks5://alice:s3cret@proxy.example.com:1080",
		"socks5h://alice:s3cret@proxy.example.com:1080",
		"  proxy.example.com:1080:alice:s3cret \n",
	} {
		got, err := Parse(in, "socks5")
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %+v, %v", in, got, err)
		}
	}
	cases := []struct {
		in, scheme string
		want       Proxy
	}{
		{"10.0.0.1:8080", "http", Proxy{"http", "10.0.0.1", 8080, "", ""}},
		{"http://u:p@10.0.0.1:8080", "socks5", Proxy{"http", "10.0.0.1", 8080, "u", "p"}},
		{"10.0.0.1:1080:user:pa:ss", "", Proxy{"socks5", "10.0.0.1", 1080, "user", "pa:ss"}},
		{"user:p@ss@10.0.0.1:1080", "", Proxy{"socks5", "10.0.0.1", 1080, "user", "p@ss"}},
		// A numeric password must not be taken for a port.
		{"gate.io.net:7000:customer:12345", "", Proxy{"socks5", "gate.io.net", 7000, "customer", "12345"}},
		{"customer:12345:gate.io.net:7000", "", Proxy{"socks5", "gate.io.net", 7000, "customer", "12345"}},
		{"customer:12345@gate.io.net:7000", "", Proxy{"socks5", "gate.io.net", 7000, "customer", "12345"}},
		{"gate.io.net:7000@customer:12345", "", Proxy{"socks5", "gate.io.net", 7000, "customer", "12345"}},
		{"[2001:db8::1]:1080:u:p", "", Proxy{"socks5", "2001:db8::1", 1080, "u", "p"}},
	}
	for _, c := range cases {
		got, err := Parse(c.in, c.scheme)
		if err != nil || got != c.want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
		again, err := Parse(got.String(), "")
		if err != nil || again != got {
			t.Errorf("round trip of %q: %+v, %v", got.String(), again, err)
		}
	}
	for _, in := range []string{"", "host", "host:99999", "a:b:c:d", "ftp://h.com:1", "h.com:80:u", "1.2.3:80", "h .com:80"} {
		if got, err := Parse(in, ""); err == nil {
			t.Errorf("Parse(%q) accepted as %+v", in, got)
		}
	}
}

// upstream is a proxy that records what it is asked for and connects
// everything to one local server.
type upstream struct {
	mu    sync.Mutex
	asked []string
	web   string
}

func (u *upstream) serve(t *testing.T, scheme string) Proxy {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go u.handle(c, scheme)
		}
	}()
	return Proxy{Scheme: scheme, Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port}
}

func (u *upstream) handle(c net.Conn, scheme string) {
	defer c.Close()
	var target string
	if scheme == "socks5" {
		host, port, err := readRequest(c)
		if err != nil {
			return
		}
		target = net.JoinHostPort(host, strconv.Itoa(port))
		c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	} else {
		buf := make([]byte, 4096)
		n, _ := c.Read(buf)
		fields := strings.Fields(string(buf[:n]))
		if len(fields) < 2 {
			return
		}
		target = fields[1]
		io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
	}
	u.mu.Lock()
	u.asked = append(u.asked, target)
	u.mu.Unlock()
	w, err := net.Dial("tcp", u.web)
	if err != nil {
		return
	}
	defer w.Close()
	splice(c, w)
}

func TestBridgeAsksUpstreamByAddressOnly(t *testing.T) {
	// One TLS server stands for both the DoH resolver and the website.
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dns-query" {
			io.WriteString(w, "site")
			return
		}
		body, _ := io.ReadAll(r.Body)
		var q dnsmessage.Message
		if q.Unpack(body) != nil {
			w.WriteHeader(400)
			return
		}
		q.Response = true
		q.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: q.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.AResource{A: netip.MustParseAddr("93.184.215.14").As4()},
		}}
		out, _ := q.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(out)
	}))
	defer web.Close()

	for _, scheme := range []string{"socks5", "http"} {
		t.Run(scheme, func(t *testing.T) {
			up := &upstream{web: web.Listener.Addr().String()}
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			tlsConfig := web.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
			tlsConfig.ServerName = "example.com"
			b := newBridge(up.serve(t, scheme), l, []string{"https://1.1.1.1/dns-query"}, tlsConfig)
			go b.serve()
			defer b.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c, err := Proxy{Scheme: "socks5", Host: "127.0.0.1", Port: b.Port()}.Dial(ctx, "locked.example.org", 443)
			if err != nil {
				t.Fatal(err)
			}
			c.Close()
			up.mu.Lock()
			defer up.mu.Unlock()
			for _, a := range up.asked {
				host, _, _ := net.SplitHostPort(a)
				if _, err := netip.ParseAddr(host); err != nil {
					t.Errorf("upstream was asked for a name: %s", a)
				}
			}
			if len(up.asked) < 2 || up.asked[len(up.asked)-1] != "93.184.215.14:443" {
				t.Errorf("asked %v", up.asked)
			}
		})
	}
}
