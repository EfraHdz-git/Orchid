package hub_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// The company picks channels in the console: switching Claude off stops the
// routine, and the company webhook gets each request once, signed.
func TestCompanyNotificationChannels(t *testing.T) {
	var mu sync.Mutex
	fired := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fired++
		mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(api.Close)
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.ClaudeAPI = api.URL; c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	staff := e.Person("st", "staff")

	got := admin.Do(http.MethodGet, "/api/console/notifications", nil, true, 200)
	if string(got["whatsapp"]) != "true" || string(got["claude"]) != "true" || string(got["events"]) != "true" {
		t.Fatalf("defaults: every built-in channel on: %v", got)
	}
	// Only admins change settings; webhooks must be valid callback URLs.
	staff.Post("/api/console/notifications", map[string]any{"whatsapp": false}, 403)
	admin.Post("/api/console/notifications", map[string]any{"webhook": map[string]any{"enabled": true}}, 400)
	admin.Post("/api/console/notifications", map[string]any{"webhook": map[string]any{"enabled": true, "url": "ftp://x"}}, 400)

	// Each person connects their own Claude; an admin cannot set someone's token.
	admin.Post("/api/console/people/st/claude", map[string]any{"routine": "trig_x", "token": "sk-ant-x"}, 403)
	staff.Post("/api/console/people/st/claude", map[string]any{"routine": "nope", "token": "sk-ant-x"}, 400)
	staff.Post("/api/console/people/st/claude", map[string]any{"routine": "trig_st", "token": "sk-ant-oat01-st"}, 200)
	staff.Post("/api/console/people/st/claude", map[string]any{"test": true}, 200)
	mu.Lock()
	if fired != 1 {
		t.Fatalf("test alert must fire the routine once, fired %d", fired)
	}
	mu.Unlock()

	hook, hookSrv := newReceiver(t, true)
	res := admin.Post("/api/console/notifications", map[string]any{"whatsapp": true, "claude": false, "events": true,
		"webhook": map[string]any{"enabled": true, "url": hookSrv.URL, "min_risk": "medium"}}, 200)
	secret := hubtest.Str(res["secret"])
	if !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("a new webhook gets a secret, shown once: %v", res)
	}
	if strings.Contains(string(res["settings"]), "whsec_") {
		t.Fatal("the settings view must never carry the secret")
	}
	hook.useSecret(t, secret)

	// Saving again keeps the secret unless asked to rotate.
	if r := admin.Post("/api/console/notifications", map[string]any{"claude": false, "events": true, "whatsapp": true,
		"webhook": map[string]any{"enabled": true, "url": hookSrv.URL, "min_risk": "medium"}}, 200); hubtest.Str(r["secret"]) != "" {
		t.Fatal("re-saving must not rotate the secret")
	}
	if r := admin.Post("/api/console/notifications/test", map[string]any{}, 200); string(r["ok"]) != "true" {
		t.Fatalf("webhook test: %v", r)
	}

	dev := e.Enroll(junior)
	dev.EscalateTier("nt-low", event.TierLow, "@staff")
	dev.EscalateTier("nt-md", event.TierMedium, "@staff")
	waitFor(func() bool { return hook.count() == 2 })
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if fired != 1 {
		t.Fatalf("Claude is switched off: the routine must not fire for requests (fired %d)", fired)
	}
	if hook.count() != 2 || hook.badSigs != 0 {
		t.Fatalf("webhook: want the test + the medium request once, signed; got %d (bad sigs %d)", hook.count(), hook.badSigs)
	}
	data, _ := json.Marshal(hook.events[1])
	for _, want := range []string{`"type":"approval.requested"`, `"request_id":"nt-md"`, `"approvers":["@staff"]`, "/r/nt-md"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("webhook payload lacks %s: %s", want, data)
		}
	}

	// The reachability table shows who has which channel.
	view := admin.Do(http.MethodGet, "/api/console/notifications", nil, true, 200)
	var people []struct {
		Name   string
		Claude bool
	}
	_ = json.Unmarshal(view["people"], &people)
	for _, p := range people {
		if p.Claude != (p.Name == "st") {
			t.Fatalf("claude column: %+v", people)
		}
	}
}
