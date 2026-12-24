package engine

// mihomo comes with the app; the user may put another in its place, which is
// kept with the data and outlives updates of the app.

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"minicage/internal/store"
)

func ownMihomo() string { return filepath.Join(store.Root(), "bin", "mihomo") }

// mihomoPath is the mihomo environments run, and whether it is the user's.
func mihomoPath() (path string, own bool) {
	if info, err := os.Stat(ownMihomo()); err == nil && info.Mode().IsRegular() {
		return ownMihomo(), true
	}
	return resource("bin", "mihomo"), false
}

var mihomoBanner = regexp.MustCompile(`^Mihomo (?:Meta )?(\S+) darwin arm64\b`)

func versionOf(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "-v").Output()
	if err != nil {
		return "", errors.New("无法运行这个文件")
	}
	m := mihomoBanner.FindSubmatch(out)
	if m == nil {
		return "", errors.New("不是 Apple 芯片版的 mihomo")
	}
	return string(m[1]), nil
}

// Mihomo tells the version in use, "" when it cannot be had.
func Mihomo() (version string, own bool) {
	path, own := mihomoPath()
	version, _ = versionOf(path)
	return version, own
}

// InstallMihomo takes a mihomo binary, or the .gz its releases come as, for
// environments to run from their next start.
func InstallMihomo(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(f, head); err != nil {
		return errors.New("无法运行这个文件")
	}
	var from io.Reader = io.MultiReader(bytes.NewReader(head), f)
	if bytes.Equal(head, []byte{0x1f, 0x8b}) {
		if from, err = gzip.NewReader(from); err != nil {
			return errors.New("压缩包已损坏")
		}
	}
	if err := os.MkdirAll(filepath.Dir(ownMihomo()), 0o700); err != nil {
		return err
	}
	next := ownMihomo() + ".new"
	defer os.Remove(next)
	to, err := os.OpenFile(next, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	const most = 300 << 20
	n, err := io.Copy(to, io.LimitReader(from, most+1))
	if closeErr := to.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.New("压缩包已损坏")
	}
	if n > most {
		return errors.New("文件太大")
	}
	if _, err := versionOf(next); err != nil {
		return err
	}
	// Running environments keep the file they started with.
	return os.Rename(next, ownMihomo())
}

// ResetMihomo goes back to the one that came with the app.
func ResetMihomo() error {
	if err := os.Remove(ownMihomo()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Base reports the installed system image: when it was made, and whether it is
// the one this version of the app would make.
func Base() (made time.Time, current bool) {
	info, err := os.Stat(filepath.Join(store.BaseDir(), "ok"))
	if err != nil {
		return time.Time{}, false
	}
	return info.ModTime(), baseReady()
}

// DiscardBase has the next new environment install the system afresh, with the
// latest packages. Existing environments keep their own disks.
func DiscardBase() error {
	if err := os.Remove(filepath.Join(store.BaseDir(), "ok")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
