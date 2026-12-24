package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"minicage/internal/proxy"
)

// SystemProxy is the HTTPS proxy macOS is set to use, if any.
func SystemProxy() (proxy.Proxy, bool) {
	out, err := exec.Command("/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return proxy.Proxy{}, false
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(line, " : "); ok {
			values[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	port, err := strconv.Atoi(values["HTTPSPort"])
	if values["HTTPSEnable"] != "1" || values["HTTPSProxy"] == "" || err != nil {
		return proxy.Proxy{}, false
	}
	return proxy.Proxy{Scheme: "http", Host: values["HTTPSProxy"], Port: port}, true
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// network is the way out of one environment: mihomo, and for the
// environment's own proxy the bridge behind it.
type network struct {
	address string // mihomo's mixed port
	mihomo  *exec.Cmd
	exited  chan struct{}
	bridge  *proxy.Bridge
}

func (n *network) close() {
	if n.mihomo != nil {
		n.mihomo.Process.Kill()
		<-n.exited
	}
	if n.bridge != nil {
		n.bridge.Close()
	}
}

// startNetwork runs mihomo for the environment in dir. setting is the
// environment's proxy, "" for the system's.
func startNetwork(dir, setting string) (*network, error) {
	n := &network{}
	var out proxy.Proxy
	if setting == "" {
		system, ok := SystemProxy()
		if !ok {
			return nil, errors.New("没有系统代理，请为环境填写代理")
		}
		// Passed by name: the system proxy's own rules go by domain.
		out = system
	} else {
		upstream, err := proxy.Parse(setting, "")
		if err != nil {
			return nil, err
		}
		if n.bridge, err = proxy.NewBridge(upstream); err != nil {
			return nil, err
		}
		out = proxy.Proxy{Scheme: "socks5", Host: "127.0.0.1", Port: n.bridge.Port()}
	}
	port, err := freePort()
	if err != nil {
		n.close()
		return nil, err
	}
	node := map[string]any{"name": "exit", "type": out.Scheme, "server": out.Host, "port": out.Port, "udp": false}
	if out.User != "" {
		node["username"], node["password"] = out.User, out.Pass
	}
	// JSON is YAML too.
	config, _ := json.Marshal(map[string]any{
		"mixed-port": port, "bind-address": "127.0.0.1", "allow-lan": false,
		"mode": "rule", "log-level": "warning", "ipv6": false,
		"profile": map[string]any{"store-selected": false},
		"proxies": []any{node},
		"rules":   []string{"MATCH,exit"},
	})
	home := filepath.Join(dir, "mihomo")
	if err := os.MkdirAll(home, 0o700); err != nil {
		n.close()
		return nil, err
	}
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		n.close()
		return nil, err
	}
	log, err := os.Create(filepath.Join(home, "mihomo.log"))
	if err != nil {
		n.close()
		return nil, err
	}
	mihomo, _ := mihomoPath()
	cmd := exec.Command(mihomo, "-d", home, "-f", path)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		n.close()
		return nil, err
	}
	log.Close()
	n.mihomo, n.exited = cmd, make(chan struct{})
	go func() { cmd.Wait(); close(n.exited) }()
	n.address = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for range 100 {
		if c, err := net.DialTimeout("tcp", n.address, 100*time.Millisecond); err == nil {
			c.Close()
			return n, nil
		}
		select {
		case <-n.exited:
			n.mihomo = nil
			n.close()
			return nil, errors.New("mihomo 启动失败")
		case <-time.After(100 * time.Millisecond):
		}
	}
	n.close()
	return nil, errors.New("mihomo 启动超时")
}

// Result is what a proxy test found.
type Result struct {
	Country string
	Latency time.Duration
}

// Test reaches claude.ai through the proxy the way an environment would.
func Test(ctx context.Context, setting string) (Result, error) {
	transport := &http.Transport{DisableKeepAlives: true}
	if setting == "" {
		system, ok := SystemProxy()
		if !ok {
			return Result{}, errors.New("没有系统代理")
		}
		u, _ := url.Parse(system.String())
		transport.Proxy = http.ProxyURL(u)
	} else {
		upstream, err := proxy.Parse(setting, "")
		if err != nil {
			return Result{}, err
		}
		bridge, err := proxy.NewBridge(upstream)
		if err != nil {
			return Result{}, err
		}
		defer bridge.Close()
		transport.DialContext = func(ctx context.Context, _, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			n, _ := strconv.Atoi(port)
			return bridge.Dial(ctx, host, n)
		}
	}
	client := &http.Client{Transport: transport, Timeout: 25 * time.Second}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://claude.ai/cdn-cgi/trace", nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("User-Agent", "curl/8")
	res, err := client.Do(req)
	if err != nil {
		var unwrapped *url.Error
		if errors.As(err, &unwrapped) {
			err = unwrapped.Err
		}
		return Result{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil {
		return Result{}, err
	}
	for _, line := range strings.Split(string(body), "\n") {
		if country, ok := strings.CutPrefix(line, "loc="); ok {
			return Result{country, time.Since(start)}, nil
		}
	}
	return Result{}, errors.New("claude.ai 返回异常")
}
