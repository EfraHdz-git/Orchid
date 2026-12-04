//go:build windows || linux

package tray

import (
	"embed"
	"runtime"
	"time"

	"fyne.io/systray"

	"github.com/EfraHdz-git/owlid/internal/config"
)

//go:embed icons
var iconFS embed.FS

func icon(k Kind) []byte {
	name := map[Kind]string{OK: "ok", Attention: "alert", Offline: "off"}[k]
	ext := ".png"
	if runtime.GOOS == "windows" {
		ext = ".ico"
	}
	b, _ := iconFS.ReadFile("icons/" + name + ext)
	return b
}

// Run shows the tray icon until the person quits it.
func Run(d Daemon, o Options) error {
	release, err := singleInstance(o.Home)
	if err != nil {
		return err
	}
	defer release()
	if o.Every <= 0 {
		o.Every = 3 * time.Second
	}
	systray.Run(func() { ready(d, o) }, nil)
	return nil
}

type toggler interface {
	Show()
	Hide()
}

func show(item toggler, on bool) {
	if on {
		item.Show()
	} else {
		item.Hide()
	}
}

func ready(d Daemon, o Options) {
	systray.SetTitle("Owlid")
	status := systray.AddMenuItem("Owlid", "")
	status.Disable()
	detail := systray.AddMenuItem("", "")
	detail.Disable()
	systray.AddSeparator()
	openUI := systray.AddMenuItem("Open approvals", "The local Owlid page: approvals, activity, sessions")
	openConsole := systray.AddMenuItem("Open console", "The company console on the hub")
	systray.AddSeparator()
	mode := systray.AddMenuItem("Switch to away mode", "")
	auto := systray.AddMenuItem("Follow presence automatically", "Away after idle time, desk when you are back")
	resume := systray.AddMenuItem("Resume paused sessions", "Lift the circuit breaker's pauses")
	start := systray.AddMenuItem("Start the daemon", "Start supervising agents on this machine")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit tray", "Closes this icon only; supervision keeps running")

	views := make(chan View, 1)
	refresh := func() {
		go func() {
			s, err := d.Status()
			select {
			case views <- ViewOf(s, err):
			default:
			}
		}()
	}
	openLocal := func() {
		if url, err := d.UIURL(); err == nil {
			_ = o.Open(url)
		}
	}
	systray.SetOnTapped(openLocal)

	var cur View
	apply := func(v View) {
		cur = v
		systray.SetIcon(icon(v.Kind))
		systray.SetTooltip(v.Tooltip)
		status.SetTitle(v.Status)
		detail.SetTitle(v.Detail)
		title, _ := v.ModeAction()
		mode.SetTitle(title)
		show(openUI, v.Reachable)
		show(openConsole, v.HubURL != "")
		show(mode, v.Reachable)
		show(auto, v.Reachable && v.Setting != config.ModeAuto)
		show(resume, v.Paused > 0)
		show(start, !v.Reachable)
	}
	apply(ViewOf(d.Status()))

	go func() {
		t := time.NewTicker(o.Every)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				refresh()
			case v := <-views:
				apply(v)
			case <-openUI.ClickedCh:
				go openLocal()
			case <-openConsole.ClickedCh:
				if cur.HubURL != "" {
					_ = o.Open(cur.HubURL + "/console/")
				}
			case <-mode.ClickedCh:
				_, m := cur.ModeAction()
				_ = d.SetMode(m)
				refresh()
			case <-auto.ClickedCh:
				_ = d.SetMode(config.ModeAuto)
				refresh()
			case <-resume.ClickedCh:
				_ = d.Resume()
				refresh()
			case <-start.ClickedCh:
				_ = o.Start()
				time.AfterFunc(2*time.Second, refresh)
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}
