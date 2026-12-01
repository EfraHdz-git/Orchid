package hubclient

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/daemon"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/lead"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

type alwaysAllow struct{}

func (alwaysAllow) Decide(context.Context, lead.Input, []string) lead.Verdict {
	return lead.Verdict{Decision: "allow", Confidence: 0.95, Reason: "routine", Model: "test"}
}

// The lead agent settles a medium-risk escalation for a waiting agent; a
// high-risk one still needs a person, even with the same verdict.
func TestLeadAgentSettlesForTheDevice(t *testing.T) {
	home := t.TempDir()
	t.Setenv(paths.EnvHome, home)
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte("profile: junior\n"), 0o600)
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.LeadJudge = alwaysAllow{} })
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8}, 200)
	dev := e.Enroll(junior)
	c, err := New(&Link{URL: e.Srv.URL, DeviceID: dev.ID, Token: dev.Token, User: dev.User, HubKey: e.KeyB64})
	if err != nil {
		t.Fatal(err)
	}
	tr := e.Srv.Client().Transport
	c.http, c.poll = &http.Client{Transport: tr, Timeout: 15 * time.Second}, &http.Client{Transport: tr, Timeout: 70 * time.Second}
	key, _ := audit.LoadOrCreateKey(filepath.Join(home, "device.key"))
	store, _ := audit.Open(filepath.Join(home, "audit.db"), key)
	t.Cleanup(func() { _ = store.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := daemon.New(store, log)
	d.EnableApprovals(approval.NewManager(nil), "", 3*time.Second, "")
	d.SetHub(c)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go c.Run(ctx, log, d.ResolveFromHub)

	call := func(cmd string) event.Decision {
		now := time.Now()
		return d.Decide(ctx, &event.ToolCall{ID: event.NewID(now), Time: now, Agent: event.AgentClaudeCode, SessionID: "s1", Cwd: home,
			Tool: "Bash", Kind: event.KindShell, Normalized: event.Normalized{Command: cmd}})
	}
	if dec := call("npm install zod"); dec.Outcome != event.OutcomeAllow || dec.DecidedBy != event.DecidedByLeadAgent {
		t.Fatalf("medium risk settled by the lead agent: %+v", dec)
	}
	if dec := call("git push --force origin main"); dec.Outcome == event.OutcomeAllow {
		t.Fatalf("high risk must wait for a person's passkey: %+v", dec)
	}
}
