package hub_test

import (
	"context"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// listen subscribes p to approval.requested and returns the receiver.
func listen(t *testing.T, e *hubtest.Env, p *hubtest.Person) *receiver {
	t.Helper()
	access, _ := connect(t, e, p)
	rc, srv := newReceiver(t, true)
	rpc(t, e, access, "events/subscribe", map[string]any{"name": "approval.requested", "arguments": map[string]any{},
		"delivery": map[string]any{"mode": "webhook", "url": srv.URL, "secret": rc.secret}})
	return rc
}

// A request routed to @staff is announced to staff first; admins (who may
// also approve) hear only if nobody decided within the fallback delay, or
// at once when every staff member is unavailable.
func TestFallbackAndAvailability(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	staff := e.Person("st", "staff")
	toAdmin, toStaff := listen(t, e, admin), listen(t, e, staff)
	admin.Post("/api/console/notifications", map[string]any{"events": true, "reminders": map[string]any{"enabled": false},
		"fallback": map[string]any{"enabled": true, "after_minutes": 15}}, 200)
	dev := e.Enroll(e.Person("jo", "junior"))

	dev.EscalateTier("fb-1", event.TierHigh, "@staff")
	waitFor(func() bool { return toStaff.count() == 1 })
	time.Sleep(100 * time.Millisecond)
	if toAdmin.count() != 0 {
		t.Fatal("admins wait for the fallback")
	}
	e.Hub.Fallbacks(context.Background()) // too early
	time.Sleep(100 * time.Millisecond)
	if toAdmin.count() != 0 {
		t.Fatal("fallback before the delay")
	}
	e.Store.Backdate(t, "fb-1", 16*time.Minute)
	e.Hub.Fallbacks(context.Background())
	e.Hub.Fallbacks(context.Background()) // runs once
	waitFor(func() bool { return toAdmin.count() == 1 })
	time.Sleep(100 * time.Millisecond)
	if toStaff.count() != 1 || toAdmin.count() != 1 {
		t.Fatalf("the fallback tells the backups once, not staff again: staff=%d admin=%d", toStaff.count(), toAdmin.count())
	}

	// Staff away: straight to everyone eligible.
	staff.Post("/api/console/me/availability", map[string]any{"away": true}, 200)
	dev.EscalateTier("fb-2", event.TierHigh, "@staff")
	waitFor(func() bool { return toAdmin.count() == 2 })
	if toStaff.count() != 1 {
		t.Fatalf("an unavailable approver is skipped: %d", toStaff.count())
	}
}
