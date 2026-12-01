package hubclient

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/daemon"
	"github.com/EfraHdz-git/owlid/internal/desktop"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

// The full day-to-day loop: nobody answers within the hold, so the agent
// is parked and moves on; the daemon tells the hub; a later approval
// becomes a one-time grant, so the agent's retry of the same action passes.
func TestParkedRequestApprovedLaterBecomesGrant(t *testing.T) {
	home := t.TempDir()
	t.Setenv(paths.EnvHome, home)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("profile: junior\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := hubtest.NewEnv(t)
	junior := e.Person("jules", "junior")
	staff := e.Person("sam", "staff")
	dev := e.Enroll(junior)
	c, err := New(&Link{URL: e.Srv.URL, DeviceID: dev.ID, Token: dev.Token, User: dev.User, HubKey: e.KeyB64})
	if err != nil {
		t.Fatal(err)
	}
	tr := e.Srv.Client().Transport
	c.http, c.poll = &http.Client{Transport: tr, Timeout: 15 * time.Second}, &http.Client{Transport: tr, Timeout: 70 * time.Second}
	key, _ := audit.LoadOrCreateKey(filepath.Join(home, "device.key"))
	store, err := audit.Open(filepath.Join(home, "audit.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := daemon.New(store, log)
	d.EnableApprovals(approval.NewManager(nil), "", 300*time.Millisecond, "")
	d.SetHub(c)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go c.Run(ctx, log, d.ResolveFromHub)

	call := func() *event.ToolCall {
		now := time.Now()
		return &event.ToolCall{ID: event.NewID(now), Time: now, Agent: event.AgentClaudeCode, SessionID: "s1", Cwd: home,
			Tool: "Bash", Kind: event.KindShell, Normalized: event.Normalized{Command: "npm install zod"}}
	}
	first := call()
	if dec := d.Decide(ctx, first); dec.Outcome != event.OutcomePark || !strings.Contains(dec.Reason, "retry exactly the same action") {
		t.Fatalf("no answer within the hold must park: %+v", dec)
	}
	staff.WaitForOpen(first.ID)
	for i := 0; !e.Store.Parked(ctx, first.ID); i++ { // the park report is asynchronous
		if i > 100 {
			t.Fatal("the daemon did not tell the hub it parked the request")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var toasts []string
	toasted := make(chan struct{}, 1)
	desktop.Sent = func(title, text string) { toasts = append(toasts, title+": "+text); toasted <- struct{}{} }
	t.Cleanup(func() { desktop.Sent = nil })
	staff.Decide(first.ID, "approve", 200)
	select {
	case <-toasted:
		if !strings.Contains(toasts[0], "sam approved") || !strings.Contains(toasts[0], "npm install zod") || !strings.Contains(toasts[0], "continue") {
			t.Fatalf("toast: %v", toasts)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the developer must get a desktop notification when a parked request is decided")
	}

	// The decision arrives over the long poll and becomes a grant.
	deadline := time.Now().Add(10 * time.Second)
	for {
		dec := d.Decide(ctx, call())
		if dec.Outcome == event.OutcomeAllow && dec.DecidedBy == event.DecidedByGrant {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the retry was not allowed by the later approval: %+v", dec)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
