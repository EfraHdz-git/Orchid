package hub_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// Requests go to the company's OpenTelemetry collector as OTLP log records,
// with its auth header; the header value is never shown back.
func TestOTelExport(t *testing.T) {
	var mu sync.Mutex
	var got []string
	var auth string
	col := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got, auth = append(got, string(b)), r.Header.Get("Authorization")
		mu.Unlock()
	}))
	t.Cleanup(col.Close)
	e := hubtest.NewEnv(t)
	admin := e.Person("ad", "admin")
	admin.Post("/api/console/otel", map[string]any{"enabled": true, "endpoint": "ftp://x"}, http.StatusBadRequest)
	admin.Post("/api/console/otel", map[string]any{"enabled": true, "endpoint": col.URL + "/v1/logs", "headers": map[string]string{"Authorization": "Bearer k"}}, 200)
	if s := admin.Get("/api/console/otel", 200); strings.Contains(s, "Bearer k") {
		t.Fatalf("header value shown: %s", s)
	}
	e.Enroll(e.Person("jo", "junior")).EscalateTier("ot-1", event.TierHigh, "@staff")
	waitFor(func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 1 })
	mu.Lock()
	defer mu.Unlock()
	var p struct {
		ResourceLogs []struct {
			ScopeLogs []struct {
				LogRecords []struct {
					SeverityText string
					Body         struct{ StringValue string }
				}
			}
		}
	}
	_ = json.Unmarshal([]byte(got[0]), &p)
	rec := p.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	if auth != "Bearer k" || rec.SeverityText != "HIGH" || !strings.Contains(rec.Body.StringValue, "git push --force") || !strings.Contains(got[0], "owlid.request.raised") {
		t.Fatalf("otlp: %s (auth %q)", got[0], auth)
	}
}
