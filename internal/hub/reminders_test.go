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

// With several requests due at once, each approver gets one digest (most
// severe first) instead of a reminder per request; the company webhook
// still hears about each request.
func TestReminderDigest(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	staff := e.Person("st", "staff")
	access, _ := connect(t, e, staff)
	news, newsSrv := newReceiver(t, true)
	asks, asksSrv := newReceiver(t, true)
	for name, rc := range map[string]*receiver{"owlid.notice": news, "approval.requested": asks} {
		url := map[string]string{"owlid.notice": newsSrv.URL, "approval.requested": asksSrv.URL}[name]
		rpc(t, e, access, "events/subscribe", map[string]any{"name": name, "arguments": map[string]any{},
			"delivery": map[string]any{"mode": "webhook", "url": url, "secret": rc.secret}})
	}
	admin.Post("/api/console/notifications", map[string]any{"events": true,
		"reminders": map[string]any{"enabled": true, "every_minutes": 30, "max": 2}}, 200)
	dev := e.Enroll(e.Person("jo", "junior"))
	dev.EscalateTier("dg-1", event.TierMedium, "@staff")
	dev.EscalateTier("dg-2", event.TierCritical, "@staff")
	waitFor(func() bool { return asks.count() == 2 })
	for _, id := range []string{"dg-1", "dg-2"} {
		e.Store.Backdate(t, id, 31*time.Minute)
	}
	e.Hub.Remind(context.Background())
	waitFor(func() bool { return news.count() == 1 })
	time.Sleep(150 * time.Millisecond)
	if asks.count() != 2 {
		t.Fatalf("the digest replaces per-request reminders for staff: %d approval events", asks.count())
	}
	d, _ := news.events[0]["data"].(map[string]any)
	text, _ := d["text"].(string)
	if title, _ := d["title"].(string); !strings.Contains(title, "2 requests waiting") {
		t.Fatalf("digest title: %v", d)
	}
	if strings.Index(text, "[critical]") > strings.Index(text, "[medium]") || !strings.Contains(text, "/") {
		t.Fatalf("most severe first, with the inbox link: %q", text)
	}
}
