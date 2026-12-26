package store

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// packed stands in for the machine that packs the home folder.
func packed(content string) func(dir, work string) error {
	return func(_, work string) error {
		return os.WriteFile(filepath.Join(work, HomeFile), []byte(content), 0o600)
	}
}

func TestBackup(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	e, err := Save(Env{Name: "work", Proxy: "http://u:p@203.0.113.9:8000", Locale: "ja-JP", HoldBrowser: true})
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "work.cage")
	if err := Backup(e.ID, to, packed("home")); err == nil {
		t.Fatal("backed up an environment with nothing to back up")
	}
	dir := EnvDir(e.ID)
	os.MkdirAll(filepath.Join(dir, "share"), 0o700)
	os.MkdirAll(filepath.Join(dir, "ctl"), 0o700)
	// The disk does not go along, whatever is in it.
	disk := make([]byte, 16<<20)
	rand.Read(disk)
	for name, content := range map[string]string{"disk.raw": string(disk), "efi.vars": "efi", "system": "6", "share/a.txt": "mine"} {
		os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
	}
	if err := Backup(e.ID, to, func(_, _ string) error { return errors.New("no") }); err == nil {
		t.Fatal("backed up without the home folder")
	}
	if _, err := os.Stat(to); err == nil {
		t.Fatal("a failed backup left a file")
	}
	if err := Backup(e.ID, to, packed("home")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(to); err != nil || info.Mode().Perm() != 0o600 || info.Size() > 64<<10 {
		t.Fatalf("backup: %v, %v", info, err)
	}
	if Running(e.ID) {
		t.Fatal("still held")
	}

	back, err := Restore(to)
	if err != nil {
		t.Fatal(err)
	}
	if back.ID == e.ID || back.Name != "work 2" || back.Proxy != e.Proxy || back.Locale != "ja-JP" || !back.HoldBrowser || back.Workdir != "" {
		t.Fatalf("restored %+v", back)
	}
	for name, want := range map[string]string{HomeFile: "home", "share/a.txt": "mine"} {
		if got, err := os.ReadFile(filepath.Join(EnvDir(back.ID), name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	// Marked, it would pass for one that has its data.
	for _, name := range []string{"disk.raw", "system"} {
		if _, err := os.Stat(filepath.Join(EnvDir(back.ID), name)); err == nil {
			t.Errorf("%s came along", name)
		}
	}

	// Not started yet, it can be written out again as it came.
	again := filepath.Join(t.TempDir(), "again.cage")
	if err := Backup(back.ID, again, packed("another")); err != nil {
		t.Fatal(err)
	}
	third, err := Restore(again)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(EnvDir(third.ID), HomeFile)); string(got) != "home" {
		t.Errorf("passed on %q", got)
	}
}

// A backup of Cage 0.3 holds the whole disk. One that is mostly holes stays small.
func TestRestoreWholeDisk(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	from := t.TempDir()
	os.Mkdir(filepath.Join(from, "ctl"), 0o700)
	for name, content := range map[string]string{"env.json": `{"name":"old"}`, "efi.vars": "efi", "system": "6", "ctl/browser-version": "159"} {
		os.WriteFile(filepath.Join(from, name), []byte(content), 0o600)
	}
	disk, err := os.Create(filepath.Join(from, "disk.raw"))
	if err != nil {
		t.Fatal(err)
	}
	disk.WriteAt([]byte("here"), 300<<20)
	disk.Truncate(1 << 30)
	disk.Close()
	path := filepath.Join(t.TempDir(), "old.cage")
	if out, err := exec.Command("/usr/bin/tar", "-czf", path, "-C", from, "env.json", "disk.raw", "efi.vars", "system", "ctl/browser-version").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	back, err := Restore(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"efi.vars": "efi", "system": "6", "ctl/browser-version": "159"} {
		if got, err := os.ReadFile(filepath.Join(EnvDir(back.ID), name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	if info, err := os.Stat(filepath.Join(EnvDir(back.ID), "disk.raw")); err != nil || info.Size() != 1<<30 {
		t.Fatalf("disk: %v", err)
	}
	if used := Usage(back.ID); used > 64<<20 {
		t.Errorf("the restored disk takes %d bytes", used)
	}
}

// A file that is not a backup adds nothing, and cannot name a file of the Mac.
func TestRestoreRefuses(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	from := t.TempDir()
	os.WriteFile(filepath.Join(from, "env.json"), []byte(`{"name":"x","workdir":"/Users"}`), 0o600)
	os.WriteFile(filepath.Join(from, "efi.vars"), nil, 0o600)
	os.Symlink("/etc/hosts", filepath.Join(from, "disk.raw"))
	linked := filepath.Join(t.TempDir(), "linked.cage")
	if out, err := exec.Command("/usr/bin/tar", "-czf", linked, "-C", from, "env.json", "efi.vars", "disk.raw").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	junk := filepath.Join(from, "env.json")
	for _, path := range []string{linked, junk} {
		if e, err := Restore(path); err == nil {
			t.Errorf("%s restored as %+v", filepath.Base(path), e)
		}
	}
	if envs, _ := List(); len(envs) != 0 {
		t.Errorf("left %+v", envs)
	}
}

// The zeros written into a file are holes again, and it reads the same.
func TestSparsen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk")
	data := make([]byte, 40<<20)
	copy(data, "first")
	copy(data[20<<20:], "middle")
	copy(data[len(data)-5:], "last.")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sparsen(path)
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("changed: %v", err)
	}
	info, _ := os.Stat(path)
	if used := info.Sys().(*syscall.Stat_t).Blocks * 512; used > 2<<20 {
		t.Errorf("takes %d bytes", used)
	}
}
