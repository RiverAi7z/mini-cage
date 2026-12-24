package main

// Choosing a proxy from the pool, however long the pool is: a search field over
// a list of which only what shows is made. The free and quick come first.

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"minicage/internal/proxy"
	"minicage/internal/store"
)

// choice is a proxy of the pool with what tells it apart.
type choice struct {
	store.Node
	Address, Scheme, UsedBy string
}

// matches is true when query, as typed, is part of one of fields.
func matches(query string, fields ...string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	return query == "" || slices.ContainsFunc(fields, func(field string) bool {
		return strings.Contains(strings.ToLower(field), query)
	})
}

// quickness orders proxies: those found working by latency, then the untried,
// then the failed.
func quickness(n store.Node) int64 {
	switch {
	case n.Failed != "":
		return 1 << 62
	case n.Latency > 0:
		return n.Latency
	}
	return 1 << 61
}

func (m *manager) choices() []choice {
	var list []choice
	for _, n := range m.picks.Get() {
		if matches(m.pickQuery.Get(), n.Address, n.Scheme, n.Country, n.UsedBy) {
			list = append(list, n)
		}
	}
	return list
}

func (m *manager) openPicker() {
	nodes, _ := store.Pool()
	var list []choice
	for _, n := range nodes {
		p, err := proxy.Parse(n.Proxy, "")
		if err != nil {
			continue
		}
		list = append(list, choice{n, p.Address(), p.Scheme, m.usedBy(n.Proxy)})
	}
	slices.SortStableFunc(list, func(a, b choice) int {
		return cmp.Or(cmp.Compare(min(len(a.UsedBy), 1), min(len(b.UsedBy), 1)), cmp.Compare(quickness(a.Node), quickness(b.Node)))
	})
	m.picks.Set(list)
	m.pickQuery.Set("")
	m.picking.Set(true)
}

// pick makes a proxy of the pool the environment's; "" is the system's.
func (m *manager) pick(setting, scheme string) {
	m.picking.Set(false)
	m.address.Set(setting)
	m.tested.Set(test{})
	if setting != "" {
		m.scheme.Set(max(0, slices.Index(schemes, scheme)))
		m.entered.Set(true)
	}
}

// pickerLine is one line of the picker: a mark, what it is, and a note.
func pickerLine(label string, chosen func() bool, mark func(), note string) ui.Element {
	line := ui.ButtonBase().Label(label).Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 8), s.Gap(8), s.Radius(7),
		s.Align(s.Center), s.Justify(s.Start), s.Hover(s.Background(s.Palette.SurfaceHover)))
	line.Children(func() {
		ui.Row().Style(s.Width(18), s.NoShrink(true), s.Justify(s.Center)).Children(mark)
		ui.Text(label).Style(s.NoShrink(true), s.FontSize(13))
		ui.Text(note).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"),
			s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Show(chosen, func() { tinted("checkmark", 11, s.Palette.Accent) })
	})
	return line
}

// poolPicker is the panel under the "from the pool" button.
func (m *manager) poolPicker(anchor ui.Element) {
	ui.Popover(anchor, m.picking, func(panel ui.Element) {
		panel.Style(s.Width(360), s.Padding(6), s.Gap(4), s.Radius(12), s.Background(s.Palette.Surface))
		search := ui.SearchField(m.pickQuery).Placeholder(tr("搜索地址、国家或环境"))
		search.Label(tr("搜索地址、国家或环境"))
		search.OnSubmit(func() {
			if list := m.choices(); len(list) > 0 {
				m.pick(list[0].Proxy, list[0].Scheme)
			}
		})
		search.Focus()
		pickerLine(tr("系统代理"), func() bool { return m.address.Get() == "" },
			func() { tinted("desktopcomputer", 12, s.Palette.TextMuted) }, "").
			OnClick(func() { m.pick("", "") })
		separator()
		ui.Show(func() bool { return len(m.choices()) == 0 }, func() {
			ui.Text(func() string {
				if len(m.picks.Get()) == 0 {
					return tr("代理池是空的")
				}
				return tr("没有匹配的代理")
			}).Style(s.Padding(10, 8), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}, func() {
			ui.List(m.choices, func(c choice) string { return c.Proxy }, func(c choice, _ ui.ListRow) {
				note := c.UsedBy
				if c.Latency > 0 {
					note = strings.TrimSuffix(fmt.Sprintf("%d ms · %s", c.Latency, c.UsedBy), " · ")
				}
				pickerLine(c.Address, func() bool { return m.address.Get() == c.Proxy }, func() {
					switch {
					case c.Failed != "":
						tinted("xmark.octagon.fill", 12, s.Palette.Danger)
					case c.Country != "":
						ui.Text(flag(c.Country))
					default:
						tinted("circle.dashed", 12, s.Palette.TextMuted)
					}
				}, note).OnClick(func() { m.pick(c.Proxy, c.Scheme) })
			}).RowHeight(32).Label(tr("代理池")).Style(s.MaxHeight(32 * 8))
		})
		separator()
		ui.Row().Style(s.Padding(0, 8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("%d / %d", len(m.choices()), len(m.picks.Get())) }).
				Style(s.Grow(1), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			linkButton(tr("管理代理池")).OnClick(func() { m.picking.Set(false); m.page.Set(pagePool) })
		})
	})
}
