package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/sfsymbols"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"minicage/internal/engine"
	"minicage/internal/proxy"
	"minicage/internal/store"
)

// row is an environment with what it is doing.
type row struct {
	store.Env
	engine.Status
	Country string
	Version string // of Claude Desktop
	Chrome  string // the version the environment last started with
	Size    int64  // on disk
}

func load() []row {
	envs, _ := store.List()
	rows := make([]row, len(envs))
	for i, e := range envs {
		rows[i] = row{Env: e, Status: engine.Read(e.ID), Country: engine.Country(e.ID),
			Chrome: engine.BrowserVersion(e.ID), Size: size(e.ID)}
		if e.Type == store.Desktop {
			rows[i].Version = engine.DesktopVersion(e.ID)
		}
	}
	return rows
}

func (r row) running() bool { return r.Stage == engine.StageRunning }

func (r row) busy() bool {
	return r.Stage == engine.StageBase || r.Stage == engine.StageBoot || r.Stage == engine.StageDesktop
}

func (r row) paused() bool { return r.Stage == engine.StagePaused }

// alive is true while the environment has, or is getting, a machine.
func (r row) alive() bool { return r.running() || r.busy() || r.paused() }

// held says why a paused environment is paused.
func (r row) held() string {
	parts := strings.Fields(r.Message)
	switch {
	case r.Message == engine.HoldChecking:
		return tr("正在检查网络")
	case len(parts) == 3 && parts[0] == engine.HoldMoved:
		return tr("已暂停：出口国家变了") + " " + parts[1] + " → " + parts[2]
	case r.Message == engine.HoldAgain:
		return tr("仍然连不上代理")
	}
	return tr("网络已断开，环境已暂停")
}

// state says in words what the environment is doing.
func (r row) state() string {
	switch r.Stage {
	case engine.StageRunning:
		return tr("运行中")
	case engine.StageBase:
		return tr("正在安装系统")
	case engine.StageBoot:
		return tr("启动中")
	case engine.StageDesktop:
		switch r.Message {
		case "install":
			return tr("正在安装 Claude 桌面版")
		case "failed":
			return tr("安装失败，正在重试")
		case "upgrade":
			return tr("正在升级系统")
		}
		return tr("正在检查更新")
	case engine.StageError:
		return trMessage(r.Message)
	case engine.StagePaused:
		return r.held()
	}
	return tr("未运行")
}

// The pages of the right column.
const (
	pageEnv = iota
	pagePool
	pageSettings
)

type manager struct {
	window *mygo.Window
	// screen is the view of the window that is open, nil while none is.
	screen *ui.Context
	// fetchReleases asks GitHub for versions of mihomo.
	fetchReleases func(context.Context) ([]engine.Release, error)
	// appear sets how the app looks: "light", "dark" or "" for the Mac's way.
	appear func(string)
	// launch opens an environment's window, starting it first if need be.
	launch func(id string) error
	// pack gets the home folder out of a stopped environment, for a backup.
	pack func(dir, work string) error

	rows     *ui.Signal[[]row]
	page     *ui.Signal[int]
	language *ui.Signal[string] // "zh" or "en"
	deleting *ui.Signal[bool]
	question *ui.Signal[string]
	doomed   string // the environment the question is about
	// exporting is the environment a backup is being written of.
	exporting *ui.Signal[string]
	importing *ui.Signal[bool]
	// newer is the version of a newer Cage there is, or "". replaces: this
	// build can install it itself.
	newer    *ui.Signal[string]
	replaces *ui.Signal[bool]
	updating *ui.Signal[updating]
	// install puts the newest release in this app's place, and relaunch
	// starts it.
	install  func(ctx context.Context, report func(int)) error
	relaunch func()
	// What the menu's look for a newer version goes through; asking is one
	// under way, notice what it has to say while noticing.
	notice      *ui.Signal[notice]
	noticing    *ui.Signal[bool]
	latest      func(ctx context.Context) (string, error)
	replaceable func() bool
	asking      bool
	// relabel puts the menu bar into the interface's language.
	relabel func()
	// pointed is the environment whose line the pointer is on.
	pointed *ui.Signal[string]

	form
	pool poolPage

	search  *ui.Signal[string] // in the list of environments
	envList *ui.ListElement[row, string]

	// The picker of a proxy from the pool.
	picking   *ui.Signal[bool]
	pickQuery *ui.Signal[string]
	picks     *ui.Signal[[]choice]

	// What the settings page shows about mihomo, which outlasts the page.
	core     *ui.Signal[core]
	releases *ui.Signal[releases]
	listing  *ui.Signal[bool] // the versions are on show
}

