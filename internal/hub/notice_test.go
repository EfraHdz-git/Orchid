package hub_test

import (
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// owlid.notice carries news for a person (here: a catalog submission to an
// admin); each subscription gets only the event it subscribed to.
func TestNoticeEventForAssistants(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	access, _ := connect(t, e, admin)
	if list := rpc(t, e, access, "events/list", map[string]any{}); !strings.Contains(string(list["result"]), "owlid.notice") {
		t.Fatalf("events/list: %s", list["result"])
	}
	news, newsSrv := newReceiver(t, true)
	asks, asksSrv := newReceiver(t, true)
	for name, rc := range map[string]*receiver{"owlid.notice": news, "approval.requested": asks} {
		url := map[string]string{"owlid.notice": newsSrv.URL, "approval.requested": asksSrv.URL}[name]
		if r := rpc(t, e, access, "events/subscribe", map[string]any{"name": name, "arguments": map[string]any{},
			"delivery": map[string]any{"mode": "webhook", "url": url, "secret": rc.secret}}); !strings.Contains(string(r["result"]), "sub_") {
			t.Fatalf("subscribe %s: %v", name, r)
		}
	}
	if r := rpc(t, e, access, "events/subscribe", map[string]any{"name": "owlid.notice", "arguments": map[string]any{"min_risk": "high"},
		"delivery": map[string]any{"mode": "webhook", "url": newsSrv.URL, "secret": news.secret}}); !strings.Contains(string(r["error"]), "-32602") {
		t.Fatalf("notices take no arguments: %v", r)
	}
	junior.Post("/api/console/catalog", map[string]any{"name": "jira", "command": "jira-mcp", "reason": "tickets"}, 200)
	waitFor(func() bool { return news.count() == 1 })
	e.Enroll(junior).EscalateTier("nt-1", event.TierMedium, "@admin")
	waitFor(func() bool { return asks.count() == 1 })
	time.Sleep(150 * time.Millisecond)
	if news.count() != 1 || asks.count() != 1 {
		t.Fatalf("each subscription gets only its event: notices=%d approvals=%d", news.count(), asks.count())
	}
	if d, _ := news.events[0]["data"].(map[string]any); !strings.Contains(d["text"].(string), `"jira"`) || d["kind"] != "catalog submitted" {
		t.Fatalf("notice: %v", news.events[0])
	}
}
