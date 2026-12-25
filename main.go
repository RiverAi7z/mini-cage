// Cage keeps isolated Claude environments: each one a Linux VM with a proxy,
// time zone and language of its own.
package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	// The system's own menu items and buttons in Chinese.
	_ "github.com/egoist/mygo/locales/zh-Hans"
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
	mygo.App.SetLanguages("en", "zh-Hans")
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
	// show brings the manager up at a page, for the menu.
	show := func(page int) {
		if manager.window.IsDestroyed() {
			open()
		} else {
			manager.window.Show()
		}
		manager.page.Set(page)
	}
	manager.relabel = func() {
		// The system's own items follow the same setting; "" is the Mac's.
		mygo.App.SetLocale(map[string]string{"zh": "zh-Hans", "en": "en"}[store.LoadSettings().Language])
		mygo.App.SetMenu(mygo.NewMenu(appMenu(func() {
			// The answer is shown in the window: bring it up.
			show(manager.page.Peek())
			manager.askForUpdate(mygo.App.Version())
		}, func() { show(pageSettings) })))
	}
	mygo.App.WhenReady(func() {
		manager.appear(store.LoadSettings().Appearance)
		open()
		manager.relabel()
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
