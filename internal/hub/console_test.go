package hub_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

func get(t *testing.T, p *hubtest.Person, path string, want int) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, p.E.Srv.URL+path, nil)
	res, err := p.C.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var v any
	_ = json.NewDecoder(res.Body).Decode(&v)
	b, _ := json.Marshal(v)
	if res.StatusCode != want {
		t.Fatalf("GET %s: %d %s", path, res.StatusCode, b)
	}
	return string(b)
}

func TestConsoleVisibilityAndPeople(t *testing.T) {
	e := hubtest.NewEnv(t)
	ada := e.Person("ada", "admin")
	jo := e.Person("jo", "junior")
	sam := e.Person("sam", "staff")
	kim := e.Person("kim", "junior")
	devJo, devKim := e.Enroll(jo), e.Enroll(kim)
	devJo.EscalateTier("jo-1", event.TierHigh, "@staff")
	devKim.EscalateTier("kim-1", event.TierMedium, "@senior")

	if got := get(t, ada, "/api/console/requests", 200); !strings.Contains(got, "jo-1") || !strings.Contains(got, "kim-1") {
		t.Fatalf("admins see the whole team: %s", got)
	}
	if got := get(t, jo, "/api/console/requests", 200); !strings.Contains(got, "jo-1") || strings.Contains(got, "kim-1") {
		t.Fatalf("a junior sees only their own: %s", got)
	}
	if got := get(t, sam, "/api/console/requests", 200); !strings.Contains(got, "jo-1") || !strings.Contains(got, "kim-1") {
		t.Fatalf("staff see what they may decide: %s", got)
	}
	if got := get(t, jo, "/api/console/devices", 200); strings.Count(got, `"id"`) != 1 {
		t.Fatalf("a junior sees only their own device: %s", got)
	}
	if got := get(t, ada, "/api/console/overview", 200); !strings.Contains(got, `"open_by_tier"`) || !strings.Contains(got, `"roster"`) {
		t.Fatalf("overview: %s", got)
	}
	if got := get(t, jo, "/api/console/policy", 200); !strings.Contains(got, "git.force_push") || !strings.Contains(got, "@staff") {
		t.Fatalf("policy: %s", got)
	}

	// People management is admin-only, with lockout guards.
	jo.Post("/api/console/people", map[string]string{"name": "x", "role": "junior"}, http.StatusForbidden)
	jo.Post("/api/console/people/kim/role", map[string]string{"role": "admin"}, http.StatusForbidden)
	ada.Post("/api/console/people/ada/role", map[string]string{"role": "staff"}, http.StatusBadRequest) // own role
	added := ada.Post("/api/console/people", map[string]string{"name": "lee", "role": "senior", "phone": "+52 1 55 1234 5678"}, 200)
	if !strings.Contains(hubtest.Str(added["invite"]), "/invite/") {
		t.Fatalf("invite: %v", added)
	}
	ada.Post("/api/console/people", map[string]string{"name": "lee", "role": "senior"}, http.StatusConflict)
	ada.Post("/api/console/people", map[string]string{"name": "Bad Name!", "role": "senior"}, http.StatusBadRequest)
	ada.Post("/api/console/people/kim/role", map[string]string{"role": "senior"}, 200)
	ada.Post("/api/console/people/sam/role", map[string]string{"role": "admin"}, 200)
	sam.Post("/api/console/people/ada/role", map[string]string{"role": "staff"}, 200) // two admins: allowed
	ada.Post("/api/console/people/sam/role", map[string]string{"role": "staff"}, http.StatusForbidden)
	sam.Post("/api/console/people/sam/role", map[string]string{"role": "staff"}, http.StatusBadRequest)
	if got := get(t, ada, "/api/console/people", 200); !strings.Contains(got, `"phone":"`) || strings.Contains(got, "5215512345678") {
		t.Fatalf("phones are masked: %s", got)
	}
}

func TestConsoleServed(t *testing.T) {
	e := hubtest.NewEnv(t)
	anon := &hubtest.Person{E: e, C: e.Srv.Client()}
	for _, path := range []string{"/console/", "/console/team"} {
		res, err := anon.C.Get(e.Srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "text/html") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self'") {
			t.Fatalf("%s: %d %s", path, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
	// The console's data needs a passkey session.
	get(t, anon, "/api/console/overview", http.StatusUnauthorized)
}

// The console tells each viewer whether they may decide an open request,
// and who can when they cannot (no dead "Open to decide" buttons).
func TestConsoleCanDecide(t *testing.T) {
	e := hubtest.NewEnv(t)
	ada := e.Person("ada", "admin")
	jo := e.Person("jo", "junior")
	sam := e.Person("sam", "staff")
	dev := e.Enroll(jo)
	dev.EscalateTier("own-1", event.TierMedium)           // asked of jo while away
	dev.EscalateTier("own-2", event.TierCritical)         // an old daemon sent it without approvers
	dev.EscalateTier("staff-1", event.TierHigh, "@staff") // routed to staff
	view := func(p *hubtest.Person, id string) (bool, string) {
		var rows []struct {
			ID        string `json:"id"`
			CanDecide bool   `json:"can_decide"`
			Why       string `json:"why"`
		}
		_ = json.Unmarshal([]byte(get(t, p, "/api/console/requests", 200)), &rows)
		for _, r := range rows {
			if r.ID == id {
				return r.CanDecide, r.Why
			}
		}
		t.Fatalf("%s not visible", id)
		return false, ""
	}
	if ok, _ := view(jo, "own-1"); !ok {
		t.Fatal("the owner decides their own away request")
	}
	if ok, why := view(ada, "own-1"); ok || !strings.HasPrefix(why, "Only ") {
		t.Fatalf("an admin cannot decide another person's own request: %v %q", ok, why)
	}
	if ok, why := view(jo, "own-2"); ok || !strings.Contains(why, "@staff") {
		t.Fatalf("a junior never decides their own critical request, even unrouted: %v %q", ok, why)
	}
	jo.Post("/api/requests/own-2/decide/begin", map[string]string{"action": "approve"}, http.StatusForbidden)
	if ok, _ := view(sam, "staff-1"); !ok {
		t.Fatal("staff decide what is routed to them")
	}
	if ok, why := view(jo, "staff-1"); ok || why == "" {
		t.Fatalf("a requester cannot approve their own routed request: %v %q", ok, why)
	}
}
