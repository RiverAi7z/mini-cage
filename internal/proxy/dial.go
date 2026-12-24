package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// ErrProxy marks a failure of the proxy itself, not of the site asked for.
var ErrProxy = errors.New("代理不可用")

type unreachable struct{ error }

func (unreachable) Is(target error) bool { return target == ErrProxy }

// Dial opens a connection to host:port through the proxy. host may be an IP
// address, which is what keeps the proxy from seeing which site it carries.
func (p Proxy) Dial(ctx context.Context, host string, port int) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", p.Address())
	if err != nil {
		return nil, unreachable{fmt.Errorf("连接代理失败: %w", err)}
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(20 * time.Second)
	}
	c.SetDeadline(deadline)
	var conn net.Conn = c
	if p.Scheme == "http" {
		conn, err = p.connectHTTP(c, host, port)
	} else {
		err = p.connectSOCKS(c, host, port)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return conn, nil
}

func (p Proxy) connectSOCKS(c net.Conn, host string, port int) error {
	method := byte(0)
	if p.User != "" {
		method = 2
	}
	if _, err := c.Write([]byte{5, 1, method}); err != nil {
		return err
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(c, reply); err != nil {
		return unreachable{fmt.Errorf("代理无响应: %w", err)}
	}
	if reply[0] != 5 || reply[1] != method {
		return errors.New("代理不是 SOCKS5，或不接受此认证方式")
	}
	if method == 2 {
		msg := append([]byte{1, byte(len(p.User))}, p.User...)
		msg = append(append(msg, byte(len(p.Pass))), p.Pass...)
		if _, err := c.Write(msg); err != nil {
			return err
		}
		if _, err := io.ReadFull(c, reply); err != nil || reply[1] != 0 {
			return unreachable{errors.New("代理认证失败")}
		}
	}
	req := []byte{5, 1, 0}
	if a, err := netip.ParseAddr(host); err == nil {
		a = a.Unmap()
		if a.Is4() {
			b := a.As4()
			req = append(append(req, 1), b[:]...)
		} else {
			b := a.As16()
			req = append(append(req, 4), b[:]...)
		}
	} else {
		if len(host) > 255 {
			return errors.New("域名过长")
		}
		req = append(append(req, 3, byte(len(host))), host...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := c.Write(req); err != nil {
		return err
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(c, head); err != nil {
		return fmt.Errorf("代理中断: %w", err)
	}
	if head[1] != 0 {
		return fmt.Errorf("代理拒绝连接 (SOCKS %d)", head[1])
	}
	var rest int
	switch head[3] {
	case 1:
		rest = 4 + 2
	case 4:
		rest = 16 + 2
	case 3:
		n := make([]byte, 1)
		if _, err := io.ReadFull(c, n); err != nil {
			return err
		}
		rest = int(n[0]) + 2
	default:
		return errors.New("代理响应无效")
	}
	_, err := io.ReadFull(c, make([]byte, rest))
	return err
}

// buffered keeps the bytes read past the CONNECT response.
type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b buffered) CloseWrite() error {
	if t, ok := b.Conn.(*net.TCPConn); ok {
		return t.CloseWrite()
	}
	return b.Conn.Close()
}

func (p Proxy) connectHTTP(c net.Conn, host string, port int) (net.Conn, error) {
	target := net.JoinHostPort(host, fmt.Sprint(port))
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if p.User != "" {
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(p.User+":"+p.Pass)) + "\r\n"
	}
	if _, err := c.Write([]byte(req + "\r\n")); err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, fmt.Errorf("代理无响应: %w", err)
	}
	if res.StatusCode == http.StatusProxyAuthRequired {
		return nil, unreachable{errors.New("代理认证失败")}
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("代理拒绝连接 (HTTP %d)", res.StatusCode)
	}
	return buffered{c, r}, nil
}
