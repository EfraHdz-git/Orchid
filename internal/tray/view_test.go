package tray

import (
	"errors"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

func TestViewOf(t *testing.T) {
	off := ViewOf(nil, errors.New("no daemon"))
	if off.Kind != Offline || off.Reachable || !strings.Contains(off.Tooltip, "not supervised") {
		t.Fatalf("offline: %+v", off)
	}
	ok := ViewOf(&ipc.Status{Mode: config.ModeDesk, Setting: config.ModeAuto, Hub: "efraim at https://owlid.example", HubURL: "https://owlid.example"}, nil)
	if ok.Kind != OK || ok.Status != "Watching your agents" || ok.Detail != "Hub: efraim at https://owlid.example" ||
		ok.Tooltip != "Owlid: watching your agents (desk mode)" {
		t.Fatalf("ok: %+v", ok)
	}
	if title, m := ok.ModeAction(); title != "Switch to away mode" || m != config.ModeAway {
		t.Fatalf("mode action from desk: %q %s", title, m)
	}
	waiting := ViewOf(&ipc.Status{Mode: config.ModeAway, Open: 2, Notifier: "whatsapp"}, nil)
	if waiting.Kind != Attention || waiting.Status != "2 approvals waiting" || waiting.Detail != "Notifications: whatsapp" {
		t.Fatalf("waiting: %+v", waiting)
	}
	if title, m := waiting.ModeAction(); title != "Switch to desk mode" || m != config.ModeDesk {
		t.Fatalf("mode action from away: %q %s", title, m)
	}
	paused := ViewOf(&ipc.Status{Mode: config.ModeDesk, Paused: []string{"s1"}, Open: 3}, nil)
	if paused.Kind != Attention || paused.Status != "1 agent session paused by the circuit breaker" || paused.Paused != 1 {
		t.Fatalf("paused outranks waiting: %+v", paused)
	}
	stopped := ViewOf(&ipc.Status{Mode: config.ModeDesk, Stopped: strings.Repeat("incident ", 30)}, nil)
	if stopped.Kind != Attention || !strings.HasPrefix(stopped.Status, "Agents stopped: incident") || len(stopped.Tooltip) > tooltipMax {
		t.Fatalf("stopped: %+v", stopped)
	}
}
