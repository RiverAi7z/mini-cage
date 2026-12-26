// Package engine runs one environment: its network and its virtual machine.
// It is a process of its own, so environments outlive the manager window.
package engine

import (
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"minicage/internal/store"
)

const (
	image = "debian-13-generic-arm64.tar.xz"
	// baseVersion changes when guest/user-data does: the system is made anew.
	baseVersion = "6"
)

// Stages of a running environment.
const (
	StageBase    = "base" // the guest system is being installed
	StageBoot    = "boot"
	StageDesktop = "desktop" // Claude Desktop is being installed or updated; Message says which
	StageRunning = "running"
	StagePaused  = "paused" // the way out failed; Message is why
	StageError   = "error"
)

type Status struct {
	Stage   string `json:"stage"`
	Message string `json:"message,omitempty"`
	// Percent of the way to running, while starting.
	Percent int `json:"percent,omitempty"`
}

func resource(parts ...string) string {
	dir := os.Getenv("CAGE_RESOURCES")
	if dir == "" {
		exe, _ := os.Executable()
		dir = filepath.Join(filepath.Dir(exe), "..", "Resources")
	}
	return filepath.Join(append([]string{dir}, parts...)...)
}

func writeStatus(id string, s Status) {
	raw, _ := json.Marshal(s)
	store.Replace(filepath.Join(store.EnvDir(id), "status.json"), raw)
}

func setStatus(id, stage, message string) { writeStatus(id, Status{Stage: stage, Message: message}) }

// Read reports the state of an environment: the zero Status when stopped,
// with the last error if it stopped on one.
func Read(id string) Status {
	var s Status
	raw, err := os.ReadFile(filepath.Join(store.EnvDir(id), "status.json"))
	if err == nil {
		json.Unmarshal(raw, &s)
	}
	if !store.Running(id) {
		if s.Stage == StageError {
			return s
		}
		return Status{}
	}
	if why, err := os.ReadFile(filepath.Join(store.EnvDir(id), "hold")); err == nil {
		return Status{Stage: StagePaused, Message: string(why)}
	}
	if s.Stage == StageBoot {
		ctl := filepath.Join(store.EnvDir(id), "ctl")
		if _, err := os.Stat(filepath.Join(ctl, "ready")); err == nil {
			s.Stage = StageRunning
		} else if doing, err := os.ReadFile(filepath.Join(ctl, "stage")); err == nil {
			s.Stage, s.Message = StageDesktop, strings.TrimSpace(string(doing))
		}
	}
	return s
}

// DesktopVersion is the Claude Desktop the environment has installed, if any.
func DesktopVersion(id string) string {
	return word(filepath.Join(store.EnvDir(id), "ctl", "desktop-version"))
}

// BrowserVersion is the Chrome the environment last started with, if any.
func BrowserVersion(id string) string {
	return word(filepath.Join(store.EnvDir(id), "ctl", "browser-version"))
}

// Country is the exit country the environment last found, such as "US".
func Country(id string) string {
	f := strings.Fields(word(filepath.Join(store.EnvDir(id), "ctl", "region")))
	if len(f) > 0 && len(f[0]) == 2 && f[0] != "??" {
		return f[0]
	}
	return ""
}

// lockedEnv tells an engine that its lock was taken for it, and is the first
// of the extra files it was started with.
const lockedEnv = "CAGE_LOCKED"

