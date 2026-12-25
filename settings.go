package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/unix"

	"minicage/internal/engine"
	"minicage/internal/store"
)

// keep changes the saved settings.
func keep(change func(*store.Settings)) bool {
	settings := store.LoadSettings()
	change(&settings)
	return store.SaveSettings(settings) == nil
}

func (m *manager) setLanguage(chosen string) {
	if !keep(func(s *store.Settings) { s.Language = chosen }) {
		return
	}
	now := store.Language()
	english = now == "en"
	m.language.Set(now)
	m.relabel()
}

// core is what the settings page shows about mihomo.
type core struct {
	Version string
	Own     bool // the user's, not the app's
	Busy    bool
	Percent int // of a download
	Problem string
}

// releases is what GitHub was found to offer.
type releases struct {
	Loading bool
	List    []engine.Release
	Problem string
}

const releasesPage = "https://github.com/MetaCubeX/mihomo/releases"

func readCore() core {
	version, own := engine.Mihomo()
	return core{Version: version, Own: own}
}

// changeCore runs what replaces mihomo, and shows what came of it.
func (m *manager) changeCore(install func(report func(float64)) error) {
	was := m.core.Peek()
	was.Busy, was.Percent, was.Problem = true, 0, ""
	m.core.Set(was)
	go func() {
		last := 0
		err := install(func(at float64) {
			if percent := int(at * 100); percent != last {
				last = percent
				m.post(func() {
					now := m.core.Peek()
					now.Percent = percent
					m.core.Set(now)
				})
			}
		})
		now := readCore()
		if err != nil {
			now.Problem = trMessage(err.Error())
		}
		m.post(func() { m.core.Set(now) })
	}()
}

// replaceMihomo asks for the file to run instead.
func (m *manager) replaceMihomo() {
	m.choosePath(mygo.OpenDialogOptions{}, func(path string) {
		m.post(func() {
			m.changeCore(func(func(float64)) error { return engine.InstallMihomo(path) })
		})
	})
}

// freshFor is how long a fetched list of versions is good without asking again.
const freshFor = 24 * time.Hour

// showReleases shows the versions kept from last time, and asks GitHub only
// when there are none, or they have grown old.
func (m *manager) showReleases() {
	list, at := engine.SavedReleases()
	if len(list) == 0 {
		m.listReleases(false)
		return
	}
	m.releases.Set(releases{List: list})
	if time.Since(at) > freshFor {
		m.listReleases(true)
	}
}

// listReleases asks GitHub, leaving what is on show until it has answered. A
// quiet one that fails says nothing: what is on show still serves.
func (m *manager) listReleases(quiet bool) {
	was := m.releases.Peek().List
	m.releases.Set(releases{Loading: true, List: was})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		list, err := m.fetchReleases(ctx)
		found := releases{List: list}
		switch {
		case err != nil:
			found.List = was
			if errors.Is(err, engine.ErrUnreachable) {
				// What went wrong underneath is of no use here.
				found.Problem = tr(engine.ErrUnreachable.Error())
			} else {
				found.Problem = trMessage(err.Error())
			}
			if quiet {
				found.Problem = ""
			}
		case len(list) == 0:
			found.Problem = tr("没有可用的版本")
		default:
			engine.SaveReleases(list)
		}
		m.post(func() { m.releases.Set(found) })
	}()
}

