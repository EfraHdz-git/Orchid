package hub_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/lead"
)

// scripted is a lead agent whose answers the test sets per request.
type scripted struct {
	mu      sync.Mutex
	answers map[string]lead.Verdict // by rule id of the escalation
	seen    []string                // inputs, for "never asked" checks
	prec    [][]string
}

func (j *scripted) Decide(_ context.Context, in lead.Input, precedents []string) lead.Verdict {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seen = append(j.seen, in.Tier+":"+in.Action)
	j.prec = append(j.prec, precedents)
	if v, ok := j.answers[in.Tier]; ok {
		v.Model = "scripted"
		return v
	}
	return lead.Verdict{Decision: "ask", Confidence: 0.5, Reason: "not sure", Model: "scripted"}
}

func TestLeadAgentBoundedAuthority(t *testing.T) {
	j := &scripted{answers: map[string]lead.Verdict{
		"low":    {Decision: "deny", Confidence: 0.95, Reason: "exfiltrates secrets"},
		"medium": {Decision: "allow", Confidence: 0.9, Reason: "routine install"},
		"high":   {Decision: "allow", Confidence: 0.99, Reason: "looks fine"},
	}}
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.LeadJudge = j; c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	staff := e.Person("st", "staff")
	hook, hookSrv := newReceiver(t, true)
	res := admin.Post("/api/console/notifications", map[string]any{"whatsapp": true, "claude": true, "events": true,
		"webhook": map[string]any{"enabled": true, "url": hookSrv.URL}, "reminders": map[string]any{"enabled": false}}, 200)
	hook.useSecret(t, hubtest.Str(res["secret"]))
	dev := e.Enroll(junior)
	status := func(id string) (string, string) {
		r, err := e.Store.Request(context.Background(), id)
		if err != nil {
			return "", ""
		}
		return r.Status, r.DecidedBy
	}
	waitStatus := func(id, want string) {
		t.Helper()
		for i := 0; i < 150; i++ {
			if s, _ := status(id); s == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		s, by := status(id)
		t.Fatalf("%s: status %s by %s, want %s", id, s, by, want)
	}

	// Off by default: nothing is triaged.
	dev.EscalateTier("ld-off", event.TierMedium, "@staff")
	waitFor(func() bool { return hook.count() == 1 })
	if len(j.seen) != 0 {
		t.Fatal("a disabled lead agent must not be asked")
	}
	staff.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8}, 403)
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "gpt-5", "threshold": 0.8}, 400)
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8}, 200)

	// Medium + confident allow: settled, nobody notified.
	dev.EscalateTier("ld-md", event.TierMedium, "@staff")
	waitStatus("ld-md", hub.StatusApproved)
	if _, by := status("ld-md"); by != hub.LeadAgentName {
		t.Fatalf("decided by %q", by)
	}
	// Low + deny: denied (deny is allowed at any tier).
	dev.EscalateTier("ld-lo", event.TierLow, "@staff")
	waitStatus("ld-lo", hub.StatusDenied)
	// High + allow: never applied; approvers are notified with the recommendation.
	dev.EscalateTier("ld-hi", event.TierHigh, "@staff")
	waitFor(func() bool { return hook.count() == 2 })
	if s, _ := status("ld-hi"); s != hub.StatusOpen {
		t.Fatalf("the lead agent must not approve high risk: %s", s)
	}
	r, _ := e.Store.Request(context.Background(), "ld-hi")
	if !strings.Contains(string(r.Lead), "looks fine") {
		t.Fatalf("recommendation stored: %s", r.Lead)
	}
	// Critical: never sent to the model.
	n := len(j.seen)
	dev.EscalateTier("ld-cr", event.TierCritical, "@staff")
	waitFor(func() bool { return hook.count() == 3 })
	if len(j.seen) != n {
		t.Fatal("critical requests must not reach the lead agent")
	}
	time.Sleep(100 * time.Millisecond)
	if hook.count() != 3 {
		t.Fatalf("settled requests interrupt nobody: %d webhook events", hook.count())
	}
	// The console shows the setting to everyone; decisions are visible.
	if got := junior.Do(http.MethodGet, "/api/console/lead", nil, true, 200); !strings.Contains(string(got["settings"]), `"enabled":true`) {
		t.Fatalf("lead settings: %v", got)
	}

	// Precedents: a person approved a similar action earlier.
	staff.WaitForOpen("ld-hi")
	staff.Decide("ld-hi", "approve", 200)
	dev.EscalateTier("ld-hi2", event.TierHigh, "@staff")
	waitFor(func() bool { j.mu.Lock(); defer j.mu.Unlock(); return len(j.seen) == n+1 })
	j.mu.Lock()
	last := j.prec[len(j.prec)-1]
	j.mu.Unlock()
	if len(last) == 0 || !strings.Contains(last[0], "approved") {
		t.Fatalf("earlier human decisions are precedents: %v", last)
	}
}

// A device that sends the developer's task while the company has task
// context off (an outdated daemon, say) has it dropped before storage.
func TestHubDropsTaskUnlessSharing(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.LeadJudge = &scripted{} }) // never a real model in tests
	admin := e.Person("ad", "admin")
	dev := e.Enroll(e.Person("jo", "junior"))
	send := func(id string) string {
		r := hubtest.ForcePush(id, event.TierHigh, "@staff")
		r.Task = "migrate the users table"
		dev.Call(http.MethodPost, "/device/v1/requests", r, 200)
		got, _ := e.Store.Request(context.Background(), id)
		return string(got.Data)
	}
	if strings.Contains(send("t-off"), "migrate") {
		t.Fatal("task stored while task context is off")
	}
	if s := string(dev.Call(http.MethodGet, "/device/v1/settings", nil, 200)); !strings.Contains(s, `"task_context":false`) {
		t.Fatalf("settings: %s", s)
	}
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8, "task_context": true}, 200)
	if !strings.Contains(send("t-on"), "migrate") {
		t.Fatal("task kept once the company shares it")
	}
	if s := string(dev.Call(http.MethodGet, "/device/v1/settings", nil, 200)); !strings.Contains(s, `"task_context":true`) {
		t.Fatalf("settings: %s", s)
	}
}
