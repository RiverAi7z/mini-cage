package main

// The menu bar is the system's usual one, with what a Mac app keeps under its
// own name: looking for a newer version, and the settings.

import (
	"github.com/egoist/mygo"
)

func appMenu(check, settings func()) []*mygo.MenuItem {
	click := func(f func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { f() }
	}
	return []*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			{ID: "updates", Label: tr("检查更新…"), Click: click(check)},
			mygo.Separator(),
			{ID: "settings", Label: tr("设置…"), Accelerator: "Cmd+,", Click: click(settings)},
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleFileMenu},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
	}
}
