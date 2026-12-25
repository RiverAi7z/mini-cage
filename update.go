package main

// Cage replaces itself with the newest release when asked to: the framework's
// updater downloads it, checks that it is signed with the key this build
// carries, and swaps the bundles once the app has quit.

import (
	"context"
	"errors"
	"fmt"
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

// askForUpdate looks for a newer Cage because the menu was asked to, and so
// answers whatever it finds.
func (m *manager) askForUpdate(current string) {
	if m.asking || m.updating.Peek().Busy {
		return
	}
	m.asking = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		latest, err := m.latest(ctx)
		replaces := m.replaceable()
		m.post(func() {
			versions := fmt.Sprintf(tr("最新版本 %s，当前版本 %s。"), latest, current)
			message, detail, buttons := tr("已是最新版本"), versions, []string{tr("好")}
			var accept func()
			switch {
			case err != nil:
				message, detail = tr("无法检查更新"), ""
			case engine.After(latest, current):
				m.replaces.Set(replaces)
				m.newer.Set(latest)
				message = tr("发现新版本")
				action := tr("更新")
				// What goes wrong is said here too: the version line may
				// be scrolled out of sight.
				ok := tr("好")
				accept = func() {
					m.page.Set(pageSettings)
					m.selfUpdate(func(problem string) { go m.ask(problem, "", ok) })
				}
				if !replaces {
					action = tr("下载")
					accept = func() { mygo.Shell.OpenExternal(engine.DownloadPage) }
				}
				buttons = []string{action, tr("稍后")}
			}
			go func() {
				chosen := m.ask(message, detail, buttons...)
				m.post(func() {
					m.asking = false
					if chosen == 0 && accept != nil {
						accept()
					}
				})
			}()
		})
	}()
}

// ask shows a dialog and tells which of its buttons was chosen. The last one
// is what Escape chooses. It stands by itself: hung from a window, macOS
// leaves the app's icon out.
func ask(message, detail string, buttons ...string) int {
	chosen, err := mygo.Dialog.Message(mygo.MessageOptions{
		Message: message, Detail: detail, Buttons: buttons, CancelButton: len(buttons) - 1})
	if err != nil {
		return -1
	}
	return chosen.Button
}

// selfUpdate installs the newer Cage and starts it. Environments have to be
// stopped: they run from the files that are replaced. failed, if given, hears
// why it did not happen.
func (m *manager) selfUpdate(failed func(problem string)) {
	if m.updating.Peek().Busy {
		return
	}
	report := func(problem string) {
		m.updating.Set(updating{Problem: problem})
		if failed != nil {
			failed(problem)
		}
	}
	if len(running()) > 0 || busy.Load() > 0 {
		report(tr("请先停止所有环境"))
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
			report(tr("更新失败"))
		})
	}()
}