// Start launches the engine of an environment in the background. From its
// return the environment shows as starting.
func Start(id string) error {
	if store.Running(id) {
		Focus(id)
		return nil
	}
	dir := store.EnvDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Taken here, not by the engine once it is up: there is no moment when it
	// is on its way and looks stopped.
	lock, err := store.Claim(id)
	if errors.Is(err, store.ErrRunning) {
		Focus(id)
		return nil
	} else if err != nil {
		return err
	}
	defer lock.Close() // the engine has its own copy
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(dir, "engine.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	// What the last run left would be read as this one's.
	for _, name := range []string{"engine.pid", "hold", filepath.Join("ctl", "ready"), filepath.Join("ctl", "stage")} {
		os.Remove(filepath.Join(dir, name))
	}
	setStatus(id, StageBoot, "")
	cmd := exec.Command(exe, "engine", id)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.ExtraFiles = []*os.File{lock}
	cmd.Env = append(os.Environ(), lockedEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		setStatus(id, "", "")
		return err
	}
	// Stop and Focus can reach it from now on.
	writePID(dir, cmd.Process.Pid)
	go cmd.Wait()
	return nil
}

func writePID(dir string, pid int) {
	os.WriteFile(filepath.Join(dir, "engine.pid"), []byte(strconv.Itoa(pid)), 0o600)
}

// claim is the engine's hold on its environment: the one Start handed over,
// or its own when run by hand.
func claim(id string) (*os.File, error) {
	if os.Getenv(lockedEnv) == "" {
		return store.Claim(id)
	}
	// The processes it starts in turn must not keep the environment taken.
	os.Unsetenv(lockedEnv)
	syscall.CloseOnExec(3)
	return os.NewFile(3, "engine.lock"), nil
}

// The signals a running environment is told things with.
const (
	signalStop   = syscall.SIGTERM
	signalResume = syscall.SIGUSR1
	// Ignored by whatever has not asked for it, unlike SIGUSR2.
	signalFocus = syscall.SIGINFO
)

func signalEngine(id string, sig syscall.Signal) {
	if !store.Running(id) {
		return
	}
	pid, err := strconv.Atoi(word(filepath.Join(store.EnvDir(id), "engine.pid")))
	if err == nil && pid > 1 {
		syscall.Kill(pid, sig)
	}
}

// Stop shuts the environment down: the engine passes it on to the machine, or
// gives up what it is doing.
func Stop(id string) { signalEngine(id, signalStop) }

// Resume asks a paused environment to check its way out and go on.
func Resume(id string) { signalEngine(id, signalResume) }

// Focus brings the environment's window to the front.
func Focus(id string) { signalEngine(id, signalFocus) }

// Run is the engine process.
func Run(id string) error {
	env, err := store.Find(id)
	if err != nil {
		return err
	}
	dir := store.EnvDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Asked for by Resume; unheard, the signal would end the process.
	resume, focus := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(resume, signalResume)
	signal.Notify(focus, signalFocus)
	lock, err := claim(id)
	if err != nil {
		return err
	}
	defer lock.Close()
	writePID(dir, os.Getpid())

	// SIGTERM stops whatever child is running; the deferred cleanup follows.
	ctx, stop := signal.NotifyContext(context.Background(), signalStop, syscall.SIGINT)
	defer stop()

	os.Remove(filepath.Join(dir, "hold"))
	defer os.Remove(filepath.Join(dir, "hold"))
	err = run(ctx, env, dir, resume, focus)
	if ctx.Err() != nil {
		err = nil
	}
	if err != nil {
		setStatus(id, StageError, err.Error())
		return err
	}
	setStatus(id, "", "")
	return nil
}

func run(ctx context.Context, env store.Env, dir string, resume, focus <-chan os.Signal) error {
	for _, name := range []string{"ctl", "share"} {
		// The guest user has another uid; dir itself is private.
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			return err
		}
		os.Chmod(path, 0o777)
	}
	// A folder of the user's own is shared as it is, permissions untouched.
	workdir := ""
	if env.Workdir != "" {
		if err := store.CheckWorkdir(env.Workdir); err != nil {
			return err
		}
		workdir = filepath.Base(env.Workdir)
	}
	ctl := filepath.Join(dir, "ctl")
	os.WriteFile(filepath.Join(ctl, "workdir"), []byte(workdir), 0o644)
	for _, name := range []string{"session.sh", "region.py", "windows.py"} {
		raw, err := os.ReadFile(resource("guest", name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(ctl, name), raw, 0o644); err != nil {
			return err
		}
	}
	finishUpgrade(dir)
	// What the last run left would be read as this one's.
	os.Remove(filepath.Join(ctl, "ready"))
	os.Remove(filepath.Join(ctl, "unpack-failed"))
	disk := filepath.Join(dir, "disk.raw")
	fromBackup := imported(dir)
	if fromBackup {
		startOver(dir)
	}
	outdated := Outdated(env.ID)
	// The system the data was moved from has had a run to be missed.
	if exists(filepath.Join(dir, systemFile)) {
		os.Remove(filepath.Join(dir, "disk.old"))
		os.Remove(filepath.Join(dir, "efi.old"))
	}
	settings := store.LoadSettings().Filled()
	way := &progress{id: env.ID}
	// Where booting begins on the way: installing the system, when it has to
	// be done, takes most of it.
	booting := 0.0
	_, err := os.Stat(disk)
	if fresh := err != nil; fresh || outdated {
		way.set(StageBase, 0)
		if !baseReady() {
			booting = 85
			// Claude Desktop is still to be downloaded once it boots.
			if env.Type == store.Desktop {
				booting = 60
			}
		}
		report := func(percent float64) { way.set(StageBase, percent*booting/100) }
		if err := ensureBase(ctx, report); err != nil {
			return fmt.Errorf("系统安装失败: %w", err)
		}
		if outdated {
			way.set(StageBoot, booting+2)
			if err := setAside(ctx, env, dir, settings, focus); err != nil {
				return err
			}
		}
		// An APFS clone: instant, and takes space only as it diverges.
		for _, name := range []string{"efi.vars", "disk.raw"} {
			if err := clone(filepath.Join(store.BaseDir(), name), filepath.Join(dir, name)); err != nil {
				return err
			}
		}
		if fromBackup {
			if err := handOver(dir); err != nil {
				return err
			}
		}
		// One that has data to receive is marked once it has it.
		if !exists(filepath.Join(ctl, "home.tar")) {
			if err := os.WriteFile(filepath.Join(dir, systemFile), []byte(baseVersion), 0o600); err != nil {
				return err
			}
		}
	}
	// The old system, run to pack its data, leaves its own marks.
	for _, name := range []string{"stage", "step", "apt-status", "percent", "show", "front", "freezes"} {
		os.Remove(filepath.Join(ctl, name))
	}
	boot := func(percent float64) { way.set(StageBoot, booting+(100-booting)*percent/100) }
	boot(2)
	network, err := startNetwork(dir, env.Proxy)
	if err != nil {
		return err
	}
	defer network.close()
	door, err := newGate(network.address)
	if err != nil {
		return err
	}
	defer door.close()
	guard := newGuard(filepath.Join(dir, "hold"), door, newProbe(network.address).check)
	guard.patience = time.Duration(settings.Patience) * time.Second
	// No machine before its way out is known to work.
	first, giveUp := context.WithTimeout(context.Background(), 15*time.Second)
	guard.country, err = guard.check(first)
	giveUp()
	if err != nil {
		return fmt.Errorf("代理连接失败: %w", err)
	}
	if network.bridge != nil {
		network.bridge.Watch(guard.down, guard.doubt)
	}
	watched := make(chan struct{})
	defer close(watched)
	go guard.watch(watched, resume)
	os.WriteFile(filepath.Join(dir, "ctl", "type"), []byte(env.Type), 0o644)
	os.WriteFile(filepath.Join(dir, "ctl", "locale"), []byte(env.Locale), 0o644)
	holdBrowser := filepath.Join(ctl, "hold-browser")
	if env.HoldBrowser {
		os.WriteFile(holdBrowser, []byte("1"), 0o644)
	} else {
		os.Remove(holdBrowser)
	}
	if os.Getenv("CAGE_DEBUG") != "" {
		os.WriteFile(filepath.Join(dir, "ctl", "debug"), nil, 0o644)
	} else {
		os.Remove(filepath.Join(dir, "ctl", "debug"))
	}
	boot(8)
	stopWatching := watch(func() {
		finishUpgrade(dir)
		if _, err := os.Stat(filepath.Join(ctl, "ready")); err != nil {
			boot(bootPercent(ctl))
		}
	})
	err = runVM(ctx, guard.changed, focus, "--dir", dir, "--name", env.Name, "--relay", door.address(),
		"--share", env.SharedDir(), "--lang", store.Language(), "--appearance", settings.Appearance,
		"--cpus", strconv.Itoa(settings.CPUs), "--memory", strconv.Itoa(settings.Memory))
	stopWatching()
	finishUpgrade(dir)
	if exists(filepath.Join(ctl, "unpack-failed")) {
		if imported(dir) {
			// The next start tries again, from the backup.
			return errors.New("导入的数据没有搬进系统")
		}
		undoUpgrade(dir)
		return errors.New("系统升级失败: 数据没有搬进新系统，已换回原来的系统")
	}
	return err
}

// runVM runs the virtual machine helper until the guest powers off, passing on
// what arrives on changed and focus.
func runVM(ctx context.Context, changed <-chan struct{}, focus <-chan os.Signal, args ...string) error {
	cmd := exec.CommandContext(ctx, resource("CageVM.app", "Contents", "MacOS", "CageVM"), args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	// Asked to shut down first, and killed if it has not by then.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	// Asked for while there was no window yet: it opens in front anyway.
	select {
	case <-focus:
	default:
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case <-changed:
			// To pause or go on, as the file "hold" says.
			cmd.Process.Signal(syscall.SIGUSR1)
		case <-focus:
			cmd.Process.Signal(syscall.SIGUSR2)
		case err := <-done:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return errors.New("虚拟机异常退出")
			}
			return nil
		}
	}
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
func DiscardBase() error { return remove(filepath.Join(store.BaseDir(), "ok")) }

func baseReady() bool { return word(filepath.Join(store.BaseDir(), "ok")) == baseVersion }

// ensureBase installs the guest system once; environments are clones of it.
// report hears how far it is, from 0 to 100.
func ensureBase(ctx context.Context, report func(float64)) error {
	base := store.BaseDir()
	img := filepath.Join(base, "img")
	if err := os.MkdirAll(img, 0o700); err != nil {
		return err
	}
	// Another environment may be installing: its progress is this one's too.
	shared := filepath.Join(base, "progress")
	waited := watch(func() {
		if percent, err := strconv.ParseFloat(word(shared), 64); err == nil {
			report(percent)
		}
	})
	lock, err := store.Lock(filepath.Join(base, "lock"), true)
	waited()
	if err != nil {
		return err
	}
	defer lock.Close()
	if baseReady() {
		return nil
	}
	var mu sync.Mutex
	own, written := report, ""
	report = func(percent float64) {
		mu.Lock()
		defer mu.Unlock()
		own(percent)
		// Heard with every piece downloaded: written only when it reads anew.
		if now := strconv.FormatFloat(percent, 'f', 1, 64); now != written {
			written = now
			os.WriteFile(shared, []byte(now), 0o600)
		}
	}
	report(0)
	defer os.Remove(shared)
	// Clones made from an older system keep their own disks.
	os.Remove(filepath.Join(base, "ok"))
	os.Remove(filepath.Join(base, "disk.raw"))
	source, err := imageSource(store.LoadSettings())
	if err != nil {
		return err
	}
	if err := fetchImage(ctx, downloader(), source.Folder, img, func(at float64) { report(20 * at) }); err != nil {
		if errors.Is(err, ErrUnreachable) {
			return fmt.Errorf("连不上下载源，请在设置里换一个，或检查系统代理: %w", err)
		}
		return err
	}
	report(20)
	if out, err := exec.Command("/usr/bin/tar", "-xf", filepath.Join(img, image), "-C", img).CombinedOutput(); err != nil {
		return fmt.Errorf("解压失败: %s", out)
	}
	disk := filepath.Join(base, "disk.raw")
	if err := os.Rename(filepath.Join(img, "disk.raw"), disk); err != nil {
		return err
	}
	if err := os.Truncate(disk, 20<<30); err != nil {
		return err
	}
	os.Remove(filepath.Join(base, "efi.vars"))
	for _, name := range []string{"ctl", "share", "seed"} {
		path := filepath.Join(base, name)
		os.RemoveAll(path)
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
		os.Chmod(path, 0o777)
	}
	userData, err := os.ReadFile(resource("guest", "user-data"))
	if err != nil {
		return err
	}
	os.WriteFile(filepath.Join(base, "seed", "user-data"), userData, 0o600)
	os.WriteFile(filepath.Join(base, "seed", "meta-data"), fmt.Appendf(nil, "instance-id: cage-%d\n", time.Now().Unix()), 0o600)
	seed := filepath.Join(base, "seed.iso")
	os.Remove(seed)
	if out, err := exec.Command("/usr/bin/hdiutil", "makehybrid", "-quiet", "-iso", "-joliet",
		"-default-volume-name", "cidata", "-o", seed, filepath.Join(base, "seed")).CombinedOutput(); err != nil {
		return fmt.Errorf("hdiutil: %s", out)
	}
	args := []string{"--dir", base, "--install", "--seed", seed}
	if source.Apt != "" {
		if err := os.WriteFile(filepath.Join(base, "ctl", "mirror"), []byte(source.Apt), 0o644); err != nil {
			return err
		}
	}
	if system, ok := SystemProxy(); ok {
		args = append(args, "--relay", system.Address())
		// Tells the setup script to download through it.
		if err := os.WriteFile(filepath.Join(base, "ctl", "relay"), nil, 0o644); err != nil {
			return err
		}
	}
	report(23)
	ctl := filepath.Join(base, "ctl")
	stop := watch(func() { report(setupPercent(ctl)) })
	err = runVM(ctx, nil, nil, args...)
	stop()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(base, "ctl", "installed")); err != nil {
		return errors.New("详见 base/ctl/setup.log")
	}
	os.Remove(seed)
	return os.WriteFile(filepath.Join(base, "ok"), []byte(baseVersion), 0o600)
}

// fetchImage leaves the verified cloud image of the folder at source in dir.
func fetchImage(ctx context.Context, client *http.Client, source, dir string, done func(float64)) error {
	sums, err := text(ctx, client, source+"SHA512SUMS")
	if err != nil {
		return err
	}
	var want string
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == image {
			want = f[0]
		}
	}
	if want == "" {
		return errors.New("校验清单里没有该镜像")
	}
	path := filepath.Join(dir, image)
	if sum, err := fileSum(path, sha512.New()); err == nil && sum == want {
		return nil
	}
	os.Remove(path)
	if err := download(ctx, client, source+image, path, done); err != nil {
		return err
	}
	if sum, err := fileSum(path, sha512.New()); err != nil || sum != want {
		os.Remove(path)
		return errors.New("镜像校验不通过")
	}
	return nil
}
