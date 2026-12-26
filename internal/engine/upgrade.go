package engine

// An environment's disk is a clone of the system as it was when the environment
// was made. The first ones had Debian's Chromium, and no way to install
// anything else from inside. Such an environment moves to a new system: the old
// one packs up its home folder, which is all it keeps of its own, and the new
// one unpacks it.
//
//	ctl/home.tar  packed, and not yet known to be unpacked
//	disk.old      the system it was packed from, kept until the next start

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"minicage/internal/store"
)

// systemFile is beside a disk cloned from a system with Chrome.
const systemFile = "system"

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Outdated reports an environment whose system is yet to be replaced.
func Outdated(id string) bool {
	dir := store.EnvDir(id)
	return exists(filepath.Join(dir, "disk.raw")) && !exists(filepath.Join(dir, systemFile))
}

// finishUpgrade marks an environment as moved, once its new system says it has
// the home folder.
func finishUpgrade(dir string) {
	unpacked := filepath.Join(dir, "ctl", "unpacked")
	if !exists(unpacked) || os.WriteFile(filepath.Join(dir, systemFile), []byte(baseVersion), 0o600) != nil {
		return
	}
	os.Remove(filepath.Join(dir, "ctl", "home.tar"))
	os.Remove(filepath.Join(dir, store.HomeFile))
	os.Remove(unpacked)
}

// undoUpgrade puts the old system back after the new one could not take over.
func undoUpgrade(dir string) {
	for old, now := range map[string]string{"disk.old": "disk.raw", "efi.old": "efi.vars"} {
		if exists(filepath.Join(dir, old)) {
			os.Rename(filepath.Join(dir, old), filepath.Join(dir, now))
		}
	}
	os.Remove(filepath.Join(dir, "ctl", "home.tar"))
}

// setAside has an outdated system pack its home folder, and moves it out of the
// new one's way. It does nothing over again if it was interrupted.
func setAside(ctx context.Context, env store.Env, dir string, settings store.Settings, focus <-chan os.Signal) error {
	ctl := filepath.Join(dir, "ctl")
	home := filepath.Join(ctl, "home.tar")
	if !exists(home) {
		if err := os.WriteFile(filepath.Join(ctl, "type"), []byte("pack"), 0o644); err != nil {
			return err
		}
		os.WriteFile(filepath.Join(ctl, "stage"), []byte("upgrade"), 0o644)
		err := runVM(ctx, nil, focus, "--dir", dir, "--name", env.Name, "--lang", store.Language(),
			"--appearance", settings.Appearance, "--cpus", strconv.Itoa(settings.CPUs), "--memory", strconv.Itoa(settings.Memory))
		os.Remove(filepath.Join(ctl, "stage"))
		if err != nil {
			return err
		}
		if !exists(home) {
			return errors.New("系统升级失败: 旧系统里的数据没有取出来")
		}
	}
	disk := filepath.Join(dir, "disk.raw")
	if exists(filepath.Join(dir, "disk.old")) {
		// A new system that never got the data.
		return os.Remove(disk)
	}
	if err := os.Rename(filepath.Join(dir, "efi.vars"), filepath.Join(dir, "efi.old")); err != nil {
		return err
	}
	return os.Rename(disk, filepath.Join(dir, "disk.old"))
}
