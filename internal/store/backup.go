package store

// A backup is an archive of one environment: its settings, its home folder,
// and the files it shares with the Mac if those are its own. It holds the
// sign-ins and the proxy's password. The system is not in it: the Mac it is
// opened on has one. (Backups of Cage 0.3 and before hold the whole disk.)

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"minicage/internal/proxy"
)

const manifest = "env.json"

// HomeFile is the home folder in a backup, and in the folder of an environment
// made from one until its system has it.
const HomeFile = "home.tar"

// optional are the files that came with the disk in an older backup.
var optional = []string{"system", filepath.Join("ctl", "desktop-version"), filepath.Join("ctl", "browser-version")}

var errNotBackup = errors.New("不是 Cage 的备份文件")

// Backup writes a stopped environment to path. pack gets the home folder out of
// the environment in dir, as HomeFile in work.
func Backup(id, path string, pack func(dir, work string) error) error {
	e, err := Find(id)
	if err != nil {
		return err
	}
	dir := EnvDir(id)
	there := func(name ...string) bool {
		_, err := os.Stat(filepath.Join(append([]string{dir}, name...)...))
		return err == nil
	}
	// Before the lock: one never started has no folder to lock in.
	if !there("disk.raw") && !there(HomeFile) {
		return errors.New("还没有可导出的数据，请先启动一次")
	}
	lock, err := Claim(id)
	if errors.Is(err, ErrRunning) {
		return errors.New("请先停止环境")
	} else if err != nil {
		return err
	}
	defer lock.Close()
	// The lock is not an engine's: nothing is to be told anything.
	os.Remove(filepath.Join(dir, "engine.pid"))
	// From a backup and not in use yet: what came is what goes.
	untouched := there(HomeFile) && !there("system") && !there("ctl", "unpacked")
	if !untouched && there("ctl", "home.tar") {
		return errors.New("系统升级还没完成，请先启动一次")
	}
	staging, err := os.MkdirTemp(Root(), "export-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	// A folder of the Mac's means nothing on another one.
	private := e.Workdir == ""
	e.ID, e.Workdir = "", ""
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(staging, manifest), raw, 0o600); err != nil {
		return err
	}
	home := staging
	if untouched {
		home = dir
	} else if err := pack(dir, staging); err != nil {
		return err
	}
	args := []string{"-c", "-z", "-f", "-", "-C", staging, manifest, "-C", home, HomeFile}
	if private && there("share") {
		args = append(args, "-C", dir, "share")
	}
	part := path + ".partial"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	defer out.Close()
	var said strings.Builder
	cmd := exec.Command("/usr/bin/tar", args...)
	cmd.Stdout, cmd.Stderr = out, &said
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("导出失败: %s", strings.TrimSpace(said.String()))
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(part, path)
}

// Restore adds the environment of a backup, as a new one. It gets no folder of
// this Mac's: a file from elsewhere does not say which to open to it.
func Restore(path string) (Env, error) {
	var e Env
	if err := os.MkdirAll(filepath.Join(Root(), "envs"), 0o700); err != nil {
		return e, err
	}
	unpacked, err := os.MkdirTemp(Root(), "import-*")
	if err != nil {
		return e, err
	}
	defer os.RemoveAll(unpacked)
	// tar refuses names and links that lead out of the folder.
	if err := exec.Command("/usr/bin/tar", "-x", "-f", path, "-C", unpacked).Run(); err != nil {
		return e, errNotBackup
	}
	regular := func(name string) bool {
		info, err := os.Lstat(filepath.Join(unpacked, name))
		return err == nil && info.Mode().IsRegular()
	}
	whole := regular("disk.raw") && regular("efi.vars")
	if !regular(manifest) || !whole && !regular(HomeFile) {
		return e, errNotBackup
	}
	raw, err := os.ReadFile(filepath.Join(unpacked, manifest))
	if err != nil || json.Unmarshal(raw, &e) != nil {
		return e, errNotBackup
	}
	if e.Proxy != "" {
		if _, err := proxy.Parse(e.Proxy, ""); err != nil {
			return e, errNotBackup
		}
	}
	if e.Type != Desktop {
		e.Type = Browser
	}
	envs, err := List()
	if err != nil {
		return e, err
	}
	name := strings.TrimSpace(e.Name)
	if name == "" {
		name = "Cage"
	}
	taken := func(name string) bool {
		return slices.ContainsFunc(envs, func(other Env) bool { return other.Name == name })
	}
	for e.Name, e.Workdir = name, ""; taken(e.Name); {
		n := 2
		for taken(fmt.Sprintf("%s %d", name, n)) {
			n++
		}
		e.Name = fmt.Sprintf("%s %d", name, n)
	}
	if e.ID, err = newID(); err != nil {
		return e, err
	}
	dir := EnvDir(e.ID)
	if err := os.MkdirAll(filepath.Join(dir, "ctl"), 0o700); err != nil {
		return e, err
	}
	move := func(name string) error { return os.Rename(filepath.Join(unpacked, name), filepath.Join(dir, name)) }
	if whole {
		sparsen(filepath.Join(unpacked, "disk.raw"))
		err = errors.Join(move("disk.raw"), move("efi.vars"))
		for _, name := range optional {
			if regular(name) {
				err = errors.Join(err, move(name))
			}
		}
	} else {
		err = move(HomeFile)
	}
	if info, statErr := os.Lstat(filepath.Join(unpacked, "share")); statErr == nil && info.IsDir() {
		err = errors.Join(err, move("share"))
	}
	// Read again: the list may have changed while the disk was unpacked.
	if envs, listErr := List(); err == nil && listErr == nil {
		if err = write(append(envs, e)); err == nil {
			return e, nil
		}
	} else {
		err = errors.Join(err, listErr)
	}
	os.RemoveAll(dir)
	return e, err
}
