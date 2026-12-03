package hub_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/posture"
)

// Posture drift and unsupervised sessions become findings, raised once
// while they last; an agent hooked again closes its finding.
func TestPostureFindings(t *testing.T) {
	e := hubtest.NewEnv(t)
	admin := e.Person("ad", "admin")
	dev := e.Enroll(e.Person("jo", "junior"))
	unhooked := posture.Report{Version: "dev", Profile: "junior", Agents: []posture.Agent{
		{Name: "claude-code", Installed: true, Hooked: true}, {Name: "codex", Installed: true, Detail: "not hooked in"}},
		Unsupervised: []posture.Session{{Agent: "claude-code", ID: "sess-9", Project: "C--work-api", LastTool: time.Now().Add(-4 * time.Minute)}}}
	dev.Call(http.MethodPost, "/device/v1/posture", unhooked, 200)
	dev.Call(http.MethodPost, "/device/v1/posture", unhooked, 200) // still the same drift: not raised again
	f := admin.Get("/api/console/findings?status=open", 200)
	if strings.Count(f, `"kind":"unhooked_agent"`) != 1 || strings.Count(f, `"kind":"unsupervised_session"`) != 1 || !strings.Contains(f, "Codex is installed") {
		t.Fatalf("findings: %s", f)
	}
	if d := admin.Get("/api/console/devices", 200); !strings.Contains(d, `"posture":{`) || !strings.Contains(d, `"name":"codex"`) {
		t.Fatalf("devices show posture: %s", d)
	}
	unhooked.Agents[1].Hooked, unhooked.Unsupervised = true, nil
	dev.Call(http.MethodPost, "/device/v1/posture", unhooked, 200)
	if f := admin.Get("/api/console/findings?status=open", 200); strings.Contains(f, "unhooked_agent") {
		t.Fatalf("hooked again: finding closed: %s", f)
	}
}
