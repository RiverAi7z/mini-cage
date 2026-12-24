package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"minicage/internal/engine"
	"minicage/internal/proxy"
	"minicage/internal/store"
)

var schemes = []string{"socks5", "http"}

// locales are the languages an environment can be given, each in its own words.
var locales = []struct{ code, name string }{
	{"en-US", "English (US)"}, {"en-GB", "English (UK)"}, {"en-SG", "English (Singapore)"},
	{"ja-JP", "日本語"}, {"ko-KR", "한국어"}, {"zh-CN", "简体中文"}, {"zh-TW", "繁體中文（台灣）"}, {"zh-HK", "繁體中文（香港）"},
	{"de-DE", "Deutsch"}, {"fr-FR", "Français"}, {"es-ES", "Español"}, {"pt-BR", "Português (Brasil)"},
	{"it-IT", "Italiano"}, {"nl-NL", "Nederlands"}, {"ru-RU", "Русский"},
}

func localeName(code string) string {
	if i := slices.IndexFunc(locales, func(l struct{ code, name string }) bool { return l.code == code }); i >= 0 {
		return locales[i].name
	}
	return tr("跟随代理")
}

type test struct {
	Busy    bool
	Country string
	Ms      int64
	Error   string
}

// form is the environment being looked at or made.
type form struct {
	selected      *ui.Signal[string] // its ID; "" for a new one
	saved         *ui.Signal[store.Env]
	name, address *ui.Signal[string]
	locale        *ui.Signal[string]
	workdir       *ui.Signal[string]
	kind, scheme  *ui.Signal[int]
	tested        *ui.Signal[test]
	problem       *ui.Signal[string]
	// entered: the proxy is done with, and shows as its host and port alone.
	entered *ui.Signal[bool]
	refocus bool // back into the proxy field
}

func newForm() form {
	return form{
		selected: ui.NewSignal(""),
		saved:    ui.NewSignal(store.Env{}),
		name:     ui.NewSignal(""),
		address:  ui.NewSignal(""),
		locale:   ui.NewSignal(""),
		workdir:  ui.NewSignal(""),
		kind:     ui.NewSignal(0),
		scheme:   ui.NewSignal(0),
		tested:   ui.NewSignal(test{}),
		problem:  ui.NewSignal(""),
		entered:  ui.NewSignal(false),
	}
}

// open shows e, or an empty form for a new environment.
func (m *manager) open(e store.Env) {
	m.selected.Set(e.ID)
	m.saved.Set(e)
	m.name.Set(e.Name)
	m.kind.Set(0)
	if e.Type == store.Desktop {
		m.kind.Set(1)
	}
	m.address.Set(e.Proxy)
	m.entered.Set(e.Proxy != "")
	m.scheme.Set(0)
	if strings.HasPrefix(e.Proxy, "http://") {
		m.scheme.Set(1)
	}
	m.locale.Set(e.Locale)
	m.workdir.Set(e.Workdir)
	m.tested.Set(test{})
	m.problem.Set("")
	m.page.Set(pageEnv)
}

func (m *manager) create() { m.open(store.Env{}) }

// setting is the proxy as it will be saved: "" follows the system's.
func setting(address string, scheme int) (string, error) {
	if strings.TrimSpace(address) == "" {
		return "", nil
	}
	p, err := proxy.Parse(address, schemes[scheme])
	if err != nil {
		return "", err
	}
	return p.String(), nil
}

// proxySetting is the form's proxy as it will be saved.
func (m *manager) proxySetting() (string, error) {
	address, scheme := m.address.Get(), m.scheme.Get()
	out, err := setting(address, scheme)
	if err != nil || out == "" || !m.entered.Get() {
		return out, err
	}
	// The address is out of sight: the switch decides what it speaks.
	p, err := proxy.Parse(out, "")
	p.Scheme = schemes[scheme]
	return p.String(), err
}

// enterProxy puts away a proxy that has been typed in full.
func (m *manager) enterProxy() {
	p, err := proxy.Parse(m.address.Peek(), schemes[m.scheme.Peek()])
	if err != nil {
		return
	}
	m.scheme.Set(max(0, slices.Index(schemes, p.Scheme)))
	m.address.Set(p.String())
	m.entered.Set(true)
}

