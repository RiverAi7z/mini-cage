package engine

// An environment is held the moment its way out fails: nothing passes the gate
// and the machine is paused, until the user asks to go on and a check agrees.
// There is no other way out of the guest, so nothing gets around a dead proxy
// in the meantime either.

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"minicage/internal/store"
)

// Why an environment is held, as written to the file "hold" in its folder.
// The manager and the machine's window put it into words.
const (
	HoldOffline  = "offline"       // the proxy or the network is gone
	HoldAgain    = "offline again" // and still was when asked to go on
	HoldChecking = "checking"
	HoldMoved    = "moved" // followed by the two countries
)

const (
	probeEvery = time.Second
	// A kept connection is replaced this often: a new one may leave elsewhere.
	probeRenew = 30 * time.Second
)

// Between waking the machine and opening the gate, for its clock to catch up.
var settle = 1500 * time.Millisecond

var probeURL = "https://1.1.1.1/cdn-cgi/trace"

// gate is the one door between the guest and mihomo.
type gate struct {
	listener net.Listener
	target   string

	mu    sync.Mutex
	shut  bool
	conns map[net.Conn]bool
}

func newGate(target string) (*gate, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g := &gate{listener: l, target: target, conns: map[net.Conn]bool{}}
	go g.serve()
	return g, nil
}

func (g *gate) address() string { return g.listener.Addr().String() }

func (g *gate) serve() {
	for {
		c, err := g.listener.Accept()
		if err != nil {
			return
		}
		go g.pass(c)
	}
}

// keep registers a connection to be cut with the gate, unless it is shut.
func (g *gate) keep(c net.Conn) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.shut {
		c.Close()
		return false
	}
	g.conns[c] = true
	return true
}

func (g *gate) drop(c net.Conn) {
	g.mu.Lock()
	delete(g.conns, c)
	g.mu.Unlock()
	c.Close()
}

func (g *gate) pass(in net.Conn) {
	if !g.keep(in) {
		return
	}
	defer g.drop(in)
	out, err := net.DialTimeout("tcp", g.target, 5*time.Second)
	if err != nil || !g.keep(out) {
		return
	}
	defer g.drop(out)
	var both sync.WaitGroup
	for _, way := range [][2]net.Conn{{out, in}, {in, out}} {
		both.Go(func() {
			io.Copy(way[0], way[1])
			if t, ok := way[0].(*net.TCPConn); ok {
				t.CloseWrite()
			}
		})
	}
	both.Wait()
}

// block cuts every connection and lets no new one through.
func (g *gate) block() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut = true
	for c := range g.conns {
		c.Close()
	}
}

func (g *gate) allow() {
	g.mu.Lock()
	g.shut = false
	g.mu.Unlock()
}

func (g *gate) close() {
	g.listener.Close()
	g.block()
}

// probe asks through mihomo, the way the guest goes, which country that is.
type probe struct {
	transport *http.Transport
	renewed   time.Time
}

func newProbe(mihomo string) *probe {
	return &probe{transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: mihomo})}}
}

func (p *probe) check(ctx context.Context) (string, error) {
	if time.Since(p.renewed) > probeRenew {
		p.transport.CloseIdleConnections()
		p.renewed = time.Now()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "curl/8")
	res, err := p.transport.RoundTrip(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		if country, ok := strings.CutPrefix(line, "loc="); ok {
			return country, nil
		}
	}
	return "", nil
}

type guard struct {
	file    string // says why, while the environment is held
	gate    *gate
	check   func(context.Context) (string, error)
	country string        // the exit's at the start
	changed chan struct{} // the machine's window should look at file
	suspect chan struct{} // check now
	// How long a check waits for an answer before it counts as none.
	patience time.Duration

	mu     sync.Mutex
	held   bool
	opened time.Time
}

func newGuard(file string, gate *gate, check func(context.Context) (string, error)) *guard {
	return &guard{file: file, gate: gate, check: check, patience: store.DefaultPatience * time.Second,
		changed: make(chan struct{}, 1), suspect: make(chan struct{}, 1)}
}

func (g *guard) isHeld() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.held
}

// say records why the environment is held, or with "" that it no longer is.
// The caller holds mu.
func (g *guard) say(why string) {
	if why == "" {
		os.Remove(g.file)
	} else {
		os.WriteFile(g.file+".tmp", []byte(why), 0o600)
		os.Rename(g.file+".tmp", g.file)
	}
	select {
	case g.changed <- struct{}{}:
	default:
	}
}

func (g *guard) hold(why string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.held {
		g.held = true
		g.gate.block()
		g.say(why)
	}
}

// down hears that a connection attempt made at since did not reach the proxy.
// One left over from before the environment went on again says nothing.
func (g *guard) down(since time.Time) {
	g.mu.Lock()
	stale := since.Before(g.opened)
	g.mu.Unlock()
	if !stale {
		g.hold(HoldOffline)
	}
}

func (g *guard) doubt() {
	select {
	case g.suspect <- struct{}{}:
	default:
	}
}

// verify is "" when the way out is as it should be.
func (g *guard) verify() string {
	ctx, cancel := context.WithTimeout(context.Background(), g.patience)
	defer cancel()
	country, err := g.check(ctx)
	switch {
	case err != nil:
		return HoldOffline
	case g.country != "" && country != "" && country != g.country:
		return HoldMoved + " " + g.country + " " + country
	}
	return ""
}

// resume goes on if the way out allows it.
func (g *guard) resume() {
	if !g.isHeld() {
		return
	}
	g.mu.Lock()
	g.say(HoldChecking)
	g.mu.Unlock()
	why := g.verify()
	g.mu.Lock()
	if why == HoldOffline {
		why = HoldAgain
	}
	if why == "" {
		g.held, g.opened = false, time.Now()
	}
	g.say(why)
	g.mu.Unlock()
	if why != "" {
		return
	}
	time.Sleep(settle)
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.held {
		g.gate.allow()
	}
}

// watch checks the way out until done, and goes on when asked to.
func (g *guard) watch(done <-chan struct{}, asked <-chan os.Signal) {
	tick := time.NewTicker(probeEvery)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-asked:
			g.resume()
			continue
		case <-g.suspect:
		case <-tick.C:
		}
		if !g.isHeld() {
			if why := g.verify(); why != "" {
				g.hold(why)
			}
		}
	}
}
