package main

// Cage replaces itself with the newest release when asked to: the framework's
// updater downloads it, checks that it is signed with the key this build
// carries, and swaps the bundles once the app has quit.

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"

	"minicage/internal/engine"
)

// updating is how far the installation of a newer Cage has got.
type updating struct {
	Busy    bool
	Percent int
	Problem string
}

var errNoRelease = errors.New("这个版本不能自动安装")

// checkEvery is how often a Cage left open looks for a newer one.
const checkEvery = 6 * time.Hour

// watchUpdates looks for a newer Cage now and then, and says so where the
// version is shown. Not finding out is not worth a word.
func (m *manager) watchUpdates(current string) {
	go func() {
		for {
			m.checkUpdate(current)
			time.Sleep(checkEvery)
		}
	}()
}

func (m *manager) checkUpdate(current string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if newer, err := engine.Newer(ctx, current); err == nil && newer != "" {
		// A build that cannot replace itself only points at the download.
		replaces := mygo.Updater.Enabled()
		m.post(func() {
			m.replaces.Set(replaces)
			m.newer.Set(newer)
		})
	}
}

// install puts the newest release where this app is. report hears how far the
// download is, from 0 to 100.
func install(ctx context.Context, report func(int)) error {
	up, err := mygo.Updater.Check(ctx)
	if err != nil {
		return err
	}
	if up == nil {
		return errNoRelease
	}
	return up.Install(ctx, func(downloaded, total int64) {
		if total > 0 {
			report(int(downloaded * 100 / total))
		}
	})
}

// selfUpdate installs the newer Cage and starts it. Environments have to be
// stopped: they run from the files that are replaced.
func (m *manager) selfUpdate() {
	if m.updating.Peek().Busy {
		return
	}
	if len(running()) > 0 || busy.Load() > 0 {
		m.updating.Set(updating{Problem: tr("请先停止所有环境")})
		return
	}
	m.updating.Set(updating{Busy: true})
	busy.Add(1)
	go func() {
		defer busy.Add(-1)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		last := 0
		err := m.install(ctx, func(percent int) {
			if percent != last {
				last = percent
				m.post(func() { m.updating.Set(updating{Busy: true, Percent: percent}) })
			}
		})
		if err == nil {
			onMain(m.relaunch)
			return
		}
		m.post(func() {
			// What went wrong underneath is of no use here.
			m.updating.Set(updating{Problem: tr("更新失败")})
		})
	}()
}
