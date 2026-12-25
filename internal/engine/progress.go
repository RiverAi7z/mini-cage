package engine

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"minicage/internal/store"
)

// How far a start has got is made of what can be seen: bytes downloaded, apt's
// own count, and the steps the guest says it has reached.

// progress is one environment's way to running, from 0 to 100. It only goes
// forward.
type progress struct {
	id      string
	mu      sync.Mutex
	stage   string
	percent float64
}

func (p *progress) set(stage string, percent float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	percent = max(min(percent, 99), p.percent)
	if stage == p.stage && int(percent) == int(p.percent) {
		p.percent = percent
		return
	}
	p.stage, p.percent = stage, percent
	writeStatus(p.id, Status{Stage: stage, Percent: int(percent)})
	// The machine's window reads it here.
	os.WriteFile(filepath.Join(store.EnvDir(p.id), "ctl", "percent"), []byte(strconv.Itoa(int(percent))), 0o644)
}

// watch calls read now and then until the returned function is called.
func watch(read func()) (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		for {
			read()
			select {
			case <-done:
				return
			case <-time.After(400 * time.Millisecond):
			}
		}
	}()
	return func() { close(done); <-finished }
}

func word(path string) string {
	raw, _ := os.ReadFile(path)
	return strings.TrimSpace(string(raw))
}

// apt reads the last line of apt's status file: "dlstatus:1:42.5:..." while
// downloading, "pmstatus:name:80.0:..." while installing. from and to are the
// span of the whole the two cover, downloading being the first part of it.
func apt(path string, from, to float64) float64 {
	f, err := os.Open(path)
	if err != nil {
		return from
	}
	defer f.Close()
	if end, err := f.Seek(0, io.SeekEnd); err == nil {
		f.Seek(max(0, end-4096), io.SeekStart)
	}
	raw, _ := io.ReadAll(f)
	lines := strings.Split(string(raw), "\n")
	// The last piece is empty, or still being written.
	for i := len(lines) - 2; i >= 0; i-- {
		fields := strings.SplitN(lines[i], ":", 4)
		if len(fields) < 3 {
			continue
		}
		done, err := strconv.ParseFloat(fields[2], 64)
		if err != nil {
			continue
		}
		middle := from + (to-from)*0.45
		switch fields[0] {
		case "dlstatus":
			return from + (middle-from)*done/100
		case "pmstatus":
			return middle + (to-middle)*done/100
		}
	}
	return from
}

// setupPercent is how far the installation of the system has got inside it.
func setupPercent(ctl string) float64 {
	switch word(filepath.Join(ctl, "step")) {
	case "update":
		return 26
	case "packages":
		return apt(filepath.Join(ctl, "apt-status"), 28, 80)
	case "browser":
		return apt(filepath.Join(ctl, "apt-status"), 80, 94)
	case "finish":
		return 96
	}
	return 24 // the image is starting
}

// bootPercent is how far an installed environment has got on its way up.
func bootPercent(ctl string) float64 {
	switch word(filepath.Join(ctl, "step")) {
	case "session":
		return 40
	case "region":
		return 55
	case "desktop":
		return apt(filepath.Join(ctl, "apt-status"), 60, 95)
	case "app":
		return 97
	}
	return 12 // Linux is starting
}
