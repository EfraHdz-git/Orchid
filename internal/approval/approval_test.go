package approval

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

type fakeNotifier struct {
	sent  chan Request
	fail  error
	onNew func(Request)
}

func (f *fakeNotifier) Notify(_ context.Context, r Request) error {
	if f.fail != nil {
		return f.fail
	}
	if f.sent != nil {
		f.sent <- r
	}
	if f.onNew != nil {
		go f.onNew(r)
	}
	return nil
}

func call(id, cmd string) *event.ToolCall {
	return &event.ToolCall{ID: id, SessionID: "s1", Tool: "Bash", Kind: event.KindShell,
		Normalized: event.Normalized{Command: cmd}}
}

var hit = policy.Hit{Decision: policy.Escalate, Tier: event.TierHigh, RuleID: "git.force_push"}

func TestApprovedWhileWaiting(t *testing.T) {
	var m *Manager
	m = NewManager(&fakeNotifier{onNew: func(r Request) {
		_ = m.Resolve(r.ID, Resolution{Approved: true, By: "phone"})
	}})
	_, out, err := m.Escalate(context.Background(), call("a", "git push -f"), hit, 5*time.Second)
	if err != nil || out.Parked || !out.Approved || out.By != "phone" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if len(m.Open()) != 0 {
		t.Fatal("request still open after resolution")
	}
}

func TestDeniedWhileWaiting(t *testing.T) {
	var m *Manager
	m = NewManager(&fakeNotifier{onNew: func(r Request) { _ = m.Resolve(r.ID, Resolution{Approved: false}) }})
	_, out, _ := m.Escalate(context.Background(), call("a", "x"), hit, 5*time.Second)
	if out.Parked || out.Approved {
		t.Fatalf("out=%+v", out)
	}
}

func TestParkThenGrantIsSingleUseAndExact(t *testing.T) {
	m := NewManager(&fakeNotifier{})
	tc := call("a", "git push --force")
	req, out, err := m.Escalate(context.Background(), tc, hit, 10*time.Millisecond)
	if err != nil || !out.Parked {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if open := m.Open(); len(open) != 1 || !open[0].Parked {
		t.Fatalf("open=%+v", open)
	}
	if _, ok := m.TakeGrant(tc); ok {
		t.Fatal("grant exists before approval")
	}
	if err := m.Resolve(req.ID, Resolution{Approved: true, By: "phone"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.TakeGrant(call("retry-id", "git push --force --tags")); ok {
		t.Fatal("grant matched a different command")
	}
	other := call("retry-id", "git push --force")
	other.SessionID = "s2"
	if _, ok := m.TakeGrant(other); ok {
		t.Fatal("grant matched another session")
	}
	if by, ok := m.TakeGrant(call("retry-id", "git push --force")); !ok || by != "phone" {
		t.Fatal("grant not honored on exact retry")
	}
	if _, ok := m.TakeGrant(call("again", "git push --force")); ok {
		t.Fatal("grant used twice")
	}
	if err := m.Resolve(req.ID, Resolution{Approved: true}); !errors.Is(err, ErrUnknown) {
		t.Fatalf("second resolve: %v", err)
	}
}

func TestParkedDenialLeavesNoGrant(t *testing.T) {
	m := NewManager(&fakeNotifier{})
	tc := call("a", "rm -rf build")
	req, _, _ := m.Escalate(context.Background(), tc, hit, time.Millisecond)
	_ = m.Resolve(req.ID, Resolution{Approved: false})
	if _, ok := m.TakeGrant(tc); ok {
		t.Fatal("denial produced a grant")
	}
}

func TestGrantExpires(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	m := NewManager(&fakeNotifier{})
	m.now = func() time.Time { return now }
	tc := call("a", "git push")
	req, _, _ := m.Escalate(context.Background(), tc, hit, time.Millisecond)
	_ = m.Resolve(req.ID, Resolution{Approved: true})
	now = now.Add(GrantTTL + time.Minute)
	if _, ok := m.TakeGrant(tc); ok {
		t.Fatal("expired grant honored")
	}
}

func TestNotifierFailureReturnsError(t *testing.T) {
	m := NewManager(&fakeNotifier{fail: errors.New("offline")})
	if _, _, err := m.Escalate(context.Background(), call("a", "x"), hit, time.Second); err == nil {
		t.Fatal("expected notifier error")
	}
	if len(m.Open()) != 0 {
		t.Fatal("failed request left open")
	}
}

func TestContextCancelParks(t *testing.T) {
	m := NewManager(&fakeNotifier{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, out, err := m.Escalate(ctx, call("a", "x"), hit, time.Hour)
	if err != nil || !out.Parked {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestRequesterCannotApproveRoutedRequest(t *testing.T) {
	m := NewManager(&fakeNotifier{})
	tc := call("a", "npm install x")
	tc.User = "dev"
	routed := policy.Hit{Decision: policy.Escalate, Tier: event.TierMedium, Approvers: []string{"@senior"}}
	req, _, _ := m.Escalate(context.Background(), tc, routed, time.Millisecond)
	if req.Requester != "dev" {
		t.Fatalf("requester %q", req.Requester)
	}
	for _, self := range []string{"dev", "local:dev", "DEV"} {
		if err := m.Resolve(req.ID, Resolution{Approved: true, By: self}); !errors.Is(err, ErrSelfApproval) {
			t.Fatalf("%s: err=%v", self, err)
		}
	}
	if err := m.Resolve(req.ID, Resolution{Approved: false, By: "dev"}); err != nil {
		t.Fatalf("withdrawing (deny) by the requester must be allowed: %v", err)
	}
	req2, _, _ := m.Escalate(context.Background(), call("b", "npm install y"), routed, time.Millisecond)
	if err := m.Resolve(req2.ID, Resolution{Approved: true, By: "hub:senior-ana"}); err != nil {
		t.Fatalf("a different approver must succeed: %v", err)
	}
	// Without approvers (solo mode) the developer approves their own agent.
	req3, _, _ := m.Escalate(context.Background(), tc, hit, time.Millisecond)
	if err := m.Resolve(req3.ID, Resolution{Approved: true, By: "local:dev"}); err != nil {
		t.Fatalf("solo approval: %v", err)
	}
}

func TestGrantKeyIgnoresAgentDescriptions(t *testing.T) {
	a, b := call("1", "go test ./..."), call("2", "go test ./...")
	a.Input = []byte(`{"command":"go test ./...","description":"run tests"}`)
	b.Input = []byte(`{"command":"go test ./...","description":"re-run the tests"}`)
	if GrantKey(a) != GrantKey(b) {
		t.Fatal("grant key depends on the agent's free-text description")
	}
}
