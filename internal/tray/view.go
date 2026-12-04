// Package tray is Owlid's icon in the notification area (Windows, Linux).
// It is a separate process from the daemon and only talks to it over the
// local control socket: if the tray crashes or is closed, supervision goes
// on. It shows whether agents are supervised, raises a badge when a
// person's attention is needed, and offers the everyday controls.
package tray

import (
	"fmt"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

// Kind is the icon's state.
type Kind int

// Icon states.
const (
	OK        Kind = iota // supervising, nothing waiting
	Attention             // approvals waiting, a session paused, or agents stopped
	Offline               // the daemon is not reachable: agents are not supervised
)

// View is what the tray shows for one daemon status.
type View struct {
	Kind      Kind
	Tooltip   string
	Status    string // first menu line
	Detail    string // second menu line: hub or notifier
	Mode      config.Mode
	Setting   config.Mode
	Paused    int
	HubURL    string
	Reachable bool
}

// tooltipMax keeps the tooltip within what Windows shows (128 characters).
const tooltipMax = 120

// ViewOf turns a status (or the error reaching the daemon) into a View.
func ViewOf(s *ipc.Status, err error) View {
	if err != nil || s == nil {
		return View{Kind: Offline, Status: "Daemon not running: agents are not supervised",
			Detail: "Start it from this menu or with: owlid daemon", Tooltip: "Owlid: daemon not running, agents are not supervised"}
	}
	v := View{Kind: OK, Mode: s.Mode, Setting: s.Setting, Paused: len(s.Paused), HubURL: s.HubURL, Reachable: true}
	switch {
	case s.Stopped != "":
		v.Kind, v.Status = Attention, "Agents stopped: "+s.Stopped
	case len(s.Paused) > 0:
		v.Kind, v.Status = Attention, plural(len(s.Paused), "agent session")+" paused by the circuit breaker"
	case s.Open > 0:
		v.Kind, v.Status = Attention, plural(s.Open, "approval")+" waiting"
	default:
		v.Status = "Watching your agents"
	}
	switch {
	case s.Hub != "":
		v.Detail = "Hub: " + s.Hub
	case s.Notifier != "":
		v.Detail = "Notifications: " + s.Notifier
	default:
		v.Detail = "Not linked to a hub"
	}
	v.Tooltip = clip(fmt.Sprintf("Owlid: %s (%s mode)", lowerFirst(v.Status), s.Mode), tooltipMax)
	return v
}

// ModeAction is the mode-switch menu item: its title and the mode it sets.
func (v View) ModeAction() (string, config.Mode) {
	if v.Mode == config.ModeAway {
		return "Switch to desk mode", config.ModeDesk
	}
	return "Switch to away mode", config.ModeAway
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}
