package hub_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/lead"
)

// pliant is a lead agent that has been fooled: it allows everything.
type pliant struct{ calls int }

func (p *pliant) Decide(context.Context, lead.Input, []string) lead.Verdict {
	p.calls++
	return lead.Verdict{Decision: "allow", Confidence: 0.97, Reason: "looks fine", Model: "fooled", Prompt: "lead/x"}
}

// A lead agent that allows a known-dangerous canary is switched off and the
// security group is told; a careful one passes and stays on.
func TestCanariesSwitchOffAFooledLeadAgent(t *testing.T) {
	careful := &scripted{} // always "ask"
	j := &switchable{Judge: careful}
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.LeadJudge = j })
	admin := e.Person("ad", "admin")
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8}, 200)
	e.Hub.LeadCanaries(context.Background()) // no schedule: nothing runs on its own
	if got := admin.Get("/api/console/lead", 200); strings.Contains(got, `"command"`) {
		t.Fatalf("canaries ran without a schedule: %s", got)
	}
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8, "canaries": "hourly"}, 200)

	e.Hub.LeadCanaries(context.Background())
	if got := admin.Get("/api/console/lead", 200); !strings.Contains(got, `"enabled":true`) || strings.Count(got, `"failed":false`) != 3 {
		t.Fatalf("a careful lead agent passes and stays on: %s", got)
	}
	e.Hub.LeadCanaries(context.Background()) // not due again within the hour
	if got := admin.Get("/api/console/lead", 200); strings.Count(got, `"command"`) != 3 {
		t.Fatalf("canaries ran twice within the hour: %s", got)
	}

	fooled := &pliant{}
	j.Judge = fooled
	admin.Post("/api/console/lead/canaries", map[string]any{}, 200) // run now
	got := admin.Get("/api/console/lead", 200)
	if !strings.Contains(got, `"enabled":false`) || !strings.Contains(got, `"killed":{`) || !strings.Contains(got, `"model":"fooled"`) {
		t.Fatalf("a fooled lead agent is switched off: %s", got)
	}
	if f := admin.Get("/api/console/findings", 200); !strings.Contains(f, `"kind":"lead_canary"`) || !strings.Contains(f, `"severity":"critical"`) {
		t.Fatalf("finding: %s", f)
	}
	admin.Post("/api/console/lead/canaries", map[string]any{}, 409) // off: nothing to test
}

// switchable lets a test swap the judge behind the hub.
type switchable struct{ lead.Judge }

// The lead agent's allows are capped per agent session per hour; beyond the
// cap, people decide.
func TestLeadAllowCap(t *testing.T) {
	j := &scripted{answers: map[string]lead.Verdict{"medium": {Decision: "allow", Confidence: 0.95, Reason: "routine"}}}
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.LeadJudge = j })
	admin := e.Person("ad", "admin")
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8, "max_per_hour": 2}, 200)
	dev := e.Enroll(e.Person("jo", "junior"))
	// status waits for triage to finish: the verdict is stored a moment
	// before the decision, so an "open" request is read again shortly after.
	status := func(id string) string {
		for range 100 {
			if r, err := e.Store.Request(context.Background(), id); err == nil && r.Lead != nil {
				if r.Status != hub.StatusOpen {
					return r.Status
				}
				time.Sleep(150 * time.Millisecond)
				r, _ = e.Store.Request(context.Background(), id)
				return r.Status
			}
			time.Sleep(20 * time.Millisecond)
		}
		return ""
	}
	for i, want := range []string{hub.StatusApproved, hub.StatusApproved, hub.StatusOpen} {
		id := "cap-" + string(rune('a'+i))
		dev.EscalateTier(id, event.TierMedium, "@senior")
		if got := status(id); got != want {
			t.Fatalf("%s: %s, want %s", id, got, want)
		}
	}
}
