package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func echo(t *testing.T) string {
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
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	return l.Addr().String()
}

func say(address string) (net.Conn, error) {
	c, err := net.Dial("tcp", address)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write([]byte("x")); err != nil {
		return c, err
	}
	_, err = io.ReadFull(c, make([]byte, 1))
	return c, err
}

func TestGuard(t *testing.T) {
	settle = 0
	door, err := newGate(echo(t))
	if err != nil {
		t.Fatal(err)
	}
	defer door.close()
	country, failure := "US", error(nil)
	file := filepath.Join(t.TempDir(), "hold")
	g := newGuard(file, door, func(context.Context) (string, error) { return country, failure })
	g.country = "US"
	why := func() string { raw, _ := os.ReadFile(file); return string(raw) }

	open, err := say(door.address())
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	g.down(time.Now())
	if why() != HoldOffline {
		t.Fatalf("held for %q", why())
	}
	// What was open is cut, and nothing new passes.
	open.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := open.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("an open connection survived: %v", err)
	}
	if _, err := say(door.address()); err == nil {
		t.Fatal("a new connection passed a shut gate")
	}

	failure = errors.New("down")
	g.resume()
	if why() != HoldAgain {
		t.Fatalf("still down: %q", why())
	}
	failure, country = nil, "DE"
	g.resume()
	if why() != "moved US DE" {
		t.Fatalf("moved: %q", why())
	}
	country = "US"
	g.resume()
	if why() != "" || g.isHeld() {
		t.Fatalf("not resumed: %q", why())
	}
	if _, err := say(door.address()); err != nil {
		t.Fatalf("gate stayed shut: %v", err)
	}
	// An attempt from before going on again is old news.
	g.down(before)
	if g.isHeld() {
		t.Fatal("held by a stale failure")
	}
}

func TestGuardWatches(t *testing.T) {
	door, err := newGate(echo(t))
	if err != nil {
		t.Fatal(err)
	}
	defer door.close()
	file := filepath.Join(t.TempDir(), "hold")
	g := newGuard(file, door, func(context.Context) (string, error) { return "", errors.New("down") })
	done := make(chan struct{})
	defer close(done)
	go g.watch(done, nil)
	g.doubt()
	for range 100 {
		if raw, _ := os.ReadFile(file); strings.HasPrefix(string(raw), HoldOffline) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("a failed check did not hold")
}
