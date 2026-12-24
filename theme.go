package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// theme is the look of Claude's own apps: warm paper or warm charcoal, flat,
// hairline borders, one terracotta accent.
func theme(dark bool) *ui.Theme {
	t := ui.LightTheme()
	bg, surface, hover, pressed := "#faf9f5", "#ffffff", "#f0eee6", "#e8e6dc"
	ink, muted, line := s.RGB(20, 20, 19), s.Hex("#73726c"), s.RGB(31, 30, 29)
	if dark {
		t = ui.DarkTheme()
		bg, surface, hover, pressed = "#262624", "#30302e", "#393937", "#454542"
		ink, muted, line = s.Hex("#faf9f5"), s.Hex("#9c9a92"), s.RGB(222, 220, 209)
	}
	t.Background, t.Surface = s.Hex(bg), s.Hex(surface)
	t.SurfaceHover, t.SurfacePressed = s.Hex(hover), s.Hex(pressed)
	t.Text, t.TextMuted = ink, muted
	t.Border, t.BorderStrong = line.Alpha(0.14), line.Alpha(0.3)
	t.Accent, t.AccentText = s.Hex("#c6613f"), s.Hex("#ffffff")
	t.AccentHover, t.AccentPressed = s.Hex("#d97757"), s.Hex("#ae5630")
	t.Focus = s.Hex("#d97757").Alpha(0.5)
	t.Selection = s.Hex("#d97757").Alpha(0.3)
	t.Radius = 8
	return t
}
