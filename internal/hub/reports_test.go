package hub_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/stats"
)

// Devices' daily counts sum into the team report per repository; the
// weekly summary goes to admins once, on Monday.
func TestReports(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	admin := e.Person("ad", "admin")
	access, _ := connect(t, e, admin)
	news, newsSrv := newReceiver(t, true)
	rpc(t, e, access, "events/subscribe", map[string]any{"name": "owlid.notice", "arguments": map[string]any{},
		"delivery": map[string]any{"mode": "webhook", "url": newsSrv.URL, "secret": news.secret}})
	admin.Post("/api/console/notifications", map[string]any{"events": true}, 200)
	today := time.Now().UTC()
	day := today.Format("2006-01-02")
	monday := time.Date(today.Year(), today.Month(), today.Day(), 16, 0, 0, 0, time.UTC) // the next Monday, 16:00 UTC
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, 1)
	}
	a, b := e.Enroll(e.Person("jo", "junior")), e.Enroll(e.Person("kim", "senior"))
	a.Call(http.MethodPost, "/device/v1/usage", map[string]any{"days": []stats.RepoDay{
		{Day: day, Repo: "github.com/acme/api", Total: 100, Auto: 80, Lead: 10, Human: 5, Denied: 5, NearMiss: 2},
		{Day: day, Repo: "github.com/acme/web", Total: 50, Auto: 45, Human: 5}}}, 200)
	b.Call(http.MethodPost, "/device/v1/usage", map[string]any{"days": []stats.RepoDay{
		{Day: day, Repo: "github.com/acme/api", Total: 20, Auto: 10, Human: 10}}}, 200)
	// Re-sending a day replaces it (the device recounts every hour).
	b.Call(http.MethodPost, "/device/v1/usage", map[string]any{"days": []stats.RepoDay{
		{Day: day, Repo: "github.com/acme/api", Total: 20, Auto: 10, Human: 10}}}, 200)

	var out struct{ Report hub.Report }
	_ = json.Unmarshal([]byte(get(t, admin, "/api/console/reports?days=7", 200)), &out)
	r := out.Report
	if r.Totals.Total != 170 || len(r.Repos) != 2 || r.Repos[0].Name != "github.com/acme/api" || r.Repos[0].Total != 120 || r.Repos[0].NearMiss != 2 {
		t.Fatalf("report: %+v", r)
	}
	if got := r.Repos[0].Autonomy; got < 0.869 || got > 0.870 { // (90+10)/(120-5)
		t.Fatalf("autonomy %v", got)
	}

	e.Store.SetNow(monday)
	e.Hub.WeeklyReport(context.Background())
	e.Hub.WeeklyReport(context.Background()) // once per week
	e.Store.SetNow(time.Now())
	waitFor(func() bool { return news.count() == 1 })
	time.Sleep(100 * time.Millisecond)
	if news.count() != 1 {
		t.Fatalf("weekly report sent %d times", news.count())
	}
	if d, _ := news.events[0]["data"].(map[string]any); !strings.Contains(d["text"].(string), "170 agent actions") || !strings.Contains(d["text"].(string), "acme/api (2)") {
		t.Fatalf("weekly text: %v", d)
	}

	// Reports off: devices' counts are not stored.
	admin.Post("/api/console/reports", map[string]any{"enabled": false}, 200)
	if got := string(a.Call(http.MethodGet, "/device/v1/settings", nil, 200)); !strings.Contains(got, `"reports":false`) {
		t.Fatalf("settings: %s", got)
	}
}
