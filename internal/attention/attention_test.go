package attention

import (
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newRouter() (*Router, *clock) {
	c := &clock{time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)}
	r := New()
	r.Now = c.now
	return r, c
}
func allow() event.Decision { return event.Decision{Outcome: event.OutcomeAllow} }
func deny() event.Decision  { return event.Decision{Outcome: event.OutcomeDeny} }
func editCall(session, cwd, path string) *event.ToolCall {
	return &event.ToolCall{Agent: event.AgentClaudeCode, SessionID: session, Cwd: cwd, Kind: event.KindFileWrite, Tool: "Edit",
		Normalized: event.Normalized{Paths: []string{path}}}
}

func TestConflict(t *testing.T) {
	r, c := newRouter()
	if got := r.Observe(editCall("s1", "/repo", "a.go"), allow()); len(got) != 0 {
		t.Fatal("one writer is not a conflict")
	}
	c.advance(time.Minute)
	if got := r.Observe(editCall("s1", "/repo", "./a.go"), allow()); len(got) != 0 {
		t.Fatal("the same session rewriting its file is not a conflict")
	}
	c.advance(time.Minute)
	got := r.Observe(editCall("s2", "/other", "/repo/a.go"), allow())
	if len(got) != 1 || got[0].Kind != KindConflict || !strings.Contains(got[0].Summary, "s1") {
		t.Fatalf("conflict: %+v", got)
	}
	if again := r.Observe(editCall("s1", "/repo", "a.go"), allow()); len(again) != 0 {
		t.Fatal("an open signal is renewed, not raised again")
	}
	if n := len(r.Signals(nil)); n != 1 {
		t.Fatalf("signals: %d", n)
	}
	// A denied write did not happen, and an old write is not a conflict.
	r2, c2 := newRouter()
	r2.Observe(editCall("s1", "/r", "b.go"), deny())
	if got := r2.Observe(editCall("s2", "/r", "b.go"), allow()); len(got) != 0 {
		t.Fatal("denied write counted")
	}
	c2.advance(DefaultConflictWindow + time.Minute)
	if got := r2.Observe(editCall("s3", "/r", "b.go"), allow()); len(got) != 0 {
		t.Fatal("stale write counted")
	}
}

func TestLoop(t *testing.T) {
	r, c := newRouter()
	push := &event.ToolCall{Agent: event.AgentCodex, SessionID: "sess-123456789", Kind: event.KindShell, Tool: "Bash",
		Normalized: event.Normalized{Command: "git push --force"}}
	for i := 0; i < DefaultLoopAfter-1; i++ {
		if got := r.Observe(push, deny()); len(got) != 0 {
			t.Fatalf("raised after %d blocks", i+1)
		}
		c.advance(time.Minute)
	}
	got := r.Observe(push, event.Decision{Outcome: event.OutcomePark})
	if len(got) != 1 || got[0].Kind != KindLoop || !strings.Contains(got[0].Summary, "git push --force") {
		t.Fatalf("loop: %+v", got)
	}
	if !r.Dismiss(got[0].ID) || len(r.Signals(nil)) != 0 {
		t.Fatal("dismiss")
	}
	// Blocks spread beyond the window do not add up.
	r2, c2 := newRouter()
	for i := 0; i < 5; i++ {
		if got := r2.Observe(push, deny()); len(got) != 0 {
			t.Fatal("spread-out blocks raised a loop")
		}
		c2.advance(DefaultLoopWindow/2 + time.Minute)
	}
}

func TestWaitingAndExpiry(t *testing.T) {
	r, c := newRouter()
	created := c.t
	open := []approval.Request{
		{ID: "p1", Created: created, Parked: true, ToolCall: event.ToolCall{Agent: event.AgentCodex, Normalized: event.Normalized{Command: "dd if=x"}}},
		{ID: "w1", Created: created}, // waiting on a remote human, not parked
	}
	if len(r.Signals(open)) != 0 {
		t.Fatal("too early")
	}
	c.advance(DefaultWaitAfter)
	s := r.Signals(open)
	if len(s) != 1 || s[0].Kind != KindWaiting || !strings.Contains(s[0].Summary, "p1") {
		t.Fatalf("waiting: %+v", s)
	}
	r.Observe(editCall("a", "/r", "x"), allow())
	r.Observe(editCall("b", "/r", "x"), allow())
	c.advance(signalTTL + time.Minute)
	if s := r.Signals(nil); len(s) != 0 {
		t.Fatalf("signals expire when the stream stops renewing them: %+v", s)
	}
}