// draft is the form as an environment, if it can be saved.
func (m *manager) draft() (store.Env, bool) {
	out, err := m.proxySetting()
	e := store.Env{ID: m.selected.Get(), Name: strings.TrimSpace(m.name.Get()), Type: store.Browser, Proxy: out, Locale: m.locale.Get(), Workdir: m.workdir.Get()}
	if m.kind.Get() == 1 {
		e.Type = store.Desktop
	}
	// Claude Code needs a folder to work in.
	return e, err == nil && e.Name != "" && (e.Type != store.Desktop || e.Workdir != "")
}

func (m *manager) changed() bool {
	e, ok := m.draft()
	return ok && e != m.saved.Get()
}

func (m *manager) save() {
	e, ok := m.draft()
	if !ok {
		return
	}
	e, err := store.Save(e)
	if err != nil {
		m.problem.Set(trMessage(err.Error()))
		return
	}
	tested, made := m.tested.Peek(), m.selected.Peek() == ""
	m.refresh()
	m.open(e)
	m.tested.Set(tested)
	if made && m.envList != nil {
		// A new one is last: bring it into sight.
		m.search.Set("")
		m.envList.ScrollTo(len(m.rows.Peek())-1, s.End)
	}
}

// current is the saved environment on show, as it is now.
func (m *manager) current() row {
	id := m.selected.Get()
	rows := m.rows.Get()
	if i := slices.IndexFunc(rows, func(r row) bool { return r.ID == id }); i >= 0 {
		return rows[i]
	}
	return row{}
}

func (m *manager) start() {
	if m.changed() {
		m.save()
	}
	if err := m.launch(m.selected.Peek()); err != nil {
		m.problem.Set(trMessage(err.Error()))
	}
	// The engine takes its lock a moment after it starts.
	ui.Current().After(300*time.Millisecond, m.refresh)
}

func (m *manager) delete() {
	if err := store.Delete(m.selected.Peek()); err != nil {
		m.problem.Set(trMessage(err.Error()))
		return
	}
	m.refresh()
	if rows := m.rows.Peek(); len(rows) > 0 {
		m.open(rows[0].Env)
	} else {
		m.create()
	}
}

// openShare shows the folder the environment shares with the Mac.
func openShare(e store.Env) {
	dir := e.SharedDir()
	if e.Workdir != "" || os.MkdirAll(dir, 0o700) == nil {
		exec.Command("/usr/bin/open", dir).Start()
	}
}

// chooseWorkdir asks for the folder to share.
func (m *manager) chooseWorkdir() {
	c := ui.Current()
	selected := m.selected.Peek()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: m.window, Directory: true, CreateDirectories: true, DefaultPath: m.workdir.Peek(),
		})
		if err != nil || len(paths) == 0 {
			return
		}
		c.Post(func() {
			// Another environment may be on show by now.
			if m.selected.Peek() == selected {
				m.pickWorkdir(paths[0])
			}
		})
	}()
}

func (m *manager) pickWorkdir(path string) {
	if err := store.CheckWorkdir(path); err != nil {
		m.problem.Set(trMessage(err.Error()))
		return
	}
	m.problem.Set("")
	m.workdir.Set(path)
}

// shortPath is path with the home folder written as ~.
func shortPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, home+"/") {
		return "~" + path[len(home):]
	}
	return path
}

func (m *manager) envPage() {
	exists := func() bool { return m.selected.Get() != "" }
	header(func() string {
		if exists() {
			return m.current().Name
		}
		return tr("新建环境")
	}, func() {
		ui.Show(exists, func() {
			m.status()
			m.stateButton()
			iconButton("ellipsis", tr("更多"), 13).Menu(func(menu *ui.Menu) {
				menu.Item(tr("打开共享文件夹")).OnClick(func() { openShare(m.current().Env) })
				menu.Separator()
				r := m.current()
				menu.Item(tr("停止")).Disabled(!r.alive()).OnClick(func() { engine.Stop(m.selected.Peek()) })
				menu.Item(tr("删除")).Disabled(r.alive()).OnClick(func() {
					m.question.Set(tr("删除") + " “" + r.Name + "”?")
					m.deleting.Set(true)
				})
			})
		})
	})

	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		pageColumn(m.fields)
	})
}