func newManager() *manager {
	m := &manager{
		launch:        engine.Start,
		pack:          engine.Pack,
		fetchReleases: engine.Releases,
		appear:        appear,
		rows:          ui.NewSignalFunc(load(), slices.Equal[[]row]),
		page:          ui.NewSignal(pageEnv),
		language:      ui.NewSignal(store.Language()),
		deleting:      ui.NewSignal(false),
		question:      ui.NewSignal(""),
		pointed:       ui.NewSignal(""),
		exporting:     ui.NewSignal(""),
		importing:     ui.NewSignal(false),
		newer:         ui.NewSignal(""),
		replaces:      ui.NewSignal(false),
		updating:      ui.NewSignal(updating{}),
		install:       install,
		relaunch:      func() { mygo.App.Relaunch() },
		latest:        engine.Latest,
		replaceable:   func() bool { return mygo.Updater.Enabled() },
		noticing:      ui.NewSignal(false),
		notice:        ui.NewSignalFunc(notice{}, func(a, b notice) bool { return false }),
		relabel:       func() {},
		form:          newForm(),
		pool:          newPoolPage(),

		search:    ui.NewSignal(""),
		picking:   ui.NewSignal(false),
		pickQuery: ui.NewSignal(""),
		picks:     ui.NewSignalFunc([]choice(nil), slices.Equal[[]choice]),

		core:     ui.NewSignal(core{}),
		releases: ui.NewSignalFunc(releases{}, func(a, b releases) bool { return false }),
		listing:  ui.NewSignal(false),
	}
	english = m.language.Peek() == "en"
	if rows := m.rows.Peek(); len(rows) > 0 {
		m.open(rows[0].Env)
	}
	return m
}

func (m *manager) refresh() { m.rows.Set(load()) }

// onMain runs fn on the main thread; a test has no app to ask that of.
var onMain = mygo.RunOnMain

// post hands the outcome of work done in the background to the main thread.
// The window that asked may be closed by then, and what a closed one is sent
// is dropped: it goes to the one now open, or is applied for the next.
func (m *manager) post(fn func()) {
	onMain(func() {
		if m.screen != nil {
			m.screen.Post(fn)
		} else {
			fn()
		}
	})
}

func appear(appearance string) {
	source := mygo.ThemeSystem
	switch appearance {
	case "light":
		source = mygo.ThemeLight
	case "dark":
		source = mygo.ThemeDark
	}
	mygo.Theme.SetSource(source)
}

// sidebarColor sits behind the left column, a shade off the page.
var sidebarColor = s.LightDark(s.Hex("#f0eee6"), s.Hex("#1f1e1d"))

// The page's hover color is the light sidebar's own: the sidebar has its own.
var (
	sidebarHover    = s.LightDark(s.Hex("#e9e6dc"), s.Hex("#2c2c2a"))
	sidebarSelected = s.LightDark(s.Hex("#e3e0d4"), s.Hex("#393937"))
)

func symbol(name string, size float32) ui.Element {
	return sfsymbols.Symbol(name).Size(size).Element
}

// tinted is a symbol in a color of its own: symbols do not take the text
// color of what they are in.
func tinted(name string, size float32, color s.Color) ui.Element {
	return sfsymbols.Symbol(name).Size(size).Color(color).Element
}

// ghost is a button with no look until the pointer is over it.
func ghost(label string) ui.Element {
	return ui.ButtonBase().Label(label).Style(
		s.Radius(8), s.Gap(7), s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
}

// textButton is a quiet button of an icon and a word.
func textButton(icon, label string) ui.Element {
	return ghost(label).Style(s.Padding(6, 10), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
		tinted(icon, 11, s.Palette.TextMuted)
		ui.Text(label).Style(s.FontSize(12))
	})
}

// linkButton is the action of a line in a card: words alone, the card's lines
// being frame enough, and ending where the lines between them end.
func linkButton(label string) ui.Element {
	return ghost(label).Style(s.Padding(5, 8), s.Margin(0, -8, 0, 0), s.NoShrink(true)).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.TextColor(s.Palette.Accent))
	})
}

