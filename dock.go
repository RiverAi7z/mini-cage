package main

import (
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"minicage/internal/engine"
)

// busy counts the backups being written and read, which quitting would cut off.
var busy atomic.Int32

// running lists the environments that have, or are getting, a window.
func running() []row {
	return slices.DeleteFunc(load(), func(r row) bool { return !r.alive() })
}

// watchDock keeps the Dock icon's menu listing them: the way to their windows.
func watchDock() {
	last := ""
	for range time.Tick(time.Second) {
		rows := running()
		var items []*mygo.MenuItem
		var now strings.Builder
		for _, r := range rows {
			label := strings.TrimSpace(flag(r.Country) + " " + r.Name)
			now.WriteString(r.ID + label + "\n")
			items = append(items, &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) { engine.Focus(r.ID) }})
		}
		if now.String() == last {
			continue
		}
		last = now.String()
		if len(items) == 0 {
			mygo.App.Dock.SetMenu(nil)
		} else {
			mygo.App.Dock.SetMenu(mygo.NewMenu(items))
		}
	}
}
