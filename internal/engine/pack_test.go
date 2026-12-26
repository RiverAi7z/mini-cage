package engine

import (
	"testing"
)

// An environment from a backup keeps what came until its system has it.
func TestImported(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"home.tar": "home", "ctl/x": ""})
	if !imported(dir) {
		t.Fatal("not seen as from a backup")
	}
	// A start that was cut short left a system without the data.
	files(t, dir, map[string]string{"disk.raw": "half", "efi.vars": "half", "ctl/home.tar": "home"})
	startOver(dir)
	holds(t, dir, "disk.raw", "")
	holds(t, dir, "ctl/home.tar", "")
	holds(t, dir, "home.tar", "home")

	if err := handOver(dir); err != nil {
		t.Fatal(err)
	}
	holds(t, dir, "ctl/home.tar", "home")
	finishUpgrade(dir) // nothing said yet
	if !imported(dir) {
		t.Fatal("given up on before it was unpacked")
	}
	files(t, dir, map[string]string{"ctl/unpacked": ""})
	finishUpgrade(dir)
	if imported(dir) {
		t.Fatal("still waiting")
	}
	holds(t, dir, "system", baseVersion)
	holds(t, dir, "home.tar", "")
	holds(t, dir, "ctl/home.tar", "")
}