// primary is the page's main action.
func primary(icon, label string) ui.Element {
	button := ui.ButtonBase().Label(label).Style(
		s.Radius(8), s.Gap(7), s.Padding(7, 16), s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText),
		s.Hover(s.Background(s.Palette.AccentHover)),
	)
	button.Children(func() {
		if icon != "" {
			tinted(icon, 11, s.Palette.AccentText)
		}
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium))
	})
	return button
}

func iconButton(name, label string, size float32) ui.Element {
	return ghost(label).Tooltip(label).Style(s.Width(30), s.Height(30)).
		Children(func() { tinted(name, size, s.Palette.TextMuted) })
}

// pills is a pill-shaped switch, to be filled with segments.
func pills(selected *ui.Signal[int], label string) *ui.SegmentedParts {
	parts := ui.SegmentedBase(selected)
	parts.Group.Label(label).Style(s.Padding(2), s.Gap(2), s.Radius(9), s.Background(s.Palette.Background))
	return parts
}

// segment is one choice of a pill-shaped switch.
func segment(parts *ui.SegmentedParts, selected *ui.Signal[int], i int, label string) ui.Element {
	return parts.Segment().Label(label).Style(s.Gap(6), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
		if selected.Get() == i {
			return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
		}
		return s.TextColor(s.Palette.TextMuted)
	}))
}

// schemeSwitch chooses what a proxy that names no protocol speaks.
func schemeSwitch(selected *ui.Signal[int], disabled func() bool) {
	parts := pills(selected, tr("协议"))
	parts.Group.Style(s.FontSize(11)).Disabled(disabled)
	parts.Group.Children(func() {
		for i, label := range []string{"HTTP", "SOCKS5"} {
			segment(parts, selected, i, label).Style(s.Padding(4, 9)).Children(func() { ui.Text(label) })
		}
	})
}

// nodeMark shows what is known of a proxy of the pool.
func nodeMark(n store.Node, size float32) {
	switch {
	case n.Failed != "":
		tinted("xmark.octagon.fill", size, s.Palette.Danger)
	case n.Country != "":
		ui.Text(flag(n.Country))
	default:
		tinted("circle.dashed", size, s.Palette.TextMuted)
	}
}

// choosePath asks for a file or a folder. chosen runs off the main thread:
// what it does with the window goes through m.post.
func (m *manager) choosePath(options mygo.OpenDialogOptions, chosen func(path string)) {
	options.Parent = m.window
	go func() {
		if paths, err := mygo.Dialog.Open(options); err == nil && len(paths) > 0 {
			chosen(paths[0])
		}
	}()
}

func flag(country string) string {
	if len(country) != 2 || country[0] < 'A' || country[0] > 'Z' || country[1] < 'A' || country[1] > 'Z' {
		return ""
	}
	return string([]rune{rune(country[0]-'A') + 0x1F1E6, rune(country[1]-'A') + 0x1F1E6})
}

// serif is the face of headings, with glyphs for both scripts.
const serif = "Songti SC"

func (m *manager) view() {
	c := ui.Current()
	c.SetThemes(theme(false), theme(true))
	// For as long as this window: a closed one is followed by a new one.
	closed := make(chan struct{})
	m.screen = c
	ui.OnCleanup(func() {
		close(closed)
		if m.screen == c {
			m.screen = nil
		}
	})
	go func() {
		tick := time.NewTicker(700 * time.Millisecond)
		defer tick.Stop()
		for n := 0; ; n++ {
			select {
			case <-closed:
				return
			case <-tick.C:
				// Disks grow slowly: every few seconds is often enough.
				if n%8 == 0 {
					measure()
				}
				rows := load()
				c.Post(func() { m.rows.Set(rows) })
			}
		}
	}()

	// Either branch builds the same window: changing language builds it anew.
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(func() bool { return m.language.Get() == "en" }, m.columns, m.columns)
	})
	ui.AlertDialog(m.pool.purging, func() string {
		return fmt.Sprintf("%s (%d)", tr("删除失败的代理"), m.pool.count(failed))
	}, func() string { m.language.Get(); return tr("用着它们的环境保留自己的设置。") },
		ui.AlertButton{Label: tr("取消")},
		ui.AlertButton{Label: tr("删除"), Destructive: true, OnClick: m.purge})
	m.noticeDialog()
	ui.AlertDialog(m.deleting, m.question, func() string { m.language.Get(); return tr("登录数据会一起删除。") },
		ui.AlertButton{Label: tr("取消")},
		ui.AlertButton{Label: tr("删除"), Destructive: true, OnClick: m.delete})
}

