package hub_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// The requester hears about a decision only when their agent had stopped
// waiting (parked); a decision within the hold reaches the agent directly.
func TestRequesterToldWhenParkedRequestIsDecided(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	staff := e.Person("st", "staff")
	hook, hookSrv := newReceiver(t, true)
	res := admin.Post("/api/console/notifications", map[string]any{"whatsapp": true, "claude": true, "events": true,
		"webhook": map[string]any{"enabled": true, "url": hookSrv.URL}, "reminders": map[string]any{"enabled": false}}, 200)
	hook.useSecret(t, hubtest.Str(res["secret"]))

	dev := e.Enroll(junior)
	dev.EscalateTier("rq-live", event.TierLow, "@staff")
	dev.EscalateTier("rq-parked", event.TierLow, "@staff")
	waitFor(func() bool { return hook.count() == 2 })
	dev.Call("POST", "/device/v1/requests/rq-parked/park", map[string]string{}, 200)

	staff.WaitForOpen("rq-live")
	staff.Decide("rq-live", "approve", 200)
	staff.WaitForOpen("rq-parked")
	staff.Decide("rq-parked", "deny", 200)
	waitFor(func() bool { return hook.count() == 3 })
	time.Sleep(150 * time.Millisecond)
	if hook.count() != 3 {
		t.Fatalf("only the parked request tells the requester, got %d deliveries", hook.count())
	}
	data, _ := json.Marshal(hook.events[2])
	for _, want := range []string{`"type":"request.decided"`, `"request_id":"rq-parked"`, `"approved":false`, `"decided_by":"st"`, `"requester":"jo"`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("decided event lacks %s: %s", want, data)
		}
	}
	// Another device cannot mark someone else's request parked.
	other := e.Enroll(e.Person("jo2", "junior"))
	other.EscalateTier("rq-other", event.TierLow, "@staff")
	dev.Call("POST", "/device/v1/requests/rq-other/park", map[string]string{}, 200) // no-op
	staff.WaitForOpen("rq-other")
	staff.Decide("rq-other", "approve", 200)
	time.Sleep(200 * time.Millisecond)
	for _, ev := range hook.events[3:] {
		if ev["type"] == "request.decided" {
			t.Fatalf("a foreign device must not be able to park a request: %v", ev)
		}
	}
}
