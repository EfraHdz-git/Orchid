package hub_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// Decided requests show under "recent" in the inbox, newest first.
func TestInboxRecentNewestFirst(t *testing.T) {
	e := hubtest.NewEnv(t)
	junior := e.Person("jo", "junior")
	staff := e.Person("st", "staff")
	dev := e.Enroll(junior)
	for _, id := range []string{"in-1", "in-2"} {
		dev.EscalateTier(id, event.TierLow, "@staff")
		staff.WaitForOpen(id)
		staff.Decide(id, "approve", 200)
	}
	e.Store.Backdate(t, "in-1", 60e9) // in-1 is the older one
	out := staff.Do(http.MethodGet, "/api/inbox", nil, true, 200)
	var recent []struct{ ID string }
	_ = json.Unmarshal(out["recent"], &recent)
	if len(recent) != 2 || recent[0].ID != "in-2" {
		t.Fatalf("recent must list decided requests, newest first: %s", out["recent"])
	}
}
