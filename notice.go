package main

// What the look for a newer version found is said in a dialog of the app's
// own, so that it has the app's colours: the system's alert has its own blue.

import (
	_ "embed"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed resources/icon.png
var iconPNG []byte

var appIcon = sync.OnceValue(func() *ui.Bitmap {
	// Three pixels to the point, at the size it is shown.
	icon, err := ui.DecodeBitmapScaled(iconPNG, 192)
	if err != nil {
		panic(err) // the picture built into the app
	}
	return icon
})

type notice struct {
	Title, Detail string
	// Action is the button that does something about it, and Do what it does;
	// without one there is only OK.
	Action string
	Do     func()
}

func (m *manager) tell(n notice) {
	m.notice.Set(n)
	m.noticing.Set(true)
}

// wide has the buttons of the dialog share its whole width, as the system's do.
func wide(button ui.Element) ui.Element {
	return button.Style(s.Grow(1), s.Basis(0), s.Height(32), s.Radius(16), s.Justify(s.Center))
}

func (m *manager) noticeDialog() {
	ui.Dialog(m.noticing, func(panel ui.Element) {
		panel.Style(s.Width(280), s.MinWidth(0), s.Radius(20))
		ui.Image(appIcon()).Style(s.Width(56), s.Height(56))
		ui.Text(func() string { return m.notice.Get().Title }).Style(s.FontWeight(s.Bold), s.FontSize(15))
		ui.Show(func() bool { return m.notice.Get().Detail != "" }, func() {
			ui.Text(func() string { return m.notice.Get().Detail }).Style(s.TextColor(s.Palette.TextMuted))
		})
		ui.Row().Style(s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
			ui.Show(func() bool { return m.notice.Get().Action == "" }, func() {
				wide(ui.PrimaryButton(tr("好"))).AutoFocus().OnClick(func() { m.noticing.Set(false) })
			}, func() {
				wide(ui.Button(tr("稍后"))).OnClick(func() { m.noticing.Set(false) })
				wide(ui.PrimaryButton(func() string { return m.notice.Get().Action })).AutoFocus().OnClick(func() {
					do := m.notice.Peek().Do
					m.noticing.Set(false)
					do()
				})
			})
		})
	})
}
