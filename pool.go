package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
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

// poolRow is a proxy of the pool as listed.
type poolRow struct {
	store.Node
	Busy bool // being tested
}

type imported struct {
	Done         bool
	Added, Known int
	Bad          string // the lines not understood
	BadCount     int
}

type poolPage struct {
	nodes     *ui.Signal[[]poolRow]
	importing *ui.Signal[bool]
	text      *ui.Signal[string]
	scheme    *ui.Signal[int]
	result    *ui.Signal[imported]
	query     *ui.Signal[string]
	filter    *ui.Signal[int] // which of them show: all, working, failed
	purging   *ui.Signal[bool]
	progress  *ui.Signal[progress]
	cancel    context.CancelFunc // of the test of all, while it runs
	saved     time.Time          // when the list was last written
}

// progress is how far a test of all has got; no total when none runs.
type progress struct{ Done, Total int }

const (
	all = iota
	working
	failed
)

func (r poolRow) in(filter int) bool {
	switch filter {
	case working:
		return r.Failed == "" && r.Country != ""
	case failed:
		return r.Failed != ""
	}
	return true
}

func (p *poolPage) count(filter int) int {
	n := 0
	for _, r := range p.nodes.Get() {
		if r.in(filter) {
			n++
		}
	}
	return n
}

func loadPool() []poolRow {
	nodes, _ := store.Pool()
	rows := make([]poolRow, len(nodes))
	for i, n := range nodes {
		rows[i] = poolRow{Node: n}
	}
	return rows
}

func newPoolPage() poolPage {
	return poolPage{
		nodes:     ui.NewSignalFunc(loadPool(), slices.Equal[[]poolRow]),
		importing: ui.NewSignal(false),
		text:      ui.NewSignal(""),
		scheme:    ui.NewSignal(0),
		result:    ui.NewSignal(imported{}),
		query:     ui.NewSignal(""),
		filter:    ui.NewSignal(all),
		purging:   ui.NewSignal(false),
		progress:  ui.NewSignal(progress{}),
	}
}

// show edits the listed pool; save keeps what is to be kept of it.
func (p *poolPage) show(edit func([]poolRow) []poolRow) {
	p.nodes.Set(edit(slices.Clone(p.nodes.Peek())))
}

func (p *poolPage) save() {
	rows := p.nodes.Peek()
	nodes := make([]store.Node, len(rows))
	for i, r := range rows {
		nodes[i] = r.Node
	}
	store.SavePool(nodes)
	p.saved = time.Now()
}

func (p *poolPage) change(edit func([]poolRow) []poolRow) {
	p.show(edit)
	p.save()
}

// add imports the proxies of text, one a line.
func (p *poolPage) add(text string) {
	list, bad := proxy.ParseList(text, schemes[p.scheme.Peek()])
	urls := make([]string, len(list))
	for i, one := range list {
		urls[i] = one.String()
	}
	// Import reads the file: what a test has just found goes in first.
	p.save()
	added, known, err := store.Import(urls)
	if err != nil {
		return
	}
	// Those still being tested go on showing it.
	busy := map[string]bool{}
	for _, r := range p.nodes.Peek() {
		busy[r.Proxy] = r.Busy
	}
	rows := loadPool()
	for i := range rows {
		rows[i].Busy = busy[rows[i].Proxy]
	}
	p.nodes.Set(rows)
	p.result.Set(imported{true, added, known, strings.Join(bad, "\n"), len(bad)})
	// What was not understood stays, to be mended.
	p.text.Set(strings.Join(bad, "\n"))
	p.importing.Set(len(bad) > 0)
}

func (m *manager) importFile() {
	m.choosePath(mygo.OpenDialogOptions{}, func(c *ui.Context, path string) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil {
			return
		}
		c.Post(func() { m.pool.add(string(raw)) })
	})
}

// testAll tries every proxy of the pool, a few at a time.
func (m *manager) testAll() {
	c := ui.Current()
	var queue []string
	m.pool.show(func(rows []poolRow) []poolRow {
		for i := range rows {
			if !rows[i].Busy {
				rows[i].Busy = true
				queue = append(queue, rows[i].Proxy)
			}
		}
		return rows
	})
	if len(queue) == 0 {
		return
	}
	run, cancel := context.WithCancel(context.Background())
	m.pool.cancel = cancel
	m.pool.progress.Set(progress{0, len(queue)})
	next := make(chan string, len(queue))
	for _, setting := range queue {
		next <- setting
	}
	close(next)
	for range 6 {
		go func() {
			for setting := range next {
				if run.Err() != nil {
					return
				}
				ctx, done := context.WithTimeout(run, 25*time.Second)
				result, err := engine.Test(ctx, setting)
				done()
				c.Post(func() {
					if run.Err() == nil {
						m.tried(setting, result, err)
					}
				})
			}
		}()
	}
}

