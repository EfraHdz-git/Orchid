package hub_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

func TestSignedHubExport(t *testing.T) {
	e := hubtest.NewEnv(t)
	admin := e.Person("ad", "admin")
	dev := e.Enroll(e.Person("jo", "junior"))
	dev.EscalateTier("ex-1", event.TierHigh, "@staff")
	dev.EscalateTier("ex-2", event.TierMedium, "@senior")
	body := admin.Get("/api/console/export?days=30", 200)
	sum, err := hub.VerifyHubExport(strings.NewReader(body), e.KeyB64)
	if err != nil || sum.Requests != 2 {
		t.Fatalf("verify: %+v %v", sum, err)
	}
	if _, err := hub.VerifyHubExport(strings.NewReader(strings.Replace(body, "ex-2", "ex-9", 1)), ""); err == nil {
		t.Fatal("an edited export verified")
	}
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if _, err := hub.VerifyHubExport(strings.NewReader(strings.Join(lines[:len(lines)-1], "\n")), ""); err == nil {
		t.Fatal("a cut export verified")
	}
	if _, err := hub.VerifyHubExport(strings.NewReader(body), "c29tZW90aGVya2V5"); err == nil {
		t.Fatal("another hub's key accepted")
	}
	e.Person("dev", "senior").Get("/api/console/export", http.StatusForbidden)
}
