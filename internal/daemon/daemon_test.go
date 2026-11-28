package daemon

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// isolate points OWLID_HOME at an empty temp dir so the real user layer in
// ~/.owlid never influences a test.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(paths.EnvHome, dir)
	return dir
}

func newDaemon(t *testing.T) (*Daemon, *audit.Store) {
	t.Helper()
	isolate(t)
	dir := t.TempDir()
	key, err := audit.LoadOrCreateKey(filepath.Join(dir, "device.key"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := audit.Open(filepath.Join(dir, "audit.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return New(store, discardLog()), store
}

func TestToDecision(t *testing.T) {
	hit := func(d policy.Decision, rule, msg string, tier event.Tier) policy.Verdict {
		return policy.Verdict{Hit: policy.Hit{Decision: d, RuleID: rule, Message: msg, Tier: tier}}
	}
	cases := []struct {
		name    string
		v       policy.Verdict
		outcome event.Outcome
		surface event.Surface
		reason  string
	}{
		{"allow", hit(policy.Allow, "git.read", "", event.TierLow), event.OutcomeAllow, "", "Owlid: allowed by rule git.read"},
		{"allow by default", hit(policy.Allow, "", "", event.TierLow), event.OutcomeAllow, "", "Owlid: allowed by policy default"},
		{"escalate", hit(policy.Escalate, "git.push", "Pushing.", event.TierMedium), event.OutcomeAsk, event.SurfaceNative,
			"Owlid: Pushing. (rule git.push, tier medium)"},
		{"escalate default no message", hit(policy.Escalate, "", "", event.TierMedium), event.OutcomeAsk, event.SurfaceNative,
			"Owlid: needs a human decision (policy default, tier medium)"},
		{"deny", hit(policy.Deny, "secrets.files", "Off limits.", event.TierCritical), event.OutcomeDeny, "",
			"Owlid blocked this: Off limits. (rule secrets.files)"},
		{"unknown decision fails safe", hit(policy.Decision("maybe"), "x", "m", event.TierLow), event.OutcomeDeny, "",
			"Owlid blocked this: m (rule x)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := toDecision("tc1", c.v)
			if d.ToolCallID != "tc1" || d.Outcome != c.outcome || d.Surface != c.surface || d.Reason != c.reason ||
				d.DecidedBy != event.DecidedByRules || d.RuleID != c.v.RuleID || d.Tier != c.v.Tier {
				t.Fatalf("got %+v", d)
			}
		})
	}
}

func TestHandlePingAndBadRequests(t *testing.T) {
	d, _ := newDaemon(t)
	ctx := context.Background()
	if r := d.Handle(ctx, ipc.Request{Type: ipc.TypePing}); r.Version == "" || r.Error != "" {
		t.Fatalf("ping: %+v", r)
	}
	if r := d.Handle(ctx, ipc.Request{Type: ipc.TypeDecide}); r.Decision != nil || !strings.Contains(r.Error, "tool_call") {
		t.Fatalf("decide without call: %+v", r)
	}
	for _, typ := range []string{"", "bogus", "DECIDE"} {
		if r := d.Handle(ctx, ipc.Request{Type: typ}); !strings.Contains(r.Error, "unknown request type") {
			t.Errorf("type %q: %+v", typ, r)
		}
	}
}

func shell(cwd, cmd string) *event.ToolCall {
	return &event.ToolCall{Agent: event.AgentClaudeCode, ID: "id-" + cmd, Tool: "Bash", Kind: event.KindShell, Cwd: cwd,
		Input: []byte(`{"command":"secret-input"}`), Normalized: event.Normalized{Command: cmd}}
}

func TestHandleDecideRecordsAudit(t *testing.T) {
	d, store := newDaemon(t)
	d.machine, d.user = "box1", "dev"
	ctx := context.Background()
	cwd := t.TempDir()

	tc := shell(cwd, "git status")
	r := d.Handle(ctx, ipc.Request{Type: ipc.TypeDecide, ToolCall: tc})
	if r.Error != "" || r.Decision == nil || r.Decision.Outcome != event.OutcomeAllow || r.Decision.RuleID != "git.read" {
		t.Fatalf("decide: %+v", r)
	}
	if tc.MachineID != "box1" || tc.User != "dev" {
		t.Fatalf("machine/user not filled: %q %q", tc.MachineID, tc.User)
	}

	preset := shell(cwd, "cat .env")
	preset.MachineID, preset.User = "other", "someone"
	if dec := d.Decide(ctx, preset); dec.Outcome != event.OutcomeDeny || dec.RuleID != "secrets.shell_read" {
		t.Fatalf("cat .env: %+v", dec)
	}
	if preset.MachineID != "other" || preset.User != "someone" {
		t.Fatal("caller-provided machine/user overwritten")
	}

	n, err := store.Verify(ctx)
	if err != nil || n != 2 {
		t.Fatalf("verify: n=%d err=%v", n, err)
	}
	rows, _ := store.Rows(ctx, 0)
	if !strings.Contains(rows[0].Body, `"machine_id":"box1"`) || !strings.Contains(rows[1].Body, "secrets.shell_read") {
		t.Fatalf("rows: %+v", rows)
	}
	for _, row := range rows {
		if strings.Contains(row.Body, "secret-input") {
			t.Fatal("class A input reached the audit log")
		}
	}
}

func TestDecideSurvivesAuditFailure(t *testing.T) {
	d, store := newDaemon(t)
	_ = store.Close() // every append now fails
	dec := d.Decide(context.Background(), shell(t.TempDir(), "git status"))
	if dec.Outcome != event.OutcomeAllow {
		t.Fatalf("a broken audit log must not change the decision: %+v", dec)
	}
}

func TestDecideUnknownCommandAsks(t *testing.T) {
	d, _ := newDaemon(t)
	dec := d.Decide(context.Background(), shell(t.TempDir(), "some-unknown-tool"))
	if dec.Outcome != event.OutcomeAsk || dec.RuleID != "" || dec.Surface != event.SurfaceNative ||
		!strings.Contains(dec.Reason, "policy default") {
		t.Fatalf("got %+v", dec)
	}
}
