package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"minicage/internal/store"
)

func files(t *testing.T, dir string, names map[string]string) {
	t.Helper()
	for name, content := range names {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func holds(t *testing.T, dir, name, want string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if want == "" && !os.IsNotExist(err) {
		t.Errorf("%s is still there", name)
	}
	if want != "" && string(raw) != want {
		t.Errorf("%s holds %q, want %q", name, raw, want)
	}
}

// Once packed, the old system steps aside, and interrupted anywhere it goes on
// from there without losing it.
func TestSetAside(t *testing.T) {
	dir := t.TempDir()
	aside := func() {
		t.Helper()
		if err := setAside(context.Background(), store.Env{}, dir, store.Settings{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	files(t, dir, map[string]string{"disk.raw": "old", "efi.vars": "old efi", "ctl/home.tar": "home"})
	aside()
	holds(t, dir, "disk.old", "old")
	holds(t, dir, "disk.raw", "")
	// The new system was cloned, but never unpacked: it goes, the old stays.
	files(t, dir, map[string]string{"disk.raw": "new"})
	aside()
	holds(t, dir, "disk.old", "old")
	holds(t, dir, "disk.raw", "")

	// The new one could not take the data: back to the old.
	files(t, dir, map[string]string{"disk.raw": "new", "efi.vars": "new efi"})
	undoUpgrade(dir)
	holds(t, dir, "disk.raw", "old")
	holds(t, dir, "efi.vars", "old efi")
	holds(t, dir, "ctl/home.tar", "")

	// It could.
	files(t, dir, map[string]string{"ctl/home.tar": "home"})
	aside()
	files(t, dir, map[string]string{"disk.raw": "new"})
	finishUpgrade(dir) // nothing said yet
	holds(t, dir, "ctl/home.tar", "home")
	files(t, dir, map[string]string{"ctl/unpacked": ""})
	finishUpgrade(dir)
	holds(t, dir, "system", baseVersion)
	holds(t, dir, "ctl/home.tar", "")
	holds(t, dir, "disk.old", "old")
}

func TestNewer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.10.0"}`))
	}))
	defer server.Close()
	real := latestAddress
	latestAddress = server.URL
	defer func() { latestAddress = real }()
	for current, want := range map[string]string{"0.1.0": "0.10.0", "0.9": "0.10.0", "0.10.0": "", "1.0.0": ""} {
		got, err := Newer(context.Background(), current)
		if err != nil || got != want {
			t.Errorf("over %s: %q, %v", current, got, err)
		}
	}
}
