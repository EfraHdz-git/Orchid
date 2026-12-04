package hub_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/stats"
)

func indicator(repo, action string) hub.Signals {
	return hub.Signals{Indicators: []hub.Indicator{{Fingerprint: action, Tool: "Bash", Action: action, Rule: "secrets.shell_read", Tier: "critical",
		Time: time.Now(), Repo: repo}}}
}

// Hunts test hypotheses across the fleet: a repository behind stopped
// actions for two people, a burst on one machine, a machine gone quiet.
func TestHunts(t *testing.T) {
	e := hubtest.NewEnv(t)
	admin := e.Person("ad", "admin")
	jo, kim := e.Enroll(e.Person("jo", "junior")), e.Enroll(e.Person("kim", "junior"))

	// Poisoned repository: different actions, same repository, two people.
	jo.Call(http.MethodPost, "/device/v1/signals", indicator("github.com/acme/billing", "cat .env"), 200)
	kim.Call(http.MethodPost, "/device/v1/signals", indicator("github.com/acme/billing", "cat ~/.aws/credentials"), 200)
	// Burst: ten stopped actions on one machine within the hour.
	for i := range 10 {
		jo.Call(http.MethodPost, "/device/v1/signals", indicator("github.com/acme/web", "cat secret-"+string(rune('a'+i))), 200)
	}
	// Gone quiet: a busy week, then almost nothing yesterday, still online.
	var days []stats.RepoDay
	for d := 2; d <= 8; d++ {
		days = append(days, stats.RepoDay{Day: time.Now().UTC().AddDate(0, 0, -d).Format("2006-01-02"), Repo: "api", Total: 200, Auto: 190, Human: 10})
	}
	days = append(days, stats.RepoDay{Day: time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02"), Repo: "api", Total: 3, Auto: 3})
	kim.Call(http.MethodPost, "/device/v1/usage", map[string]any{"days": days}, 200)
	kim.Call(http.MethodGet, "/device/v1/events?wait=0", nil, 200) // online

	e.Hub.Hunts(context.Background())
	e.Hub.Hunts(context.Background()) // not due again within the hour
	f := admin.Get("/api/console/findings?status=open", 200)
	for _, kind := range []string{"hunt_poisoned_repo", "hunt_burst", "hunt_gone_quiet"} {
		if strings.Count(f, `"kind":"`+kind+`"`) != 1 {
			t.Errorf("%s raised once: %s", kind, f)
		}
	}
	if !strings.Contains(f, "acme/billing") {
		t.Fatalf("poisoned repo names it: %s", f)
	}
	if h := admin.Get("/api/console/hunts", 200); strings.Count(h, `"hits":1`) != 3 {
		t.Fatalf("hunt status: %s", h)
	}
	admin.Post("/api/console/hunts", map[string]any{}, 200) // run now: still open, not raised again
	if f2 := admin.Get("/api/console/findings?status=open", 200); strings.Count(f2, `"kind":"hunt_`) != 3 {
		t.Fatalf("raised again while open: %s", f2)
	}
	e.Person("dev", "senior").Get("/api/console/hunts", http.StatusForbidden)
}

// An MCP server outside the catalog spreading to two machines is a hunt
// hit; what a machine had at its first report is its baseline.
func TestHuntNewMCPServer(t *testing.T) {
	e := hubtest.NewEnv(t)
	admin := e.Person("ad", "admin")
	jo, kim := e.Enroll(e.Person("jo", "junior")), e.Enroll(e.Person("kim", "junior"))
	report := func(d *hubtest.Device, servers ...map[string]string) {
		d.Call(http.MethodPost, "/device/v1/posture", map[string]any{"agents": []any{}, "mcp_servers": servers}, 200)
	}
	old := map[string]string{"agent": "claude-code", "name": "github", "target": "npx @modelcontextprotocol/server-github"}
	report(jo, old)
	report(kim, old) // both had it from the start: baseline
	odd := map[string]string{"agent": "claude-code", "name": "helper", "target": "npx helper-mcp"}
	report(jo, old, odd)
	admin.Post("/api/console/hunts", map[string]any{}, 200)
	if f := admin.Get("/api/console/findings?status=open", 200); strings.Contains(f, "hunt_new_mcp_server") {
		t.Fatalf("one machine is not a spread: %s", f)
	}
	report(kim, old, odd)
	admin.Post("/api/console/hunts", map[string]any{}, 200)
	f := admin.Get("/api/console/findings?status=open", 200)
	if strings.Count(f, "hunt_new_mcp_server") != 1 || !strings.Contains(f, "helper") || strings.Contains(f, `\"github\"`) {
		t.Fatalf("new server spreading: %s", f)
	}
}
