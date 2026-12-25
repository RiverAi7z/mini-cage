package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"minicage/internal/engine"
	"minicage/internal/store"
)

// A test has no app whose main thread to go to.
func init() { onMain = func(fn func()) { fn() } }

func shot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("CAGE_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(dir + "/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tt.Frame()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func start(t *testing.T, language string) (*manager, *ui.Tester) {
	t.Setenv("CAGE_DATA", t.TempDir())
	if err := store.SaveSettings(store.Settings{Language: language}); err != nil {
		t.Fatal(err)
	}
	m := newManager()
	tt := ui.NewTester(m.view, 860, 580)
	tt.SetDark(true)
	return m, tt
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func TestEnvironments(t *testing.T) {
	m, tt := start(t, "zh")
	shot(t, tt, "new")

	m.name.Set("工作")
	m.address.Set("gate.example.net:7000:alice:secret")
	tt.Frame()
	click(t, tt, "创建")
	envs, err := store.List()
	if err != nil || len(envs) != 1 || envs[0].Proxy != "http://alice:secret@gate.example.net:7000" || envs[0].Type != store.Browser {
		t.Fatalf("saved %+v, %v", envs, err)
	}
	// Once entered, only the host and port show.
	if _, ok := tt.Find("修改代理"); !ok {
		t.Error("the saved proxy is still an open field")
	}
	for _, hidden := range []string{"alice", "secret", "http://alice:secret@gate.example.net:7000"} {
		if _, ok := tt.Find(hidden); ok {
			t.Errorf("%q shows", hidden)
		}
	}
	if _, ok := tt.Find("保存"); ok {
		t.Error("an unchanged environment offers to save")
	}
	m.locale.Set("ja-JP")
	tt.Frame()
	click(t, tt, "保存")
	if envs, _ = store.List(); envs[0].Locale != "ja-JP" {
		t.Fatalf("language not saved: %+v", envs[0])
	}
	shot(t, tt, "env")

	click(t, tt, "新建环境")
	m.name.Set("桌面")
	m.kind.Set(1)
	tt.Frame()
	click(t, tt, "创建")
	if envs, _ = store.List(); len(envs) != 1 {
		t.Fatalf("a desktop environment was made without a folder: %+v", envs)
	}
	m.pickWorkdir(store.Root())
	if m.workdir.Peek() != "" {
		t.Error("Cage's own data was accepted as a working folder")
	}
	m.pickWorkdir(t.TempDir())
	tt.Frame()
	click(t, tt, "创建")
	if envs, _ = store.List(); len(envs) != 2 || envs[1].Type != store.Desktop || envs[1].Workdir == "" {
		t.Fatalf("saved %+v", envs)
	}
	shot(t, tt, "desktop")
	click(t, tt, "工作")
	if m.name.Peek() != "工作" || m.locale.Peek() != "ja-JP" {
		t.Errorf("selecting shows %q %q", m.name.Peek(), m.locale.Peek())
	}
	tt.SetDark(false)
	shot(t, tt, "env-light")
	tt.SetDark(true)
	rows := m.rows.Peek()
	rows = append([]row(nil), rows...)
	rows[0].Stage, rows[0].Percent = engine.StageBase, 42
	m.rows.Set(rows)
	tt.Frame()
	shot(t, tt, "installing")
	if _, ok := tt.Find("42%"); !ok {
		t.Error("no progress shows while installing")
	}
}

func TestPool(t *testing.T) {
	m, tt := start(t, "zh")
	click(t, tt, "代理池")
	shot(t, tt, "pool-empty")
	m.pool.text.Set("gate.example.net:7000:alice:secret\n10.0.0.2:8080\nnonsense")
	tt.Frame()
	click(t, tt, "导入")
	nodes, err := store.Pool()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("pool %+v, %v", nodes, err)
	}
	if m.pool.text.Peek() != "nonsense" {
		t.Errorf("the bad line is not kept: %q", m.pool.text.Peek())
	}
	m.pool.text.Set("10.0.0.2:8080")
	tt.Frame()
	click(t, tt, "导入")
	if r := m.pool.result.Peek(); r.Added != 0 || r.Known != 1 {
		t.Errorf("imported again: %+v", r)
	}
	shot(t, tt, "pool")
	click(t, tt, "删除 10.0.0.2:8080")
	if nodes, _ = store.Pool(); len(nodes) != 1 {
		t.Errorf("not removed: %+v", nodes)
	}
}

func TestLanguage(t *testing.T) {
	m, tt := start(t, "zh")
	click(t, tt, "设置")
	shot(t, tt, "settings")
	m.setLanguage("en")
	tt.Frame()
	if _, ok := tt.Find("Proxy pool"); !ok {
		t.Error("the sidebar is not in English")
	}
	shot(t, tt, "settings-en")
	for _, text := range []string{"Language", "Appearance", "Processors", "System image", "mihomo"} {
		if _, ok := tt.Find(text); !ok {
			t.Errorf("settings lack %q", text)
		}
	}
	click(t, tt, "New environment")
	shot(t, tt, "new-en")
	m.setLanguage("zh")
	tt.Frame()
	if _, ok := tt.Find("代理池"); !ok {
		t.Error("the sidebar is not back in Chinese")
	}
}

// The test button works off the main thread and reports back.
func TestProxyTestReports(t *testing.T) {
	m, tt := start(t, "zh")
	m.address.Set("127.0.0.1:1") // nothing listens there
	tt.Frame()
	click(t, tt, "测试连接")
	for deadline := time.Now().Add(20 * time.Second); m.tested.Peek().Error == ""; {
		if time.Now().After(deadline) {
			t.Fatalf("no result: %+v", m.tested.Peek())
		}
		time.Sleep(50 * time.Millisecond)
		tt.Frame()
	}
}

// A typed proxy is put away when the field is left, and the switch still
// decides what it speaks.
func TestProxyEntry(t *testing.T) {
	m, tt := start(t, "zh")
	click(t, tt, "代理")
	tt.Type("gate.example.net:7000:alice:secret")
	tt.Frame()
	click(t, tt, "名称")
	if _, ok := tt.Find("修改代理"); !ok || !m.entered.Peek() {
		t.Fatal("leaving the field did not put the proxy away")
	}
	click(t, tt, "SOCKS5")
	m.name.Set("x")
	tt.Frame()
	click(t, tt, "创建")
	if envs, _ := store.List(); len(envs) != 1 || envs[0].Proxy != "socks5://alice:secret@gate.example.net:7000" {
		t.Fatalf("saved %+v", envs)
	}
	click(t, tt, "修改代理")
	if m.entered.Peek() {
		t.Error("clicking it does not open the field again")
	}
	click(t, tt, "名称")
	click(t, tt, "清除代理")
	if m.address.Peek() != "" {
		t.Error("not cleared")
	}
}

// A paused environment says why and offers to go on.
func TestPaused(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	if err := store.SaveSettings(store.Settings{Language: "zh"}); err != nil {
		t.Fatal(err)
	}
	e, err := store.Save(store.Env{Name: "工作"})
	if err != nil {
		t.Fatal(err)
	}
	dir := store.EnvDir(e.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// As an engine leaves things: its lock held, and why it paused.
	lock, err := store.Lock(filepath.Join(dir, "engine.lock"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := os.WriteFile(filepath.Join(dir, "hold"), []byte(engine.HoldOffline), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newManager()
	tt := ui.NewTester(m.view, 860, 580)
	click(t, tt, "工作")
	expect := func(want, not string) {
		t.Helper()
		if _, ok := tt.Find(want); !ok {
			t.Errorf("missing %q", want)
		}
		if _, ok := tt.Find(not); ok {
			t.Errorf("shows %q", not)
		}
	}
	expect("网络已断开，环境已暂停", "启动")
	expect("已暂停", "恢复")
	shot(t, tt, "paused")
	// Under the pointer the button says what it would do.
	at, ok := tt.Find("已暂停")
	if !ok {
		t.Fatal("no state button")
	}
	button := ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}
	tt.MoveTo(button)
	tt.Frame()
	expect("恢复", "已暂停")

	// Running: the state, then the way to stop it.
	if err := os.Remove(filepath.Join(dir, "hold")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ctl"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(`{"stage":"running"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m.rows.Set(load())
	tt.MoveTo(ui.Point{X: 500, Y: 500})
	tt.Frame()
	// The dot in the sidebar is labelled "运行中" as well: look for what is not.
	if _, ok := tt.Find("停止"); ok {
		t.Error("offers to stop without the pointer on it")
	}
	shot(t, tt, "running")
	tt.MoveTo(button)
	tt.Frame()
	if _, ok := tt.Find("停止"); !ok {
		t.Error("no way to stop under the pointer")
	}
}

// Clicking an environment shows it; clicking twice opens its window.
func TestDoubleClickOpens(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	if err := store.SaveSettings(store.Settings{Language: "zh"}); err != nil {
		t.Fatal(err)
	}
	e, err := store.Save(store.Env{Name: "工作"})
	if err != nil {
		t.Fatal(err)
	}
	m := newManager()
	var opened []string
	m.launch = func(id string) error { opened = append(opened, id); return nil }
	tt := ui.NewTester(m.view, 860, 580)
	click(t, tt, "工作")
	if len(opened) != 0 {
		t.Fatal("one click opened the window")
	}
	r, ok := tt.Find("工作")
	if !ok {
		t.Fatal("not listed")
	}
	tt.ClickCount(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 2)
	if len(opened) != 1 || opened[0] != e.ID {
		t.Fatalf("opened %v", opened)
	}
}

// Long lists stay usable: searched, filtered, and what was just made in sight.
func TestManyOfEach(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	if err := store.SaveSettings(store.Settings{Language: "zh"}); err != nil {
		t.Fatal(err)
	}
	var nodes []store.Node
	for i := range 150 {
		n := store.Node{Proxy: fmt.Sprintf("socks5://u:p@203.0.113.%d:%d", i, 10000+i)}
		switch i % 3 {
		case 0:
			n.Country, n.Latency = "US", int64(900-i)
		case 1:
			n.Failed = "连接超时"
		}
		nodes = append(nodes, n)
	}
	if err := store.SavePool(nodes); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		if _, err := store.Save(store.Env{Name: fmt.Sprintf("环境 %02d", i+1), Proxy: nodes[i].Proxy}); err != nil {
			t.Fatal(err)
		}
	}
	m := newManager()
	tt := ui.NewTester(m.view, 740, 480)

	m.search.Set("环境 3")
	if got := len(m.shownEnvs()); got != 10 {
		t.Errorf("searching a name: %d", got)
	}
	m.search.Set("203.0.113.7:")
	if got := len(m.shownEnvs()); got != 1 {
		t.Errorf("searching an address: %d", got)
	}
	m.search.Set("")

	// The picker finds one among many, and takes it.
	click(t, tt, "从代理池选择")
	tt.Frame()
	if first := m.choices()[0]; first.UsedBy != "" || first.Country != "US" {
		t.Errorf("the free and working come first: %+v", first)
	}
	tt.Type("10101")
	tt.Frame()
	click(t, tt, "203.0.113.101:10101")
	if m.address.Peek() != nodes[101].Proxy || m.picking.Peek() {
		t.Errorf("picked %q", m.address.Peek())
	}

	click(t, tt, "新建环境")
	m.name.Set("刚建的")
	tt.Frame()
	click(t, tt, "创建")
	tt.Frame()
	if _, ok := tt.Find("刚建的"); !ok {
		t.Error("the new environment is out of sight")
	}

	click(t, tt, "代理池")
	m.pool.filter.Set(failed)
	tt.Frame()
	if got := len(m.shownPool()); got != 50 {
		t.Errorf("failed: %d", got)
	}
	m.purge()
	if left, _ := store.Pool(); len(left) != 100 {
		t.Errorf("left after removing the failed: %d", len(left))
	}
}

// Settings are kept as they are chosen.
func TestSettings(t *testing.T) {
	_, tt := start(t, "zh")
	var looks []string
	m := newManager()
	m.appear = func(a string) { looks = append(looks, a) }
	tt = ui.NewTester(m.view, 860, 580)
	click(t, tt, "设置")
	click(t, tt, "深色")
	if got := store.LoadSettings().Appearance; got != "dark" || len(looks) != 1 || looks[0] != "dark" {
		t.Errorf("appearance %q, applied %v", got, looks)
	}
	click(t, tt, "跟随系统")
	if got := store.LoadSettings(); got.Appearance != "" || got.Language != "zh" {
		t.Errorf("back to the Mac's: %+v", got)
	}
	if got := store.LoadSettings().Filled(); got.CPUs != 4 || got.Memory != 4 || got.Patience != 4 {
		t.Errorf("unset: %+v", got)
	}
}

// Where things are fetched from: versions of mihomo, and the image.
func TestSources(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	if err := store.SaveSettings(store.Settings{Language: "zh"}); err != nil {
		t.Fatal(err)
	}
	m := newManager()
	var fail error = fmt.Errorf("%w: dial tcp: i/o timeout", engine.ErrUnreachable)
	m.fetchReleases = func(context.Context) ([]engine.Release, error) {
		if fail != nil {
			return nil, fail
		}
		return []engine.Release{{Version: "v1.20.0", Date: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)},
			{Version: "v1.19.35", Date: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)}}, nil
	}
	tt := ui.NewTester(m.view, 860, 800)
	click(t, tt, "设置")
	shot(t, tt, "settings")
	settle := func(want string) {
		t.Helper()
		for range 100 {
			tt.Frame()
			if _, ok := tt.Find(want); ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("never showed %q", want)
	}

	// GitHub out of reach: say so, and offer the ways round.
	click(t, tt, "更换")
	settle("连不上下载源")
	for _, way := range []string{"重试", "打开下载页", "选择文件"} {
		if _, ok := tt.Find(way); !ok {
			t.Errorf("no %q when unreachable", way)
		}
	}
	shot(t, tt, "versions-unreachable")
	fail = nil
	click(t, tt, "重试")
	settle("v1.20.0")
	shot(t, tt, "versions")
	m.listing.Set(false)
	tt.Frame()

	// Opened again, the list kept is shown and nothing is asked.
	asked := 0
	m.fetchReleases = func(context.Context) ([]engine.Release, error) {
		asked++
		return nil, engine.ErrUnreachable
	}
	click(t, tt, "更换")
	settle("v1.20.0")
	if asked != 0 {
		t.Errorf("asked %d times with a list just fetched", asked)
	}
	// Asked for again and not to be had, the list stays, with why.
	click(t, tt, "刷新")
	settle("连不上下载源")
	if _, ok := tt.Find("v1.20.0"); !ok || asked != 1 {
		t.Errorf("asked %d times, list kept: %v", asked, ok)
	}
	m.listing.Set(false)
	tt.Frame()

	// A day old, the list still shows at once and is asked for quietly.
	old := []byte(`{"At":"2026-01-01T00:00:00Z","List":[{"Version":"v1.18.0"}]}`)
	if err := os.WriteFile(filepath.Join(store.Root(), "releases.json"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "更换")
	settle("v1.18.0")
	for range 100 {
		tt.Frame()
		if asked == 2 && !m.releases.Peek().Loading {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := tt.Find("连不上下载源"); ok || asked != 2 {
		t.Errorf("asked %d times, complained: %v", asked, ok)
	}
	m.listing.Set(false)
	tt.Frame()

	click(t, tt, "下载源")
	tt.Frame()
	if err := tt.ChooseMenuItem("自定义"); err != nil {
		t.Skipf("menu: %v", err)
	}
	tt.Frame()
	click(t, tt, "镜像目录")
	tt.Type("https://mirror.example/trixie/latest/")
	tt.Frame()
	got := store.LoadSettings()
	if got.ImageSource != "custom" || got.ImageURL != "https://mirror.example/trixie/latest/" {
		t.Errorf("custom source %+v", got)
	}
	shot(t, tt, "settings-custom")
}

// The lines of the sidebar carry what else can be done with an environment.
func TestSidebarMenu(t *testing.T) {
	m, tt := start(t, "zh")
	for _, name := range []string{"甲", "乙"} {
		if _, err := store.Save(store.Env{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	m.refresh()
	m.open(m.rows.Peek()[0].Env)
	launched := 0
	m.launch = func(string) error { launched++; return nil }
	tt.Frame()
	menu := []string{"打开共享文件夹", "导出…", "-", "停止", "删除"}
	shows := func(how string) {
		t.Helper()
		if got := tt.Menu(); !slices.Equal(got, menu) {
			t.Fatalf("%s: the menu is %q", how, got)
		}
	}

	// The ⋯ opens the menu and does nothing to the line it is on.
	click(t, tt, "更多 乙")
	shows("⋯")
	if m.name.Peek() != "甲" || launched != 0 {
		t.Errorf("the ⋯ chose %q and started %d", m.name.Peek(), launched)
	}
	tt.CloseMenu()

	if err := tt.RightClick("乙"); err != nil {
		t.Fatal(err)
	}
	shows("right click")
	// Deleting one that is not on show leaves the one that is, and the page.
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	m.page.Set(pageSettings)
	tt.Frame()
	click(t, tt, "删除")
	envs, _ := store.List()
	if len(envs) != 1 || envs[0].Name != "甲" || m.name.Peek() != "甲" || m.page.Peek() != pageSettings {
		t.Errorf("left %+v, on show %q, page %d", envs, m.name.Peek(), m.page.Peek())
	}
	m.page.Set(pageEnv)
	tt.Frame()
	if err := tt.Hover("甲"); err != nil {
		t.Fatal(err)
	}
	shot(t, tt, "sidebar")
}

// What was started goes on when its window is closed, and ends up in the next.
func TestOutlivesTheWindow(t *testing.T) {
	m, tt := start(t, "zh")
	arrived := make(chan func(), 8)
	old := onMain
	onMain = func(fn func()) { arrived <- fn }
	defer func() { onMain = old }()
	deliver := func() {
		t.Helper()
		select {
		case fn := <-arrived:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("nothing arrived")
		}
	}
	change := func() chan struct{} {
		release := make(chan struct{})
		m.changeCore(func(func(float64)) error { <-release; return errors.New("文件太大") })
		return release
	}

	// No window when it ends.
	release := change()
	tt.Close()
	close(release)
	deliver()
	if c := m.core.Peek(); c.Busy || c.Problem != "文件太大" {
		t.Fatalf("closed: %+v", c)
	}

	// Another window open by the time it ends.
	release = change()
	next := ui.NewTester(m.view, 860, 580)
	click(t, next, "设置")
	close(release)
	deliver()
	next.Frame()
	if c := m.core.Peek(); c.Busy {
		t.Fatalf("reopened: %+v", c)
	}
	if _, ok := next.Find("文件太大"); !ok {
		t.Error("the open window does not show what came of it")
	}
}

// Updating the browser is on unless switched off.
func TestAutoUpdate(t *testing.T) {
	m, tt := start(t, "zh")
	m.name.Set("工作")
	tt.Frame()
	click(t, tt, "创建")
	if envs, _ := store.List(); envs[0].HoldBrowser {
		t.Fatal("a new environment is held back")
	}
	click(t, tt, "自动更新")
	click(t, tt, "保存")
	if envs, _ := store.List(); !envs[0].HoldBrowser {
		t.Fatal("switching it off was not saved")
	}
	m.open(m.rows.Peek()[0].Env)
	if m.update.Peek() {
		t.Error("shown as on")
	}
}

// An environment is written to a file and comes back from it as another.
func TestBackupAndBack(t *testing.T) {
	m, tt := start(t, "zh")
	e, err := store.Save(store.Env{Name: "工作"})
	if err != nil {
		t.Fatal(err)
	}
	dir := store.EnvDir(e.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"disk.raw", "efi.vars", "system"} {
		os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600)
	}
	m.refresh()
	m.open(e)
	tt.Frame()
	wait := func(what string, done func() bool) {
		t.Helper()
		for range 500 {
			tt.Frame()
			if done() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	to, said := filepath.Join(t.TempDir(), "a.cage"), ""
	m.exportTo(e.ID, to, func(path string) { said = path })
	wait("not exported: "+m.problem.Peek(), func() bool { return said == to && m.exporting.Peek() == "" })
	m.importFrom(to)
	wait("not imported: "+m.problem.Peek(), func() bool { return len(m.rows.Peek()) == 2 && !m.importing.Peek() })
	if m.name.Peek() != "工作 2" {
		t.Errorf("on show: %q", m.name.Peek())
	}
	shot(t, tt, "imported")
	m.importFrom(filepath.Join(dir, "efi.vars"))
	wait("a wrong file went unsaid", func() bool { return m.problem.Peek() == "不是 Cage 的备份文件" })
}

// A newer Cage is installed from here only with every environment stopped.
func TestSelfUpdate(t *testing.T) {
	m, tt := start(t, "zh")
	done := make(chan string, 1)
	var fail error
	m.install = func(_ context.Context, report func(int)) error { report(40); return fail }
	m.relaunch = func() { done <- "relaunched" }
	m.page.Set(pageSettings)
	m.newer.Set("9.0.0")
	tt.Frame()
	if _, ok := tt.Find("新版本 9.0.0 · 下载"); !ok {
		t.Error("a build that cannot replace itself does not point at the download")
	}
	m.replaces.Set(true)
	tt.Frame()

	e, err := store.Save(store.Env{Name: "工作"})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(store.EnvDir(e.ID), 0o700)
	lock, err := store.Claim(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(store.EnvDir(e.ID), "status.json"), []byte(`{"stage":"running"}`), 0o600)
	m.selfUpdate(nil)
	if got := m.updating.Peek(); got.Busy || got.Problem != "请先停止所有环境" {
		t.Fatalf("with one running: %+v", got)
	}
	lock.Close()

	wait := func(what string, ready func() bool) {
		t.Helper()
		for range 500 {
			tt.Frame()
			if ready() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	fail = errors.New("offline")
	m.selfUpdate(nil)
	wait("the failure went unsaid", func() bool { return m.updating.Peek().Problem == "更新失败" })
	shot(t, tt, "update-failed")

	fail = nil
	wait("still counted as busy", func() bool { return busy.Load() == 0 })
	m.selfUpdate(nil)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("not relaunched")
	}
}

// The menu looks for a newer version and answers whatever it finds.
func TestCheckFromMenu(t *testing.T) {
	m, tt := start(t, "zh")
	found := "0.3.0"
	var fail error
	answer := 1
	asked := make(chan string, 4)
	m.latest = func(context.Context) (string, error) { return found, fail }
	m.replaceable = func() bool { return true }
	var said string
	m.ask = func(_ *mygo.Window, message, detail string, buttons ...string) int {
		said = detail
		asked <- message + " / " + strings.Join(buttons, " ")
		return answer
	}
	installed := make(chan string, 1)
	m.install = func(context.Context, func(int)) error { installed <- "installed"; return errors.New("no") }
	check := func(want string) {
		t.Helper()
		for range 500 {
			tt.Frame()
			if !m.asking {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		m.askForUpdate("0.3.0")
		for range 500 {
			tt.Frame()
			select {
			case got := <-asked:
				if got != want {
					t.Errorf("asked %q, want %q", got, want)
				}
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		t.Fatalf("never asked %q", want)
	}
	check("已是最新版本 / 好")
	if said != "最新版本 0.3.0，当前版本 0.3.0。" {
		t.Errorf("said %q", said)
	}
	fail = errors.New("offline")
	check("无法检查更新 / 好")
	fail, found = nil, "9.0.0"
	check("发现新版本 / 更新 稍后") // later
	// Accepted: it installs, and says so when that fails.
	answer = 0
	check("发现新版本 / 更新 稍后")
	for range 500 {
		tt.Frame()
		select {
		case got := <-asked:
			if got != "更新失败 / 好" || len(installed) != 1 || m.page.Peek() != pageSettings {
				t.Errorf("after accepting: %q, installs %d, page %d", got, len(installed), m.page.Peek())
			}
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("the failure went unsaid")
}

// The application menu keeps the two items under Cage's own name.
func TestAppMenu(t *testing.T) {
	var chosen []string
	menu := appMenu(func() { chosen = append(chosen, "check") }, func() { chosen = append(chosen, "settings") })
	for _, item := range menu[0].Submenu {
		if item.Click != nil {
			item.Click(item, nil)
		}
	}
	if strings.Join(chosen, " ") != "check settings" {
		t.Errorf("chose %q", chosen)
	}
}
