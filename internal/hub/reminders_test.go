package hub_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// An undecided request is announced again on the schedule, at most Max
// times, and never once it is decided.
func TestRemindersForUndecidedRequests(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	staff := e.Person("st", "staff")
	hook, hookSrv := newReceiver(t, true)
	res := admin.Post("/api/console/notifications", map[string]any{"whatsapp": true, "claude": true, "events": true,
		"webhook":   map[string]any{"enabled": true, "url": hookSrv.URL},
		"reminders": map[string]any{"enabled": true, "every_minutes": 30, "max": 2}}, 200)
	hook.useSecret(t, hubtest.Str(res["secret"]))
	if !strings.Contains(string(res["settings"]), `"reminders":{"enabled":true,"every_minutes":30,"max":2}`) {
		t.Fatalf("settings: %s", res["settings"])
	}

	dev := e.Enroll(junior)
	dev.EscalateTier("rm-open", event.TierMedium, "@staff")
	dev.EscalateTier("rm-done", event.TierLow, "@staff")
	waitFor(func() bool { return hook.count() == 2 })
	ctx := context.Background()

	e.Hub.Remind(ctx) // nothing is due yet
	time.Sleep(100 * time.Millisecond)
	if hook.count() != 2 {
		t.Fatalf("too early for a reminder: %d deliveries", hook.count())
	}
	staff.WaitForOpen("rm-done")
	staff.Decide("rm-done", "approve", 200)
	for _, id := range []string{"rm-open", "rm-done"} {
		e.Store.Backdate(t, id, 31*time.Minute)
	}
	e.Hub.Remind(ctx)
	waitFor(func() bool { return hook.count() == 3 })
	time.Sleep(100 * time.Millisecond)
	if hook.count() != 3 {
		t.Fatalf("one reminder for the open request only, got %d deliveries", hook.count())
	}
	data, _ := json.Marshal(hook.events[2])
	for _, want := range []string{`"request_id":"rm-open"`, `"reminder":1`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("reminder lacks %s: %s", want, data)
		}
	}
	e.Hub.Remind(ctx) // the interval restarts from the last reminder
	time.Sleep(100 * time.Millisecond)
	if hook.count() != 3 {
		t.Fatal("reminders must wait a full interval after the last one")
	}
	e.Store.BackdateReminder(t, "rm-open", 31*time.Minute)
	e.Hub.Remind(ctx)
	waitFor(func() bool { return hook.count() == 4 })
	e.Store.BackdateReminder(t, "rm-open", 31*time.Minute)
	e.Hub.Remind(ctx) // max 2
	time.Sleep(150 * time.Millisecond)
	if hook.count() != 4 {
		t.Fatalf("at most 2 reminders, got %d deliveries", hook.count())
	}
}