// Every page is one column of this width at most, in the middle of its half of
// the window, so that a title and its actions stay with what they are about.
const (
	contentWidth = 640
	gutter       = 28
)

// pageColumn lays out what is below a page's header.
func pageColumn(children func(), style ...s.Attr) {
	ui.Column().Style(s.Padding(8, gutter, 20, gutter), s.Align(s.Center)).Style(style...).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth), s.Grow(1), s.Gap(14)).Children(children)
	})
}

// header is the top of a page: its title on the line of the window's buttons,
// its actions at the other end.
func header(title func() string, actions func()) {
	dragStrip(func() {
		ui.Row().Style(s.Grow(1), s.MaxWidth(contentWidth), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.Font(serif), s.FontSize(18), s.Grow(1), s.Basis(0), s.MinWidth(0),
				s.MaxLines(1), s.Ellipsis("…"))
			actions()
		})
	})
}

// dragStrip is the top of a column, which the window is dragged by.
func dragStrip(children func()) {
	bar := ui.Current().TitleBar()
	ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Height(max(bar.Get().Height, 52)), s.NoShrink(true), s.Padding(0, gutter), s.Justify(s.Center), s.Align(s.Center))
	})).Children(children)
}

func (m *manager) columns() {
	ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(220), s.NoShrink(true), s.Background(sidebarColor)).Children(m.sidebar)
		ui.Box().Style(s.Width(1), s.NoShrink(true), s.Background(s.Palette.Border))
		ui.Column().Style(s.Grow(1)).Children(func() {
			ui.Show(func() bool { return m.page.Get() == pageEnv }, m.envPage, func() {
				ui.Show(func() bool { return m.page.Get() == pagePool }, m.poolView, m.settingsPage)
			})
		})
	})
}

// item is a line of the sidebar.
func item(label string, selected func() bool) ui.Element {
	return ui.ButtonBase().Label(label).Style(
		s.Padding(7, 9), s.Gap(9), s.Radius(8), s.Align(s.Center), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			if selected() {
				return s.Background(sidebarSelected)
			}
			return s.Hover(s.Background(sidebarHover))
		}),
	)
}

func (m *manager) sidebar() {
	dragStrip(func() {})
	ui.Column().Style(s.Grow(1), s.Padding(0, 8, 8, 8), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
			add := item(tr("新建环境"), func() bool { return m.page.Get() == pageEnv && m.selected.Get() == "" })
			add.Style(s.Grow(1))
			add.OnClick(m.create).Children(func() {
				ui.Row().Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center),
					s.Background(s.Palette.Accent)).Children(func() { tinted("plus", 9, s.Palette.AccentText) })
				ui.Text(tr("新建环境")).Style(s.FontWeight(s.Medium), s.TextColor(s.Palette.Accent))
			})
			ui.Show(func() bool { return m.importing.Get() }, func() {
				ui.Spinner().Label(tr("正在导入"))
			}, func() {
				iconButton("square.and.arrow.down", tr("导入环境"), 13).OnClick(m.importEnv)
			})
		})
		// Worth searching once they no longer show at a glance.
		ui.Show(func() bool { return len(m.rows.Get()) > searchFrom }, func() {
			ui.SearchField(m.search).Placeholder(tr("搜索环境")).Label(tr("搜索环境")).Style(s.Margin(8, 0, 0, 0))
		})
		m.envList = ui.List(m.shownEnvs, func(r row) string { return r.ID }, func(r row, _ ui.ListRow) { m.envItem(r) }).
			RowHeight(34).Label(tr("环境"))
		m.envList.Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Margin(8, 0, 4, 0))
		ui.Box().Style(s.Height(1), s.Margin(0, 4, 4, 4), s.Background(s.Palette.Border))
		for _, nav := range []struct {
			page        int
			icon, label string
		}{{pagePool, "server.rack", "代理池"}, {pageSettings, "gearshape", "设置"}} {
			label := tr(nav.label)
			item(label, func() bool { return m.page.Get() == nav.page }).OnClick(func() { m.page.Set(nav.page) }).Children(func() {
				ui.Row().Style(s.Width(18), s.Justify(s.Center)).Children(func() { tinted(nav.icon, 13, s.Palette.TextMuted) })
				ui.Text(label)
				if nav.page == pageSettings {
					ui.Show(func() bool { return m.updating.Get().Busy }, func() {
						ui.Spacer()
						ui.Text(func() string { return fmt.Sprintf("%s %d%%", tr("下载中"), m.updating.Get().Percent) }).
							Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					}, func() {
						ui.Show(func() bool { return m.newer.Get() != "" }, func() {
							ui.Spacer()
							ui.Box().Label(tr("新版本")).Style(s.Width(7), s.Height(7), s.Radius(4), s.NoShrink(true), s.Background(s.Palette.Accent))
						})
					})
				}
			})
		}
	})
}

