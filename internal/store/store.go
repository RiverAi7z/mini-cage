// Package store keeps the environments and says where their files are.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	Browser = "browser"
	Desktop = "desktop"
)

// Env is one isolated environment.
type Env struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Proxy string `json:"proxy"` // URL form; "" follows the system proxy
	// Locale is the guest's language, as "en-US"; "" follows the proxy's region.
	Locale string `json:"locale,omitempty"`
	// Workdir is the folder of the Mac the guest works in; "" for a private one.
	Workdir string `json:"workdir,omitempty"`
	// HoldBrowser keeps the Chrome it has instead of updating it at each start.
	HoldBrowser bool `json:"holdBrowser,omitempty"`
}

// SharedDir is the folder the environment sees of the Mac.
func (e Env) SharedDir() string {
	if e.Workdir != "" {
		return e.Workdir
	}
	return filepath.Join(EnvDir(e.ID), "share")
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// CheckWorkdir refuses a folder that would show the guest what Cage keeps:
// every environment's proxy password and sign-in.
func CheckWorkdir(path string) error {
	real, err := filepath.EvalSymlinks(path)
	if info, statErr := os.Stat(path); err != nil || statErr != nil || !info.IsDir() || !filepath.IsAbs(path) {
		return errors.New("工作目录不存在")
	}
	root := Root()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	// The Mac's disks do not tell cases apart.
	low, data := strings.ToLower(real), strings.ToLower(root)
	if within(data, low) || within(low, data) {
		return errors.New("工作目录不能包含 Cage 的数据")
	}
	return nil
}

// Root is the app's data directory, private to the user.
func Root() string {
	if dir := os.Getenv("CAGE_DATA"); dir != "" {
		return dir
	}
	config, err := os.UserConfigDir()
	if err != nil {
		panic(err)
	}
	return filepath.Join(config, "Cage")
}

func EnvDir(id string) string { return filepath.Join(Root(), "envs", id) }
func BaseDir() string         { return filepath.Join(Root(), "base") }

func file() string { return filepath.Join(Root(), "envs.json") }

// List reads the environments in the order they were made.
func List() ([]Env, error) { return readJSON[[]Env](file()) }

// readJSON reads a file of the data directory; one not made yet is empty.
func readJSON[T any](path string) (v T, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(raw, &v)
}

func write(envs []Env) error { return writeJSON(file(), envs) }

// writeJSON replaces a file of the data directory in one step, readable by its
// owner only: proxy passwords are inside.
func writeJSON(path string, v any) error {
	if err := os.MkdirAll(Root(), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return Replace(path, raw)
}

// Replace writes a private file in one step, for those reading it as it changes.
func Replace(path string, raw []byte) error {
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Find returns the environment of id.
func Find(id string) (Env, error) {
	envs, err := List()
	if err != nil {
		return Env{}, err
	}
	if i := slices.IndexFunc(envs, func(e Env) bool { return e.ID == id }); i >= 0 {
		return envs[i], nil
	}
	return Env{}, errors.New("环境不存在")
}

// Save adds e, or replaces the one with its ID. An empty ID makes a new one.
func Save(e Env) (Env, error) {
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" {
		return e, errors.New("需要名称")
	}
	if e.Type != Desktop {
		e.Type = Browser
	}
	if e.Workdir != "" {
		if err := CheckWorkdir(e.Workdir); err != nil {
			return e, err
		}
	}
	envs, err := List()
	if err != nil {
		return e, err
	}
	if e.ID == "" {
		if e.ID, err = newID(); err != nil {
			return e, err
		}
		return e, write(append(envs, e))
	}
	i := slices.IndexFunc(envs, func(other Env) bool { return other.ID == e.ID })
	if i < 0 {
		return e, errors.New("环境不存在")
	}
	envs[i] = e
	return e, write(envs)
}

func newID() (string, error) {
	b := make([]byte, 6)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

// Usage is the space an environment takes, in bytes. A disk shares what it has
// not changed with the system it was cloned from, and that is counted here too.
func Usage(id string) (total int64) {
	filepath.WalkDir(EnvDir(id), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				if stat, ok := info.Sys().(*syscall.Stat_t); ok {
					total += stat.Blocks * 512
				}
			}
		}
		return nil
	})
	return total
}

// Delete removes the environment and everything it kept.
func Delete(id string) error {
	if Running(id) {
		return errors.New("请先停止环境")
	}
	envs, err := List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(envs, func(e Env) bool { return e.ID == id })
	if i < 0 {
		return nil
	}
	if err := write(slices.Delete(envs, i, i+1)); err != nil {
		return err
	}
	return os.RemoveAll(EnvDir(id))
}

// Lock takes an exclusive lock on path, held until the file is closed.
func Lock(path string, wait bool) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// ErrRunning is what claiming an environment reports when an engine has it.
var ErrRunning = errors.New("环境已在运行")

func engineLock(id string) string { return filepath.Join(EnvDir(id), "engine.lock") }

// Claim takes the environment for an engine, for as long as the file or a
// copy of it is open.
func Claim(id string) (*os.File, error) {
	for try := 0; ; try++ {
		f, err := Lock(engineLock(id), false)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return f, err
		}
		// Running holds it for an instant as it looks.
		if try == 50 {
			return nil, ErrRunning
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Running reports whether an engine holds the environment.
func Running(id string) bool {
	f, err := os.Open(engineLock(id))
	if err != nil {
		return false
	}
	defer f.Close()
	// Shared: those looking at the same time do not see each other.
	return syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}
