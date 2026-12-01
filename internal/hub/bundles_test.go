package hub_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

func TestContextBundles(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	senior := e.Person("se", "senior")
	hook, hookSrv := newReceiver(t, true)
	res := admin.Post("/api/console/notifications", map[string]any{"whatsapp": true, "claude": true, "events": true,
		"webhook": map[string]any{"enabled": true, "url": hookSrv.URL}, "reminders": map[string]any{"enabled": false}}, 200)
	hook.useSecret(t, hubtest.Str(res["secret"]))

	junior.Post("/api/console/bundles", map[string]any{"name": "deploy", "title": "Deploy", "kind": "skill", "content": "1. build", "reason": "we keep asking"}, 200)
	junior.Post("/api/console/bundles", map[string]any{"name": "Bad Name", "kind": "rules", "content": "x"}, 400)
	junior.Post("/api/console/bundles", map[string]any{"name": "x", "kind": "other", "content": "x"}, 400)
	junior.Post("/api/console/bundles/deploy/publish/begin", map[string]any{"min_role": "junior", "classification": "internal", "content": "1. build"}, 403)
	waitFor(func() bool { return hook.count() == 1 })

	pull := func(d *hubtest.Device) (int, []hub.DeviceBundle) {
		var out struct {
			Version int
			Bundles []hub.DeviceBundle
		}
		_ = json.Unmarshal(d.Call(http.MethodGet, "/device/v1/context", nil, 200), &out)
		return out.Version, out.Bundles
	}
	jd, sd := e.Enroll(junior), e.Enroll(senior)
	if _, got := pull(jd); len(got) != 0 {
		t.Fatalf("pending bundles reach nobody: %+v", got)
	}
	edit := map[string]any{"title": "Deploy to EC2", "min_role": "senior", "classification": "internal",
		"content": "1. build\n2. copy", "agents": []string{"claude-code", "bogus"}}
	admin.PublishBundle("deploy", edit, 200)
	waitFor(func() bool { return hook.count() == 2 })
	if v, got := pull(jd); len(got) != 0 || v == 0 {
		t.Fatalf("juniors do not get a seniors' bundle: %+v", got)
	}
	v, got := pull(sd)
	var f hub.SignedBundleForm
	if len(got) == 1 {
		_ = json.Unmarshal(got[0].Signed, &f)
	}
	if len(got) != 1 || f.Content != "1. build\n2. copy" || f.Revision != 1 || strings.Join(f.Agents, ",") != "claude-code" ||
		got[0].Signer != "ad" || got[0].Assertion == nil || f.Hub != e.Public {
		t.Fatalf("seniors get the admin-signed form: %+v %+v", got, f)
	}
	sd.Call(http.MethodGet, "/device/v1/context?known="+strconv.Itoa(v), nil, 204)
	// A double click needs no signature and tells nobody.
	edit["agents"] = []string{"claude-code"}
	if r := admin.PublishBundle("deploy", edit, 200); string(r["unchanged"]) != "true" {
		t.Fatalf("an unchanged publish needs no signature: %v", r)
	}
	sd.Call(http.MethodGet, "/device/v1/context?known="+strconv.Itoa(v), nil, 204)
	// Removing it withdraws it from every device.
	admin.Post("/api/console/bundles/deploy/remove", map[string]any{}, 200)
	if _, got := pull(sd); len(got) != 0 {
		t.Fatalf("removed bundles reach nobody: %+v", got)
	}
	if hook.events[1]["type"] != "context.added" {
		t.Fatalf("events: %v", hook.events)
	}
}

// Knowledge is listed to everyone, but its content only reaches its
// audience (and its author); the catalog shows a non-admin only their tools.
func TestKnowledgeAndCatalogVisibility(t *testing.T) {
	e := hubtest.NewEnv(t)
	admin := e.Person("ad", "admin")
	junior := e.Person("jo", "junior")
	admin.Post("/api/console/bundles", map[string]any{"name": "infra", "title": "Infra", "kind": "rules", "content": "Prod VPC is 10.0.0.0/16."}, 200)
	admin.PublishBundle("infra", map[string]any{"title": "Infra", "min_role": "staff", "classification": "confidential", "content": "Prod VPC is 10.0.0.0/16."}, 200)
	res := junior.Do(http.MethodGet, "/api/console/bundles", nil, true, 200)
	if strings.Contains(string(res["bundles"]), "10.0.0.0") || !strings.Contains(string(res["bundles"]), `"Infra"`) {
		t.Fatalf("juniors see the title, never the content: %s", res["bundles"])
	}
	if res := admin.Do(http.MethodGet, "/api/console/bundles", nil, true, 200); !strings.Contains(string(res["bundles"]), "10.0.0.0") {
		t.Fatal("admins see the content")
	}
	admin.Post("/api/console/catalog", map[string]any{"name": "jira", "command": "jira-mcp"}, 200)
	admin.Post("/api/console/catalog/jira/approve", map[string]any{"access": map[string]any{"junior": []string{"get_*"}, "staff": []string{"*"}}}, 200)
	cat := junior.Do(http.MethodGet, "/api/console/catalog", nil, true, 200)
	if strings.Contains(string(cat["servers"]), `"staff"`) || !strings.Contains(string(cat["servers"]), `"my_tools":["get_*"]`) {
		t.Fatalf("a junior sees only their own tools, not the access map: %s", cat["servers"])
	}
}
