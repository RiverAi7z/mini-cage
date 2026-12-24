package engine

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallMihomo(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	t.Setenv("CAGE_RESOURCES", t.TempDir())
	dir := t.TempDir()
	script := func(name, banner string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+banner+"'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if v, own := Mihomo(); v != "" || own {
		t.Fatalf("nothing there: %q %v", v, own)
	}
	good := script("good", "Mihomo Meta v9.9.9 darwin arm64 with go1.27")
	if err := InstallMihomo(good); err != nil {
		t.Fatal(err)
	}
	if v, own := Mihomo(); v != "v9.9.9" || !own {
		t.Fatalf("installed: %q %v", v, own)
	}
	// What is not a mihomo for this Mac leaves the one in place.
	for _, bad := range []string{script("other", "hello"), script("intel", "Mihomo Meta v1 darwin amd64")} {
		if InstallMihomo(bad) == nil {
			t.Errorf("%s was taken", filepath.Base(bad))
		}
	}
	if v, _ := Mihomo(); v != "v9.9.9" {
		t.Errorf("replaced by a bad one: %q", v)
	}
	// Releases come compressed.
	raw, _ := os.ReadFile(script("newer", "Mihomo Meta v10.0.0 darwin arm64"))
	packed := filepath.Join(dir, "mihomo.gz")
	f, err := os.Create(packed)
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	z.Write(raw)
	z.Close()
	f.Close()
	if err := InstallMihomo(packed); err != nil {
		t.Fatal(err)
	}
	if v, _ := Mihomo(); v != "v10.0.0" {
		t.Errorf("from the archive: %q", v)
	}
	if err := ResetMihomo(); err != nil {
		t.Fatal(err)
	}
	if _, own := Mihomo(); own {
		t.Error("still the user's after a reset")
	}
}
