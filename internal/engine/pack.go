package engine

// A backup carries the home folder, not the system around it: that is the same
// in every environment, and a gigabyte. An environment made from a backup has
// no disk at first, only
//
//	home.tar  what its home folder is to hold, until its system says it does

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"minicage/internal/store"
)

// clone copies a file at no cost, and in one step for those looking for it.
func clone(from, to string) error {
	if out, err := exec.Command("/bin/cp", "-c", from, to+".part").CombinedOutput(); err != nil {
		return fmt.Errorf("复制系统失败: %s", out)
	}
	return os.Rename(to+".part", to)
}

// Pack leaves the home folder of the stopped environment in dir as home.tar in
// work. A clone of its system packs it, out of sight and cut off from the
// network: the environment itself is not touched.
func Pack(dir, work string) error {
	vm := filepath.Join(work, "vm")
	defer os.RemoveAll(vm)
	ctl := filepath.Join(vm, "ctl")
	for _, path := range []string{ctl, filepath.Join(vm, "share")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return err
		}
		// The guest user has another uid; work itself is private.
		os.Chmod(path, 0o777)
	}
	for _, name := range []string{"disk.raw", "efi.vars"} {
		if err := clone(filepath.Join(dir, name), filepath.Join(vm, name)); err != nil {
			return err
		}
	}
	session, err := os.ReadFile(resource("guest", "session.sh"))
	if err != nil {
		return err
	}
	err = errors.Join(os.WriteFile(filepath.Join(ctl, "session.sh"), session, 0o644),
		os.WriteFile(filepath.Join(ctl, "type"), []byte("pack"), 0o644))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := runVM(ctx, nil, nil, "--dir", vm, "--headless"); err != nil && ctx.Err() == nil {
		return fmt.Errorf("导出失败: %w", err)
	}
	if !exists(filepath.Join(ctl, "home.tar")) {
		return errors.New("导出失败: 环境里的数据没有取出来")
	}
	return os.Rename(filepath.Join(ctl, "home.tar"), filepath.Join(work, "home.tar"))
}

// imported reports an environment from a backup whose system does not have the
// home folder yet.
func imported(dir string) bool {
	return exists(filepath.Join(dir, store.HomeFile)) && !exists(filepath.Join(dir, systemFile))
}

// startOver clears away the system of an earlier start that never got the home
// folder of the backup.
func startOver(dir string) {
	for _, name := range []string{"disk.raw", "efi.vars", filepath.Join("ctl", "home.tar"), filepath.Join("ctl", "unpacked")} {
		os.Remove(filepath.Join(dir, name))
	}
}

// handOver puts the home folder of the backup where the new system looks.
func handOver(dir string) error {
	home := filepath.Join(dir, "ctl", "home.tar")
	if err := clone(filepath.Join(dir, store.HomeFile), home); err != nil {
		return err
	}
	return os.Chmod(home, 0o644)
}