// tried records what a test of all found of one proxy.
func (m *manager) tried(setting string, result engine.Result, err error) {
	m.pool.show(func(rows []poolRow) []poolRow {
		i := slices.IndexFunc(rows, func(r poolRow) bool { return r.Proxy == setting })
		if i < 0 {
			return rows // removed meanwhile
		}
		rows[i] = poolRow{Node: store.Node{Proxy: setting}}
		if err != nil {
			rows[i].Failed = err.Error()
		} else {
			rows[i].Country, rows[i].Latency = result.Country, result.Latency.Milliseconds()
		}
		return rows
	})
	p := m.pool.progress.Peek()
	p.Done++
	if p.Done >= p.Total {
		p = progress{}
	}
	m.pool.progress.Set(p)
	// The whole pool is written each time: not after every one of hundreds.
	if p.Total == 0 || time.Since(m.pool.saved) > time.Second {
		m.pool.save()
	}
}

func (m *manager) stopTests() {
	if m.pool.cancel != nil {
		m.pool.cancel()
	}
	m.pool.progress.Set(progress{})
	m.pool.change(func(rows []poolRow) []poolRow {
		for i := range rows {
			rows[i].Busy = false
		}
		return rows
	})
}

// purge removes the proxies that failed their test.
func (m *manager) purge() {
	m.pool.change(func(rows []poolRow) []poolRow {
		return slices.DeleteFunc(rows, func(r poolRow) bool { return r.Failed != "" })
	})
	m.pool.filter.Set(all)
}

// shownPool is what the search field and the filter leave; the working ones
// quickest first.
func (m *manager) shownPool() []poolRow {
	query, filter := m.pool.query.Get(), m.pool.filter.Get()
	var found []poolRow
	for _, r := range m.pool.nodes.Get() {
		if !r.in(filter) {
			continue
		}
		if query != "" {
			address, scheme := "", ""
			if p, err := proxy.Parse(r.Proxy, ""); err == nil {
				address, scheme = p.Address(), p.Scheme
			}
			if !matches(query, address, scheme, r.Country, m.usedBy(r.Proxy)) {
				continue
			}
		}
		found = append(found, r)
	}
	if filter == working {
		slices.SortStableFunc(found, func(a, b poolRow) int { return cmp.Compare(a.Latency, b.Latency) })
	}
	return found
}

// poolTools narrow the list down, however long it is.
func (m *manager) poolTools() {
	p := &m.pool
	ui.Row().Style(s.Gap(10), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.SearchField(p.query).Placeholder(tr("搜索地址、国家或环境")).Label(tr("搜索代理")).Style(s.Grow(1), s.MinWidth(0))
		parts := pills(p.filter, tr("筛选"))
		parts.Group.Style(s.Background(s.Palette.Surface), s.NoShrink(true))
		parts.Group.Children(func() {
			for i, label := range []string{"全部", "可用", "失败"} {
				segment(parts, p.filter, i, tr(label)).Style(s.Padding(4, 10)).Children(func() {
					ui.Text(func() string { return fmt.Sprintf("%s %d", tr(label), p.count(i)) }).Style(s.FontSize(12))
				})
			}
		})
	})
}

