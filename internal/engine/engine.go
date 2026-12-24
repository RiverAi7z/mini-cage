// Package engine runs one environment: its network and its virtual machine.
// It is a process of its own, so environments outlive the manager window.
package engine

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	baseVersion = "5"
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
	path := filepath.Join(store.EnvDir(id), "status.json")
	// Replaced in one step: the manager reads it as it changes.
	if os.WriteFile(path+".tmp", raw, 0o600) == nil {
		os.Rename(path+".tmp", path)
	}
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
	raw, _ := os.ReadFile(filepath.Join(store.EnvDir(id), "ctl", "desktop-version"))
	return strings.TrimSpace(string(raw))
}

// Country is the exit country the environment last found, such as "US".
func Country(id string) string {
	raw, _ := os.ReadFile(filepath.Join(store.EnvDir(id), "ctl", "region"))
	if f := strings.Fields(string(raw)); len(f) > 0 && len(f[0]) == 2 && f[0] != "??" {
		return f[0]
	}
	return ""
}

// Start launches the engine of an environment in the background.
func Start(id string) error {
	if store.Running(id) {
		Focus(id)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := store.EnvDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(dir, "engine.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(exe, "engine", id)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func signalPID(path string, sig syscall.Signal) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	return err == nil && pid > 1 && syscall.Kill(pid, sig) == nil
}

// Stop shuts the environment down.
func Stop(id string) {
	if !store.Running(id) {
		return
	}
	// The engine passes it on to the machine, or gives up what it is doing.
	signalPID(filepath.Join(store.EnvDir(id), "engine.pid"), syscall.SIGTERM)
}

// Resume asks a paused environment to check its way out and go on.
func Resume(id string) {
	if store.Running(id) {
		signalPID(filepath.Join(store.EnvDir(id), "engine.pid"), syscall.SIGUSR1)
	}
}

// Focus brings the environment's window to the front.
func Focus(id string) { signalPID(filepath.Join(store.EnvDir(id), "pid"), syscall.SIGUSR2) }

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
	resume := make(chan os.Signal, 1)
	signal.Notify(resume, syscall.SIGUSR1)
	lock, err := store.Lock(filepath.Join(dir, "engine.lock"), false)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errors.New("环境已在运行")
	} else if err != nil {
		return err
	}
	defer lock.Close()
	os.WriteFile(filepath.Join(dir, "engine.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)

	// SIGTERM stops whatever child is running; the deferred cleanup follows.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	cancelled := make(chan struct{})
	go func() { <-stop; close(cancelled) }()

	os.Remove(filepath.Join(dir, "hold"))
	defer os.Remove(filepath.Join(dir, "hold"))
	err = run(env, dir, cancelled, resume)
	select {
	case <-cancelled:
		err = nil
	default:
	}
	if err != nil {
		setStatus(id, StageError, err.Error())
		return err
	}
	setStatus(id, "", "")
	return nil
}

func run(env store.Env, dir string, cancelled <-chan struct{}, resume <-chan os.Signal) error {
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
	os.WriteFile(filepath.Join(dir, "ctl", "workdir"), []byte(workdir), 0o644)
	os.Remove(filepath.Join(dir, "ctl", "ready"))
	for _, name := range []string{"stage", "step", "apt-status", "percent", "show", "front", "freezes"} {
		os.Remove(filepath.Join(dir, "ctl", name))
	}
	disk := filepath.Join(dir, "disk.raw")
	way := &progress{id: env.ID}
	// Where booting begins on the way: installing the system, when it has to
	// be done, takes most of it.
	booting := 0.0
	if _, err := os.Stat(disk); err != nil {
		way.set(StageBase, 0)
		if !baseReady() {
			booting = 85
			// Claude Desktop is still to be downloaded once it boots.
			if env.Type == store.Desktop {
				booting = 60
			}
		}
		report := func(percent float64) { way.set(StageBase, percent*booting/100) }
		if err := ensureBase(cancelled, report); err != nil {
			return fmt.Errorf("系统安装失败: %w", err)
		}
		// An APFS clone: instant, and takes space only as it diverges.
		for _, name := range []string{"efi.vars", "disk.raw"} {
			from, to := filepath.Join(store.BaseDir(), name), filepath.Join(dir, name)
			if out, err := exec.Command("/bin/cp", "-c", from, to+".part").CombinedOutput(); err != nil {
				return fmt.Errorf("复制系统失败: %s", out)
			}
			if err := os.Rename(to+".part", to); err != nil {
				return err
			}
		}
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
	settings := store.LoadSettings().Filled()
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
	for _, name := range []string{"session.sh", "region.py", "windows.py"} {
		raw, err := os.ReadFile(resource("guest", name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "ctl", name), raw, 0o644); err != nil {
			return err
		}
	}
	os.WriteFile(filepath.Join(dir, "ctl", "type"), []byte(env.Type), 0o644)
	os.WriteFile(filepath.Join(dir, "ctl", "locale"), []byte(env.Locale), 0o644)
	if os.Getenv("CAGE_DEBUG") != "" {
		os.WriteFile(filepath.Join(dir, "ctl", "debug"), nil, 0o644)
	} else {
		os.Remove(filepath.Join(dir, "ctl", "debug"))
	}
	boot(8)
	ctl := filepath.Join(dir, "ctl")
	defer watch(func() {
		if _, err := os.Stat(filepath.Join(ctl, "ready")); err != nil {
			boot(bootPercent(ctl))
		}
	})()
	return runVM(cancelled, guard.changed, "--dir", dir, "--name", env.Name, "--relay", door.address(),
		"--share", env.SharedDir(), "--lang", store.Language(), "--appearance", settings.Appearance,
		"--cpus", strconv.Itoa(settings.CPUs), "--memory", strconv.Itoa(settings.Memory))
}

// runVM runs the virtual machine helper until the guest powers off.
func runVM(cancelled <-chan struct{}, changed <-chan struct{}, args ...string) error {
	cmd := exec.Command(resource("CageVM.app", "Contents", "MacOS", "CageVM"), args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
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
		case err := <-done:
			if err != nil {
				return errors.New("虚拟机异常退出")
			}
			return nil
		case <-cancelled:
			cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				cmd.Process.Kill()
				<-done
			}
			return errors.New("已停止")
		}
	}
}

func baseReady() bool {
	version, err := os.ReadFile(filepath.Join(store.BaseDir(), "ok"))
	return err == nil && string(version) == baseVersion
}

// ensureBase installs the guest system once; environments are clones of it.
// report hears how far it is, from 0 to 100.
func ensureBase(cancelled <-chan struct{}, report func(float64)) error {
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
	own := report
	report = func(percent float64) {
		mu.Lock()
		defer mu.Unlock()
		own(percent)
		os.WriteFile(shared, []byte(strconv.FormatFloat(percent, 'f', 1, 64)), 0o600)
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
	if err := fetchImage(downloader(), source.Folder, img, cancelled, func(at float64) { report(20 * at) }); err != nil {
		if errors.Is(err, errUnreachable) {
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
	err = runVM(cancelled, nil, args...)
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

// counting tells done the share of total read so far.
type counting struct {
	io.Reader
	read, total int64
	done        func(float64)
}

func (c *counting) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.read += int64(n)
	if c.total > 0 {
		c.done(float64(c.read) / float64(c.total))
	}
	return n, err
}

// fetchImage leaves the verified cloud image of the folder at source in dir.
func fetchImage(client *http.Client, source, dir string, cancelled <-chan struct{}, done func(float64)) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-cancelled:
			cancel()
		case <-ctx.Done():
		}
	}()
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
	sum := func() string {
		f, err := os.Open(path)
		if err != nil {
			return ""
		}
		defer f.Close()
		h := sha512.New()
		io.Copy(h, f)
		return hex.EncodeToString(h.Sum(nil))
	}
	if sum() == want {
		return nil
	}
	os.Remove(path)
	if err := download(ctx, client, source+image, path, done); err != nil {
		return err
	}
	if sum() != want {
		os.Remove(path)
		return errors.New("镜像校验不通过")
	}
	return nil
}
