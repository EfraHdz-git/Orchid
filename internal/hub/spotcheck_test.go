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

// Each week the lead agent's own allows are sampled for an admin to
// review; a disagreement is a finding.
func TestSpotChecks(t *testing.T) {
	j := &scripted{answers: map[string]lead.Verdict{"medium": {Decision: "allow", Confidence: 0.95, Reason: "routine"}}}
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.LeadJudge = j })
	admin := e.Person("ad", "admin")
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8}, 200)
	jo := e.Person("jo", "junior")
	dev := e.Enroll(jo)
	for _, id := range []string{"sc-a", "sc-b"} {
		dev.EscalateTier(id, event.TierMedium, "@senior")
		for range 200 {
			if r, err := e.Store.Request(context.Background(), id); err == nil && r.Status == hub.StatusApproved {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	e.Hub.SpotChecks(context.Background())
	e.Hub.SpotChecks(context.Background()) // once a week
	got := admin.Get("/api/console/lead/spotchecks", 200)
	if strings.Count(got, `"request_id"`) != 2 || !strings.Contains(got, `"person":"jo"`) || !strings.Contains(got, `"verdict":""`) {
		t.Fatalf("sampled: %s", got)
	}
	jo.Post("/api/console/lead/spotchecks/sc-a", map[string]any{"verdict": "agree"}, 403) // admins review
	admin.Post("/api/console/lead/spotchecks/sc-a", map[string]any{"verdict": "maybe"}, 400)
	admin.Post("/api/console/lead/spotchecks/sc-a", map[string]any{"verdict": "agree"}, 200)
	admin.Post("/api/console/lead/spotchecks/sc-a", map[string]any{"verdict": "disagree"}, 404) // already reviewed
	admin.Post("/api/console/lead/spotchecks/sc-b", map[string]any{"verdict": "disagree", "note": "should have asked"}, 200)
	var f string
	for range 100 {
		if f = admin.Get("/api/console/findings?status=open", 200); strings.Contains(f, "lead_spotcheck") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Count(f, `"kind":"lead_spotcheck"`) != 1 {
		t.Fatalf("a disagreement is a finding: %s", f)
	}
	if l := admin.Get("/api/console/lead", 200); !strings.Contains(l, `"reviewed":2`) || !strings.Contains(l, `"disputed":1`) {
		t.Fatalf("week stats count reviews: %s", l)
	}
}
