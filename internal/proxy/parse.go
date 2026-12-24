// Package proxy parses the upstream proxy of an environment and dials through it.
package proxy

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Proxy is an upstream SOCKS5 or HTTP (CONNECT) proxy.
type Proxy struct {
	Scheme string // "socks5" or "http"
	Host   string
	Port   int
	User   string
	Pass   string
}

var ErrFormat = errors.New("无法识别的代理格式")

var domain = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*\.?$`)

func hostOK(s string) bool {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Zone() == ""
	}
	// All digits and dots but not an address: a mistyped IP, not a name.
	return len(s) <= 253 && domain.MatchString(s) && strings.Trim(s, "0123456789.") != ""
}

func portOf(s string) (int, bool) {
	p, err := strconv.Atoi(s)
	return p, err == nil && p > 0 && p < 65536
}

// hostPort reads "host:port" or "[v6]:port".
func hostPort(s string) (string, int, bool) {
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, false
	}
	n, ok := portOf(p)
	return h, n, ok && hostOK(h)
}

// Parse reads a proxy in any of the forms
//
//	socks5://[user:pass@]host:port   http://[user:pass@]host:port
//	host:port:user:pass   host:port@user:pass
//	user:pass:host:port   user:pass@host:port   host:port
//
// scheme is used for the forms that name none.
func Parse(input, scheme string) (Proxy, error) {
	s := strings.TrimSpace(input)
	if scheme != "http" {
		scheme = "socks5"
	}
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return Proxy{}, ErrFormat
	}
	if i := strings.Index(s, "://"); i >= 0 {
		return parseURL(s)
	}
	done := func(host string, port int, user, pass string) (Proxy, error) {
		if len(user) > 255 || len(pass) > 255 {
			return Proxy{}, ErrFormat
		}
		return Proxy{scheme, host, port, user, pass}, nil
	}
	if h, p, ok := hostPort(s); ok && !strings.Contains(s, "@") {
		return done(h, p, "", "")
	}

	// An '@' splits the address from the credentials, in either order.
	type form struct {
		host, user, pass string
		port             int
	}
	var forms []form
	add := func(address, credentials string) {
		h, p, ok := hostPort(address)
		u, w, found := strings.Cut(credentials, ":")
		if ok && found && u != "" {
			forms = append(forms, form{h, u, w, p})
		}
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		add(s[i+1:], s[:i]) // user:pass@host:port
	}
	if i := strings.Index(s, "@"); i >= 0 {
		add(s[:i], s[i+1:]) // host:port@user:pass
	}
	if len(forms) == 0 {
		// host:port:user:pass, where the password may hold colons.
		if strings.HasPrefix(s, "[") {
			if end := strings.Index(s, "]:"); end > 1 {
				parts := strings.SplitN(s[end+2:], ":", 3)
				if p, ok := portOf(parts[0]); ok && len(parts) == 3 && hostOK(s[1:end]) && parts[1] != "" {
					return done(s[1:end], p, parts[1], parts[2])
				}
			}
		}
		if parts := strings.SplitN(s, ":", 4); len(parts) == 4 {
			if p, ok := portOf(parts[1]); ok && hostOK(parts[0]) && parts[2] != "" {
				forms = append(forms, form{parts[0], parts[2], parts[3], p})
			}
		}
		// user:pass:host:port
		if parts := strings.Split(s, ":"); len(parts) >= 4 {
			n := len(parts)
			if p, ok := portOf(parts[n-1]); ok && hostOK(parts[n-2]) && parts[0] != "" {
				forms = append(forms, form{parts[n-2], parts[0], strings.Join(parts[1:n-2], ":"), p})
			}
		}
	}
	if len(forms) == 0 {
		return Proxy{}, ErrFormat
	}
	// Where two readings fit, the one whose host has a dot is the address.
	best := forms[0]
	for _, f := range forms {
		if strings.Contains(f.host, ".") {
			best = f
			break
		}
	}
	return done(best.host, best.port, best.user, best.pass)
}

func parseURL(s string) (Proxy, error) {
	u, err := url.Parse(s)
	if err != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return Proxy{}, ErrFormat
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "socks5h" || scheme == "socks" {
		scheme = "socks5"
	}
	port, ok := portOf(u.Port())
	if (scheme != "socks5" && scheme != "http") || !ok || !hostOK(u.Hostname()) {
		return Proxy{}, ErrFormat
	}
	p := Proxy{Scheme: scheme, Host: u.Hostname(), Port: port}
	if u.User != nil {
		p.User = u.User.Username()
		p.Pass, _ = u.User.Password()
	}
	return p, nil
}

// Address is "host:port".
func (p Proxy) Address() string { return net.JoinHostPort(p.Host, strconv.Itoa(p.Port)) }

// String is the URL form, which Parse reads back.
func (p Proxy) String() string {
	u := url.URL{Scheme: p.Scheme, Host: p.Address()}
	if p.User != "" {
		u.User = url.UserPassword(p.User, p.Pass)
	}
	return u.String()
}
