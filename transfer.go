package main

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"minicage/internal/engine"
	"minicage/internal/store"
)

// sizes is the disk space of each environment, measured now and then: adding
// up the files is not something to do each time the list is read.
var sizes sync.Map

func measure() {
	envs, _ := store.List()
	for _, e := range envs {
		sizes.Store(e.ID, store.Usage(e.ID))
	}
}

func size(id string) int64 {
	n, _ := sizes.Load(id)
	total, _ := n.(int64)
	return total
}

// export asks where to, and writes a backup of the environment there.
func (m *manager) export(id string) {
	options := mygo.SaveDialogOptions{Parent: m.window, DefaultPath: m.find(id).Name + ".cage",
		Message: tr("备份里含登录状态和代理密码，请妥善保管")}
	go func() {
		if path, err := mygo.Dialog.Save(options); err == nil && path != "" {
			m.post(func() { m.exportTo(id, path, mygo.Shell.ShowItemInFolder) })
		}
	}()
}

func (m *manager) exportTo(id, path string, done func(path string)) {
	if m.exporting.Peek() != "" {
		return
	}
	m.problem.Set("")
	m.exporting.Set(id)
	busy.Add(1)
	go func() {
		defer busy.Add(-1)
		err := store.Backup(id, path)
		m.post(func() {
			m.exporting.Set("")
			if err != nil {
				m.problem.Set(trMessage(err.Error()))
			} else {
				done(path)
			}
		})
	}()
}

// importEnv asks for a backup and adds its environment.
func (m *manager) importEnv() {
	m.choosePath(mygo.OpenDialogOptions{}, func(path string) {
		m.post(func() { m.importFrom(path) })
	})
}

func (m *manager) importFrom(path string) {
	if m.importing.Peek() {
		return
	}
	m.problem.Set("")
	m.importing.Set(true)
	busy.Add(1)
	go func() {
		defer busy.Add(-1)
		e, err := store.Restore(path)
		if err == nil {
			sizes.Store(e.ID, store.Usage(e.ID))
		}
		m.post(func() {
			m.importing.Set(false)
			if err != nil {
				m.page.Set(pageEnv)
				m.problem.Set(trMessage(err.Error()))
				return
			}
			m.refresh()
			m.open(e)
		})
	}()
}

// checkUpdate looks for a newer Cage, and says so where the version is shown.
// Not finding out is not worth a word.
func (m *manager) checkUpdate(current string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if newer, err := engine.Newer(ctx, current); err == nil && newer != "" {
			m.post(func() { m.newer.Set(newer) })
		}
	}()
}
