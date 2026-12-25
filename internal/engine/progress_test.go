package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPercent(t *testing.T) {
	ctl := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(ctl, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := func(want float64, got float64) {
		t.Helper()
		if got < want-0.5 || got > want+0.5 {
			t.Errorf("got %.1f, want %.1f", got, want)
		}
	}
	at(24, setupPercent(ctl))
	at(12, bootPercent(ctl))
	write("step", "packages\n")
	at(28, setupPercent(ctl))
	write("apt-status", "dlstatus:1:50.0000:Retrieving file 1 of 2\n")
	at(28+52*0.45/2, setupPercent(ctl))
	// A line half written does not count.
	write("apt-status", "dlstatus:1:100:done\npmstatus:dpkg-exec:50.0:Running\npmstatus:x:9")
	at(28+52*0.45+52*0.55/2, setupPercent(ctl))
	write("step", "browser")
	write("apt-status", "dlstatus:1:100:done\n")
	at(80+14*0.45, setupPercent(ctl))
	write("apt-status", "pmstatus:x:50.0:Running\n")
	write("step", "desktop")
	at(60+35*0.45+35*0.55/2, bootPercent(ctl))
}