func (m *manager) poolView() {
	p := &m.pool
	empty := func() bool { return len(p.nodes.Get()) == 0 }
	header(func() string { return tr("代理池") }, func() {
		ui.Show(func() bool { return !empty() }, func() {
			ui.Show(func() bool { return p.progress.Get().Total > 0 }, func() {
				ghost(tr("停止测试")).Style(s.Padding(6, 10), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
					OnClick(m.stopTests).Children(func() {
					tinted("stop.fill", 10, s.Palette.TextMuted)
					ui.Text(func() string {
						at := p.progress.Get()
						return fmt.Sprintf("%s %d/%d", tr("停止测试"), at.Done, at.Total)
					}).Style(s.FontSize(12))
				})
			}, func() {
				textButton("bolt", tr("全部测试")).OnClick(m.testAll)
			})
			// While the import card is open, its button is the one.
			ui.Show(func() bool { return !p.importing.Get() }, func() {
				primary("plus", tr("导入")).OnClick(func() { p.importing.Set(true) })
			})
		})
	})
	pageColumn(func() {
		ui.Show(func() bool { return empty() || p.importing.Get() }, m.importCard)
		ui.Show(func() bool { return p.result.Get().Done }, func() {
			ui.Row().Style(s.Gap(10), s.FontSize(12), s.NoShrink(true), s.TextColor(s.Palette.TextMuted)).Children(func() {
				ui.Text(func() string {
					r := p.result.Get()
					return fmt.Sprintf("%s %d · %s %d", tr("已导入"), r.Added, tr("重复"), r.Known)
				})
				ui.Show(func() bool { return p.result.Get().BadCount > 0 }, func() {
					ui.Text(func() string { return fmt.Sprintf("%s %d", tr("无法识别"), p.result.Get().BadCount) }).
						Tooltip(func() string { return p.result.Get().Bad }).Style(s.TextColor(s.Palette.Danger))
				})
			})
		})
		ui.Show(func() bool { return !empty() }, func() {
			m.poolTools()
			ui.Show(func() bool { return len(m.shownPool()) == 0 }, func() {
				ui.Text(tr("没有匹配的代理")).Style(s.Padding(24, 0), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}, func() {
				// As high as its lines, and scrolling once those outgrow the page.
				card().Style(s.MinHeight(0), s.Shrink(1), s.Overflow(s.Clip)).Children(func() {
					ui.List(m.shownPool, func(r poolRow) string { return r.Proxy }, m.poolLine).
						RowHeight(53).Label(tr("代理池")).Style(s.MinHeight(0))
				})
			})
			ui.Show(func() bool { return p.filter.Get() == failed && p.count(failed) > 0 }, func() {
				ui.Row().Style(s.Justify(s.End), s.NoShrink(true)).Children(func() {
					ghost(tr("删除失败的代理")).Style(s.Padding(6, 10)).OnClick(func() { p.purging.Set(true) }).Children(func() {
						ui.Text(tr("删除失败的代理")).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
					})
				})
			})
		})
	}, s.Grow(1), s.MinHeight(0))
}

func (m *manager) importCard() {
	p := &m.pool
	card().Children(func() {
		text := ui.TextArea(p.text).Placeholder(tr("每行一个代理") + "  host:port:user:pass")
		text.Label(tr("每行一个代理")).Style(s.Height(110), s.Margin(6, 6, 0, 6), s.BorderWidth(0), s.Background(s.Transparent))
		ui.Row().Style(s.Padding(8, 10, 10, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
			schemeSwitch(p.scheme, func() bool { return false })
			ui.Spacer()
			ui.Show(func() bool { return len(p.nodes.Get()) > 0 }, func() {
				ghost(tr("取消")).Style(s.Padding(6, 10), s.FontSize(12), s.TextColor(s.Palette.TextMuted)).
					OnClick(func() { p.importing.Set(false) }).Children(func() { ui.Text(tr("取消")) })
			})
			linkButton(tr("从文件导入")).Style(s.Margin(0)).OnClick(m.importFile)
			primary("", tr("导入")).OnClick(func() { p.add(p.text.Peek()) }).
				Disabled(func() bool { return strings.TrimSpace(p.text.Get()) == "" })
		})
	})
}

func (m *manager) poolLine(r poolRow, line ui.ListRow) {
	one, err := proxy.Parse(r.Proxy, "")
	if err != nil {
		return
	}
	ui.Column().Children(func() {
		// A line between one proxy and the next.
		ui.Show(func() bool { return line.Index() > 0 }, separator)
		ui.Row().Style(s.Padding(8, 12, 8, 14), s.MinHeight(52), s.Gap(10), s.Align(s.Center)).Children(func() {
			mark := ui.Row().Style(s.Width(22), s.Justify(s.Center))
			if r.Failed != "" && !r.Busy {
				mark.Tooltip(trMessage(r.Failed))
			}
			mark.Children(func() {
				if r.Busy {
					ui.Spinner().Label(tr("测试中"))
				} else {
					nodeMark(r.Node, 13)
				}
			})
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(one.Address()).Style(s.NoWrap(true))
				ui.Text(one.Scheme).Style(s.FontSize(11), s.NoWrap(true), s.TextColor(s.Palette.TextMuted))
			})
			ui.Text(func() string { return m.usedBy(r.Proxy) }).
				Tooltip(func() string { return m.usedBy(r.Proxy) }).
				Style(s.FontSize(12), s.MaxLines(1), s.Ellipsis("…"), s.MaxWidth(130), s.TextColor(s.Palette.Accent))
			if r.Latency > 0 {
				ui.Text(fmt.Sprintf("%d ms", r.Latency)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
			iconButton("trash", tr("删除")+" "+one.Address(), 12).OnClick(func() {
				m.pool.change(func(rows []poolRow) []poolRow {
					return slices.DeleteFunc(rows, func(x poolRow) bool { return x.Proxy == r.Proxy })
				})
			})
		})
	})
}
