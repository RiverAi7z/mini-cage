// Cage keeps isolated Claude environments: each one a Linux VM with a proxy,
// time zone and language of its own.
package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"minicage/internal/engine"
	"minicage/internal/store"
)

func main() {
	// The same program runs each environment, in a process of its own.
	if len(os.Args) == 3 && os.Args[1] == "engine" {
		if err := engine.Run(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	manager := newManager()
	open := func() {
		manager.window = mygo.NewWindow(mygo.WindowOptions{
			Title:         "Cage",
			Width:         860,
			Height:        580,
			MinWidth:      740,
			MinHeight:     480,
			TitleBarStyle: mygo.TitleBarHiddenInset,
			// The theme's background, so the window does not flash on opening.
			BackgroundColor: "light-dark(#faf9f5, #262624)",
			StateKey:        "split",
			Content:         ui.View(manager.view),
		})
	}
	mygo.App.WhenReady(func() {
		manager.appear(store.LoadSettings().Appearance)
		open()
		manager.watchUpdates(mygo.App.Version())
		go watchDock()
	})
	// Environment windows have no Dock icon of their own: Cage's stays while
	// any of them runs, and brings the manager back.
	mygo.App.OnWindowAllClosed(func() {
		if len(running()) == 0 && busy.Load() == 0 {
			mygo.App.Quit()
		}
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows && manager.window.IsDestroyed() {
			open()
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