// status says, beside the button, why an environment failed or is paused.
func (m *manager) status() {
	wrong := func() bool { r := m.current(); return r.Stage == engine.StageError || r.paused() }
	ui.Show(wrong, func() {
		text := func() string { return m.current().state() }
		line := ui.Text(text).Style(s.FontSize(12), s.MaxWidth(260), s.MaxLines(1), s.Ellipsis("…"), s.TextColor(s.Palette.Danger))
		line.Tooltip(text())
	})
}

// The faces of the state button.
const (
	faceStart = iota
	faceStarting
	faceInstalling
	faceRunning
	facePaused
	faceStop
	faceResume
	faceChecking
)

var (
	coral = s.Hex("#c6613f")
	green = s.Hex("#3f9668")
	red   = s.Hex("#d0544c")
)

var faces = [...]struct {
	icon, word string
	color      s.Color
}{
	faceStart:      {"play.fill", "启动", coral},
	faceStarting:   {"circle.fill", "启动中", coral},
	faceInstalling: {"circle.fill", "安装中", coral},
	faceRunning:    {"circle.fill", "运行中", green},
	facePaused:     {"pause.fill", "已暂停", red},
	faceStop:       {"stop.fill", "停止", red},
	faceResume:     {"play.fill", "恢复", coral},
	faceChecking:   {"circle.fill", "检查中", coral},
}

// face is what the button shows: the state, or under the pointer what a click
// would do about it.
func face(r row, pointed bool) int {
	switch {
	case r.paused() && r.Message == engine.HoldChecking:
		return faceChecking
	case r.paused() && pointed:
		return faceResume
	case r.paused():
		return facePaused
	case r.alive() && pointed:
		return faceStop
	case r.running():
		return faceRunning
	case r.Stage == engine.StageBase, r.Stage == engine.StageDesktop && r.Message == "install":
		return faceInstalling
	case r.busy():
		return faceStarting
	}
	return faceStart
}

// stateButton is the one place that says what the environment is doing, and
// the one button that changes it.
func (m *manager) stateButton() {
	pointed := ui.NewSignal(false)
	now := func() int { return face(m.current(), pointed.Get()) }
	button := ui.ButtonBase().Label(func() string { return tr(faces[now()].word) })
	button.Style(s.MinWidth(92), s.Radius(8), s.Gap(7), s.Padding(7, 14), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			// Starting is the page's main action; the rest are tinted states.
			switch i := now(); i {
			case faceStart, faceResume:
				return s.Of(s.Background(faces[i].color), s.TextColor(s.Palette.AccentText))
			default:
				return s.Of(s.Background(faces[i].color.Alpha(0.18)), s.TextColor(faces[i].color))
			}
		}))
	button.OnHover(pointed.Set)
	button.OnClick(func() {
		r := m.current()
		switch {
		case !r.alive():
			m.start()
		case !pointed.Peek():
			// Never act on a face that was not seen.
			pointed.Set(true)
			return
		case r.paused():
			engine.Resume(r.ID)
		default:
			engine.Stop(r.ID)
		}
		// Show the new state, though the pointer has not moved.
		pointed.Set(false)
	})
	button.Children(func() {
		for i, f := range faces {
			ui.Show(func() bool { return now() == i }, func() {
				color := f.color
				if i == faceStart || i == faceResume {
					color = s.Palette.AccentText
				}
				size := float32(11)
				if f.icon == "circle.fill" {
					size = 7
				}
				tinted(f.icon, size, color)
				ui.Text(tr(f.word)).Style(s.FontSize(13), s.FontWeight(s.Medium))
			})
		}
	})
}