// searchFrom is how many environments there are before a search field helps.
const searchFrom = 8

// shownEnvs are the environments the search field leaves in the list.
func (m *manager) shownEnvs() []row {
	rows := m.rows.Get()
	if len(rows) <= searchFrom || m.search.Get() == "" {
		return rows
	}
	var found []row
	for _, r := range rows {
		// Digits are in every address: it counts only for what looks like one.
		host := ""
		if p, err := proxy.Parse(r.Proxy, ""); err == nil && strings.ContainsAny(m.search.Get(), ".:") {
			host = p.Address()
		}
		if matches(m.search.Get(), r.Name, r.Country, host) {
			found = append(found, r)
		}
	}
	return found
}

// dot shows at a glance what an environment is doing.
func dot(r row) {
	mark := ui.Row().Style(s.Width(7), s.Height(7), s.Radius(4), s.NoShrink(true))
	switch {
	case r.running():
		mark.Style(s.Background(s.Palette.Success))
	case r.busy():
		mark.Style(s.Background(s.Palette.Accent))
	case r.Stage == engine.StageError, r.paused():
		mark.Style(s.Background(s.Palette.Danger))
	default:
		mark.Style(s.BorderWidth(1), s.BorderColor(s.Palette.TextMuted))
	}
	mark.Tooltip(r.state()).Label(r.state())
}

func (m *manager) envItem(r row) {
	current := func() bool { return m.page.Get() == pageEnv && m.selected.Get() == r.ID }
	line := item(r.Name, current)
	line.Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 5, 0, 9))
	line.OnClick(func() { m.open(r.Env) })
	// Twice opens its window, as opening a file does.
	line.OnPointer(func(e ui.PointerEvent) {
		if e.Kind == ui.PointerPress && e.Button == 0 && e.Clicks == 2 {
			m.open(r.Env)
			m.start()
		}
	})
	line.OnHover(func(in bool) {
		switch {
		case in:
			m.pointed.Set(r.ID)
		case m.pointed.Peek() == r.ID:
			m.pointed.Set("")
		}
	})
	line.ContextMenu(m.envMenu(r.ID))
	line.Children(func() {
		ui.Row().Style(s.Width(18), s.Justify(s.Center)).Children(func() { dot(r) })
		ui.Text(r.Name).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"))
		if r.busy() {
			ui.Text(fmt.Sprintf("%d%%", r.Percent)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		// Always there, seen on the line pointed at or on show.
		more := iconButton("ellipsis", tr("更多")+" "+r.Name, 12).Tooltip(tr("更多")).Menu(m.envMenu(r.ID))
		more.Style(s.Width(24), s.Height(24), s.NoShrink(true), s.Dynamic(func() s.Attr {
			if current() || m.pointed.Get() == r.ID {
				return s.Opacity(1)
			}
			return s.Opacity(0)
		}))
	})
}

// envMenu is what can be done with an environment besides starting it.
func (m *manager) envMenu(id string) func(*ui.Menu) {
	return func(menu *ui.Menu) {
		r := m.find(id)
		menu.Item(tr("打开共享文件夹")).OnClick(func() { openShare(r.Env) })
		menu.Item(tr("导出") + "…").Disabled(r.alive() || m.exporting.Peek() != "").OnClick(func() { m.export(id) })
		menu.Separator()
		menu.Item(tr("停止")).Disabled(!r.alive()).OnClick(func() { engine.Stop(id) })
		menu.Item(tr("删除")).Disabled(r.alive() || m.exporting.Peek() == id).OnClick(func() {
			m.doomed = id
			m.question.Set(tr("删除") + " “" + r.Name + "”?")
			m.deleting.Set(true)
		})
	}
}