// versions is the panel under "change": what GitHub offers, and the ways
// round when it cannot be reached.
func (m *manager) versions(anchor ui.Element) {
	ui.Popover(anchor, m.listing, func(panel ui.Element) {
		panel.Style(s.Width(300), s.Padding(6), s.Gap(4), s.Radius(12), s.Background(s.Palette.Surface))
		note := func(text func() string, color s.Color) {
			ui.Text(text).Style(s.Padding(8), s.FontSize(12), s.TextColor(color))
		}
		ui.Show(func() bool { r := m.releases.Get(); return r.Loading && len(r.List) == 0 }, func() {
			ui.Row().Style(s.Padding(8), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner().Label(tr("正在获取版本"))
				ui.Text(tr("正在获取版本")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
		ui.Show(func() bool { return m.releases.Get().Problem != "" }, func() {
			note(func() string { return m.releases.Get().Problem }, s.Palette.Danger)
			note(func() string { return tr("检查系统代理后重试，或手动下载后选择文件") }, s.Palette.TextMuted)
			ui.Row().Style(s.Padding(0, 8), s.Gap(8)).Children(func() {
				linkButton(tr("重试")).Style(s.Margin(0)).OnClick(func() { m.listReleases(false) })
				linkButton(tr("打开下载页")).Style(s.Margin(0)).OnClick(func() { mygo.Shell.OpenExternal(releasesPage) })
			})
		})
		ui.List(func() []engine.Release { return m.releases.Get().List }, func(r engine.Release) string { return r.Version },
			func(r engine.Release, _ ui.ListRow) {
				pickerLine(r.Version, func() bool { return m.core.Get().Version == r.Version }, func() {
					tinted("shippingbox", 12, s.Palette.TextMuted)
				}, r.Date.Format("2006-01-02")).OnClick(func() {
					m.listing.Set(false)
					m.changeCore(func(report func(float64)) error {
						return engine.DownloadMihomo(context.Background(), r, report)
					})
				})
			}).RowHeight(32).Label(tr("版本")).Style(s.MaxHeight(32 * 7))
		separator()
		ui.Row().Style(s.Padding(0, 8), s.Gap(8), s.Align(s.Center)).Children(func() {
			linkButton(tr("选择文件")).Style(s.Margin(0)).OnClick(func() { m.listing.Set(false); m.replaceMihomo() })
			ui.Spacer()
			// The list on show may be a day old: ask again.
			ui.Show(func() bool { return len(m.releases.Get().List) > 0 }, func() {
				ui.Show(func() bool { return m.releases.Get().Loading }, func() {
					ui.Spinner().Label(tr("正在获取版本"))
				}, func() {
					iconButton("arrow.clockwise", tr("刷新"), 11).OnClick(func() { m.listReleases(false) })
				})
			})
			ui.Show(func() bool { return m.core.Get().Own }, func() {
				linkButton(tr("恢复内置")).Style(s.Margin(0)).OnClick(func() {
					m.listing.Set(false)
					if engine.ResetMihomo() == nil {
						m.core.Set(readCore())
					}
				})
			})
		})
	})
}

// sourceName names an image source by its ID.
func sourceName(id string) string {
	if source, ok := engine.KnownSource(id); ok {
		return tr(source.Name)
	}
	return tr("自定义")
}

// address is a line for an address of the user's own, saved as it is typed.
func address(name, hint string, typed *ui.Signal[string], save func(string)) {
	settingLine(name, func() {
		input := field(typed, name, hint)
		input.Style(s.MinWidth(0), s.FontSize(13))
		input.OnChange(func() { save(strings.TrimSpace(typed.Peek())) })
		ui.Show(func() bool { return strings.TrimSpace(typed.Get()) != "" && !engine.ValidAddress(typed.Get()) }, func() {
			ui.Text(tr("地址无效")).Style(s.FontSize(12), s.NoShrink(true), s.TextColor(s.Palette.Danger))
		})
	})
}

// choices of the machine's size that this Mac can carry.
func upTo(most int, options ...int) []int {
	return slices.DeleteFunc(options, func(n int) bool { return n > most })
}

// hostMemoryGB is the Mac's memory, or a guess that offers every size.
func hostMemoryGB() int {
	size, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 64
	}
	return int(size >> 30)
}

// group is a titled card of settings.
func group(title string, lines func()) {
	ui.Column().Style(s.Gap(6), s.NoShrink(true)).Children(func() {
		ui.Text(title).Style(s.FontSize(12), s.Padding(0, 16), s.TextColor(s.Palette.TextMuted))
		card().Children(lines)
	})
}

// setting is a line of a group: its name, then what there is to it at the end.
func settingLine(name string, controls func()) {
	ui.Row().Style(s.Padding(6, 16), s.MinHeight(48), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(name).Style(s.NoShrink(true))
		ui.Spacer()
		controls()
	})
}

// value is what a setting stands at, when it is not chosen from a list.
func value(text func() string) {
	ui.Text(text).Style(s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"), s.FontSize(13), s.TextColor(s.Palette.TextMuted))
}

// choose is a popup at the end of a setting.
func choose[T comparable](name string, chosen *ui.Signal[T], options []T, label func(T) string, set func(T)) {
	popup(name, func() string { return label(chosen.Get()) }, func(menu *ui.Menu) {
		for _, o := range options {
			menu.Item(label(o)).Checked(chosen.Peek() == o).OnClick(func() {
				chosen.Set(o)
				set(o)
			})
		}
	}).Style(s.Padding(5, 8), s.Margin(0, -8, 0, 0))
}

func (m *manager) settingsPage() {
	saved := store.LoadSettings()
	filled := saved.Filled()

	language := ui.NewSignal(saved.Language)
	appearance := ui.NewSignal(map[string]int{"light": 1, "dark": 2}[saved.Appearance])
	cpus, memory, patience := ui.NewSignal(filled.CPUs), ui.NewSignal(filled.Memory), ui.NewSignal(filled.Patience)
	// Asking mihomo its version runs it: once is enough, what changes it here
	// says so.
	if m.core.Peek() == (core{}) {
		m.core.Set(readCore())
	}
	source := ui.NewSignal(saved.ImageSource)
	folder, apt := ui.NewSignal(saved.ImageURL), ui.NewSignal(saved.AptMirror)
	made, current := engine.Base()
	image := ui.NewSignal(made)

	header(func() string { return tr("设置") }, func() {})
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		pageColumn(func() {
			group(tr("通用"), func() {
				settingLine(tr("语言"), func() {
					names := map[string]string{"": tr("跟随系统"), "zh": "简体中文", "en": "English"}
					choose(tr("语言"), language, []string{"", "zh", "en"},
						func(code string) string { return names[code] }, m.setLanguage)
				})
				separator()
				settingLine(tr("外观"), func() {
					parts := pills(appearance, tr("外观"))
					parts.Group.OnChange(func() {
						chosen := []string{"", "light", "dark"}[appearance.Peek()]
						if keep(func(s *store.Settings) { s.Appearance = chosen }) {
							m.appear(chosen)
						}
					})
					parts.Group.Children(func() {
						for i, name := range []string{"跟随系统", "浅色", "深色"} {
							segment(parts, appearance, i, tr(name)).Style(s.Padding(4, 10)).Children(func() {
								ui.Text(tr(name)).Style(s.FontSize(12))
							})
						}
					})
				})
			})

			group(tr("虚拟机（下次启动生效）"), func() {
				settingLine(tr("处理器"), func() {
					choose(tr("处理器"), cpus, upTo(runtime.NumCPU(), 2, 4, 6, 8, 12),
						func(n int) string { return fmt.Sprintf("%d %s", n, tr("核")) },
						func(n int) { keep(func(s *store.Settings) { s.CPUs = n }) })
				})
				separator()
				settingLine(tr("内存"), func() {
					// The Mac keeps some for itself.
					choose(tr("内存"), memory, upTo(hostMemoryGB()-4, 2, 4, 6, 8, 12, 16, 24, 32),
						func(n int) string { return fmt.Sprintf("%d GB", n) },
						func(n int) { keep(func(s *store.Settings) { s.Memory = n }) })
				})
			})

			group(tr("网络"), func() {
				settingLine(tr("超时暂停"), func() {
					choose(tr("超时暂停"), patience, []int{4, 8, 15},
						func(n int) string { return fmt.Sprintf("%d %s", n, tr("秒")) },
						func(n int) { keep(func(s *store.Settings) { s.Patience = n }) })
				})
				separator()
				settingLine("mihomo", func() {
					value(func() string {
						c := m.core.Get()
						switch {
						case c.Busy && c.Percent > 0:
							return fmt.Sprintf("%s %d%%", tr("下载中"), c.Percent)
						case c.Busy:
							return tr("检查中")
						case c.Version == "":
							return tr("无法运行")
						}
						return c.Version
					})
					change := linkButton(tr("更换"))
					change.Disabled(func() bool { return m.core.Get().Busy }).OnClick(func() {
						m.listing.Set(!m.listing.Peek())
						if m.listing.Peek() {
							m.showReleases()
						}
					})
					m.versions(change)
				})
				ui.Show(func() bool { return m.core.Get().Problem != "" }, func() {
					ui.Text(func() string { return m.core.Get().Problem }).
						Style(s.Padding(0, 16, 10, 16), s.FontSize(12), s.TextColor(s.Palette.Danger))
				})
			})

			group(tr("系统镜像"), func() {
				settingLine(tr("下载源"), func() {
					var ids []string
					for _, known := range engine.ImageSources {
						ids = append(ids, known.ID)
					}
					choose(tr("下载源"), source, append(ids, engine.CustomSource), sourceName,
						func(id string) { keep(func(s *store.Settings) { s.ImageSource = id }) })
				})
				ui.Show(func() bool { return source.Get() == engine.CustomSource }, func() {
					separator()
					address(tr("镜像目录"), "https://…/trixie/latest/", folder,
						func(v string) { keep(func(s *store.Settings) { s.ImageURL = v }) })
					separator()
					address(tr("软件源"), tr("可选"), apt,
						func(v string) { keep(func(s *store.Settings) { s.AptMirror = v }) })
				})
				separator()
				settingLine(tr("状态"), func() {
					value(func() string {
						switch at := image.Get(); {
						case at.IsZero():
							return tr("未安装")
						case !current:
							return tr("需要更新")
						default:
							return tr("安装于") + " " + at.Format("2006-01-02")
						}
					})
					ui.Show(func() bool { return !image.Get().IsZero() }, func() {
						linkButton(tr("重新安装")).Tooltip(tr("下次新建环境时用最新软件重装；现有环境不受影响")).OnClick(func() {
							if engine.DiscardBase() == nil {
								made, _ := engine.Base()
								image.Set(made)
							}
						})
					})
				})
			})

			group(tr("数据"), func() {
				settingLine(tr("数据目录"), func() {
					value(func() string { return shortPath(store.Root()) })
					linkButton(tr("打开")).OnClick(func() {
						if os.MkdirAll(store.Root(), 0o700) == nil {
							mygo.Shell.OpenPath(store.Root())
						}
					})
				})
			})

			ui.Row().Style(s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Text("Cage "+mygo.App.Version()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				ui.Show(func() bool { return m.newer.Get() != "" }, m.newerCage)
			})
		})
	})
}

// newerCage is beside the version when there is a newer one: the way to it,
// and how that is going.
func (m *manager) newerCage() {
	note := func(text func() string, color s.Color) {
		ui.Text(text).Style(s.FontSize(11), s.Margin(0, 0, 0, 8), s.TextColor(color))
	}
	link := func(label func() string, click func()) {
		ui.ButtonBase().Label(label).Style(s.Padding(2, 8), s.Radius(8), s.Hover(s.Background(s.Palette.SurfaceHover))).
			OnClick(click).Children(func() {
			ui.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.Accent))
		})
	}
	download := func() { mygo.Shell.OpenExternal(engine.DownloadPage) }
	ui.Show(func() bool { return m.updating.Get().Busy }, func() {
		note(func() string { return fmt.Sprintf("%s %d%%", tr("下载中"), m.updating.Get().Percent) }, s.Palette.TextMuted)
	}, func() {
		ui.Show(func() bool { return m.replaces.Get() }, func() {
			link(func() string { return tr("新版本") + " " + m.newer.Get() + " · " + tr("更新") }, func() { m.selfUpdate(nil) })
		}, func() {
			link(func() string { return tr("新版本") + " " + m.newer.Get() + " · " + tr("下载") }, download)
		})
	})
	ui.Show(func() bool { return m.updating.Get().Problem != "" }, func() {
		note(func() string { return m.updating.Get().Problem }, s.Palette.Danger)
		// By hand, when it could not be done here.
		link(func() string { return tr("下载") }, download)
	})
}