// labelled is a line of the form: what it is, then its controls.
func labelled(label string, controls func()) {
	ui.Row().Style(s.Padding(6, 16), s.MinHeight(50), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.Width(72), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
		controls()
	})
}

func separator() {
	ui.Box().Style(s.Height(1), s.Margin(0, 16), s.Background(s.Palette.Border))
}

func card() ui.Element {
	return ui.Column().Style(s.Radius(14), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface))
}

// field is a text field that is only its text, for use inside a card.
func field(value *ui.Signal[string], label, placeholder string) *ui.TextInputElement {
	input := ui.TextInputBase(value).Placeholder(placeholder)
	input.Label(label).Style(s.Grow(1), s.Padding(8, 0))
	return input
}

// popup is a button that shows the chosen value and opens the choices.
func popup(label string, value func() string, choices func(*ui.Menu)) {
	ghost(label).Style(s.Padding(6, 8), s.Margin(0, 0, 0, -8)).Menu(choices).Children(func() {
		ui.Text(value)
		tinted("chevron.up.chevron.down", 10, s.Palette.TextMuted)
	})
}

func (m *manager) fields() {
	exists := func() bool { return m.selected.Get() != "" }
	card().Children(func() {
		labelled(tr("名称"), func() {
			name := field(m.name, tr("名称"), tr("输入名称"))
			name.OnSubmit(m.save)
			if m.selected.Peek() == "" {
				name.Focus()
			}
		})
		separator()
		labelled(tr("类型"), func() {
			kinds := ui.SegmentedBase(m.kind)
			kinds.Group.Label(tr("类型")).Style(s.Padding(2), s.Gap(2), s.Radius(9), s.Background(s.Palette.Background))
			kinds.Group.Children(func() {
				for i, kind := range []struct{ icon, label string }{{"globe", "浏览器"}, {"sparkles", "Claude 桌面版"}} {
					segment(kinds, m.kind, i, tr(kind.label)).Style(s.Padding(5, 12)).Children(func() {
						symbol(kind.icon, 11)
						ui.Text(tr(kind.label)).Style(s.FontSize(12))
					})
				}
			})
		})
		separator()
		labelled(tr("工作目录"), func() {
			ui.Text(func() string {
				switch {
				case m.workdir.Get() != "":
					return shortPath(m.workdir.Get())
				case m.kind.Get() == 1:
					return tr("必选")
				}
				return tr("私有共享文件夹")
			}).Tooltip(func() string { return m.workdir.Get() }).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"), s.Dynamic(func() s.Attr {
				if m.workdir.Get() == "" {
					return s.TextColor(s.Palette.TextMuted)
				}
				return s.TextColor(s.Palette.Text)
			}))
			ui.Show(func() bool { return m.workdir.Get() != "" && m.kind.Get() == 0 }, func() {
				iconButton("xmark", tr("清除"), 11).OnClick(func() { m.workdir.Set("") })
			})
			linkButton(tr("选择文件夹")).OnClick(m.chooseWorkdir)
		})
		separator()
		labelled(tr("语言"), func() {
			popup(tr("语言"), func() string { return localeName(m.locale.Get()) }, func(menu *ui.Menu) {
				menu.Item(tr("跟随代理")).Checked(m.locale.Peek() == "").OnClick(func() { m.locale.Set("") })
				menu.Separator()
				for _, l := range locales {
					menu.Item(l.name).Checked(m.locale.Peek() == l.code).OnClick(func() { m.locale.Set(l.code) })
				}
			})
		})
		ui.Show(func() bool { return exists() && m.current().Type == store.Desktop }, func() {
			separator()
			labelled(tr("版本"), func() {
				ui.Text(func() string {
					if v := m.current().Version; v != "" {
						return v
					}
					return tr("首次启动时安装")
				}).Style(s.TextColor(s.Palette.TextMuted))
			})
		})
	})

	card().Children(func() {
		labelled(tr("代理"), func() {
			ui.Show(func() bool { return m.entered.Get() && m.address.Get() != "" }, func() {
				ghost(tr("修改代理")).Style(s.Grow(1), s.Padding(8, 0), s.Justify(s.Start), s.Hover(s.Background(s.Transparent))).
					OnClick(func() { m.refocus = true; m.entered.Set(false) }).Children(func() {
					ui.Text(func() string {
						p, _ := proxy.Parse(m.address.Get(), schemes[m.scheme.Get()])
						return p.Address()
					})
				})
				iconButton("xmark", tr("清除代理"), 11).OnClick(func() { m.address.Set(""); m.tested.Set(test{}) })
			}, func() {
				input := field(m.address, tr("代理"), tr("留空用系统代理"))
				input.OnSubmit(func() { m.enterProxy(); m.save() })
				input.OnFocus(func(focused bool) {
					if !focused {
						m.enterProxy()
					}
				})
				if m.refocus {
					m.refocus = false
					input.Focus()
				}
			})
			from := linkButton(tr("从代理池选择"))
			from.OnClick(func() {
				if m.picking.Peek() {
					m.picking.Set(false)
				} else {
					m.openPicker()
				}
			})
			m.poolPicker(from)
		})
		separator()
		labelled(tr("协议"), func() {
			schemeSwitch(m.scheme, func() bool { return !m.entered.Get() && strings.Contains(m.address.Get(), "://") })
			ui.Spacer()
			m.outcome()
			linkButton(tr("测试连接")).OnClick(m.test)
		})
	})

	ui.Show(func() bool { _, err := m.proxySetting(); return err != nil }, func() {
		ui.Row().Style(s.Gap(5), s.Padding(0, 16), s.Align(s.Center), s.FontSize(12), s.TextColor(s.Palette.Danger)).Children(func() {
			tinted("exclamationmark.circle.fill", 12, s.Palette.Danger)
			ui.Text(tr("格式不对"))
		})
	})
	ui.Show(func() bool { return m.problem.Get() != "" }, func() {
		ui.Text(m.problem).Style(s.FontSize(12), s.Padding(0, 16), s.TextColor(s.Palette.Danger))
	})

	ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Justify(s.End)).Children(func() {
		ui.Show(func() bool { r := m.current(); return r.alive() && m.changed() }, func() {
			ui.Text(tr("下次启动生效")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		ui.Show(exists, func() {
			// There is something to save only once something changed.
			ui.Show(m.changed, func() { primary("", tr("保存")).OnClick(m.save) })
		}, func() {
			primary("", tr("创建")).OnClick(m.save).Disabled(func() bool { _, ok := m.draft(); return !ok })
		})
	})
}

// usedBy names the environments set to a proxy.
func (m *manager) usedBy(setting string) string {
	var names []string
	for _, r := range m.rows.Get() {
		if r.Proxy == setting {
			names = append(names, r.Name)
		}
	}
	return strings.Join(names, ", ")
}

func (m *manager) outcome() {
	ui.Show(func() bool { return m.tested.Get().Busy }, func() { ui.Spinner().Label(tr("测试中")) })
	ui.Show(func() bool { return m.tested.Get().Country != "" }, func() {
		ui.Text(func() string {
			t := m.tested.Get()
			return fmt.Sprintf("%s %d ms", flag(t.Country), t.Ms)
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	})
	ui.Show(func() bool { return m.tested.Get().Error != "" }, func() {
		ui.Row().Tooltip(func() string { return m.tested.Get().Error }).Children(func() {
			tinted("xmark.octagon.fill", 14, s.Palette.Danger)
		})
	})
}

func (m *manager) test() {
	out, err := m.proxySetting()
	if err != nil {
		m.tested.Set(test{Error: trMessage(err.Error())})
		return
	}
	m.tested.Set(test{Busy: true})
	c := ui.Current()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		result, err := engine.Test(ctx, out)
		c.Post(func() {
			// The field may have changed while the test ran.
			if now, _ := m.proxySetting(); now != out {
				m.tested.Set(test{})
			} else if err != nil {
				m.tested.Set(test{Error: trMessage(err.Error())})
			} else {
				m.tested.Set(test{Country: result.Country, Ms: result.Latency.Milliseconds()})
			}
		})
	}()
}
