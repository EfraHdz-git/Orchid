package approval

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A parked request survives a daemon restart, its late approval becomes a
// grant, and the grant survives another restart and is still single use.
func TestParkedRequestsAndGrantsSurviveRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.json")
	restart := func() *Manager {
		m := NewManager(&fakeNotifier{})
		if err := m.Persist(path); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := restart()
	tc := call("a", "npm install zod")
	req, out, err := m.Escalate(context.Background(), tc, hit, 10*time.Millisecond)
	if err != nil || !out.Parked {
		t.Fatalf("out=%+v err=%v", out, err)
	}

	m = restart() // overnight
	if open := m.Open(); len(open) != 1 || open[0].ID != req.ID || !open[0].Parked {
		t.Fatalf("parked request lost on restart: %+v", open)
	}
	if err := m.Resolve(req.ID, Resolution{Approved: true, By: "hub:sam"}); err != nil {
		t.Fatal(err)
	}

	m = restart()
	if len(m.Open()) != 0 {
		t.Fatal("a resolved request must not come back")
	}
	if by, ok := m.TakeGrant(call("retry", "npm install zod")); !ok || by != "hub:sam" {
		t.Fatal("grant lost on restart")
	}
	if _, ok := restart().TakeGrant(call("again", "npm install zod")); ok {
		t.Fatal("a used grant must stay used after a restart")
	}
}
