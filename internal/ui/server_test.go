package ui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

type fakeBackend struct {
	resolved []string
	mode     config.Mode
	hubURL   string
}

func (f *fakeBackend) Status() *ipc.Status {
	return &ipc.Status{Version: "test", Mode: "desk", Setting: f.mode, HubURL: f.hubURL}
}
func (f *fakeBackend) OpenApprovals() []approval.Request {
	return []approval.Request{
		{ID: "r1", ToolCall: event.ToolCall{Tool: "Bash", Normalized: event.Normalized{Command: "git push --force"}}},
		{ID: "r2", Hit: policy.Hit{Approvers: []string{"@staff"}}},
	}
}
func (f *fakeBackend) Resolve(id string, ok bool, by string, s event.Surface) error {
	if id != "r1" {
		return errors.New("no open request with that id")
	}
	f.resolved = append(f.resolved, id+":"+map[bool]string{true: "approve", false: "deny"}[ok]+":"+by+":"+string(s))
	return nil
}
func (f *fakeBackend) SetMode(m config.Mode) error {
	if !m.Valid() {
		return errors.New("bad mode")
	}
	f.mode = m
	return nil
}
func (f *fakeBackend) User() string { return "dev" }

func (f *fakeBackend) DismissSignal(id string) bool { return id == "loop:x" }

func newServer(t *testing.T) (*Server, *fakeBackend) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(paths.EnvHome, dir) // never read the real user's profile or policy
	key, _ := audit.LoadOrCreateKey(filepath.Join(dir, "k"))
	store, err := audit.Open(filepath.Join(dir, "a.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for i, cmd := range []string{"ls", "cat .env"} {
		_, _ = store.Append(context.Background(), audit.Entry{Time: time.Unix(int64(1000+i), 0),
			ToolCall: event.ToolCall{Agent: event.AgentCodex, SessionID: "s1", Tool: "Bash", Normalized: event.Normalized{Command: cmd}},
			Decision: event.Decision{Outcome: []event.Outcome{event.OutcomeAllow, event.OutcomeDeny}[i]}})
	}
	b := &fakeBackend{mode: config.ModeAuto}
	s, err := New(b, store, dir, 7781, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s, b
}

func do(s *Server, method, path, body string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:7781"
	r.Header.Set("Authorization", "Bearer "+s.token)
	if mutate != nil {
		mutate(r)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestGuards(t *testing.T) {
	s, _ := newServer(t)
	cases := map[string]struct {
		mutate func(*http.Request)
		code   int
	}{
		"no token":          {func(r *http.Request) { r.Header.Del("Authorization") }, http.StatusUnauthorized},
		"wrong token":       {func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }, http.StatusUnauthorized},
		"dns rebinding":     {func(r *http.Request) { r.Host = "evil.example:7781" }, http.StatusForbidden},
		"cross-site":        {func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, http.StatusForbidden},
		"same origin ok":    {func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:7781") }, http.StatusOK},
		"localhost name ok": {func(r *http.Request) { r.Host = "localhost:7781" }, http.StatusOK},
	}
	for name, c := range cases {
		if w := do(s, "GET", "/api/status", "", c.mutate); w.Code != c.code {
			t.Errorf("%s: code %d, want %d", name, w.Code, c.code)
		}
	}
	if w := do(s, "POST", "/api/approvals/r1/approve", "", func(r *http.Request) { r.Header.Del("Authorization") }); w.Code != http.StatusUnauthorized {
		t.Fatalf("approve without token: %d", w.Code)
	}
}

func TestStaticAndHeaders(t *testing.T) {
	s, _ := newServer(t)
	w := do(s, "GET", "/", "", func(r *http.Request) { r.Header.Del("Authorization") })
	if w.Code != 200 || !strings.Contains(w.Body.String(), "app.js") {
		t.Fatalf("index: %d", w.Code)
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("CSP: %q", csp)
	}
	if !strings.Contains(s.URL(), "#token="+s.token) || !strings.HasPrefix(s.URL(), "http://127.0.0.1:7781/") {
		t.Fatalf("URL: %s", s.URL())
	}
}

func TestAPI(t *testing.T) {
	s, b := newServer(t)
	if w := do(s, "POST", "/api/approvals/r1/approve", "", nil); w.Code != 200 || b.resolved[0] != "r1:approve:local-ui:dev:local-ui" {
		t.Fatalf("approve: %d %v", w.Code, b.resolved)
	}
	if w := do(s, "POST", "/api/approvals/zzz/deny", "", nil); w.Code != http.StatusConflict {
		t.Fatalf("unknown id: %d", w.Code)
	}
	if w := do(s, "POST", "/api/approvals/r1/maybe", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("bad action: %d", w.Code)
	}
	if w := do(s, "POST", "/api/mode", `{"mode":"away"}`, nil); w.Code != 200 || b.mode != config.ModeAway {
		t.Fatalf("mode: %d %s", w.Code, b.mode)
	}

	var rows []row
	_ = json.Unmarshal(do(s, "GET", "/api/audit", "", nil).Body.Bytes(), &rows)
	if len(rows) != 2 || rows[0].Target != "cat .env" || rows[0].Decision.Outcome != event.OutcomeDeny {
		t.Fatalf("audit rows (newest first): %+v", rows)
	}
	var ver map[string]any
	_ = json.Unmarshal(do(s, "GET", "/api/audit/verify", "", nil).Body.Bytes(), &ver)
	if ver["valid"] != true || ver["entries"].(float64) != 2 {
		t.Fatalf("verify: %v", ver)
	}
	var sess []sessionView
	_ = json.Unmarshal(do(s, "GET", "/api/sessions", "", nil).Body.Bytes(), &sess)
	if len(sess) != 1 || sess[0].Total != 2 || sess[0].Counts["deny"] != 1 {
		t.Fatalf("sessions: %+v", sess)
	}

	var pt struct {
		Verdict struct {
			Decision string `json:"decision"`
			RuleID   string `json:"rule_id"`
		} `json:"verdict"`
	}
	w := do(s, "POST", "/api/policy/test", `{"command":"Remove-Item -Recurse build","shell":"powershell","cwd":"`+filepath.ToSlash(t.TempDir())+`"}`, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &pt)
	if w.Code != 200 || pt.Verdict.RuleID != "fs.rm_recursive" {
		t.Fatalf("policy test: %d %s", w.Code, w.Body.String())
	}
	if w := do(s, "POST", "/api/policy/test", `{}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("empty policy test: %d", w.Code)
	}
}

func TestDismissSignal(t *testing.T) {
	s, _ := newServer(t)
	if w := do(s, "POST", "/api/attention/dismiss", `{"id":"loop:x"}`, nil); w.Code != 200 {
		t.Fatalf("dismiss: %d %s", w.Code, w.Body)
	}
	if w := do(s, "POST", "/api/attention/dismiss", `{"id":"nope"}`, nil); w.Code != 404 {
		t.Fatalf("unknown: %d", w.Code)
	}
	if w := do(s, "POST", "/api/attention/dismiss", `not json`, nil); w.Code != 400 {
		t.Fatalf("bad body: %d", w.Code)
	}
}

func TestWalkupQR(t *testing.T) {
	s, b := newServer(t)
	if w := do(s, "GET", "/api/approvals/r2/walkup", "", nil); w.Code != 409 {
		t.Fatalf("not linked to a hub: %d", w.Code)
	}
	b.hubURL = "https://hub.example"
	w := do(s, "GET", "/api/approvals/r2/walkup", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"url":"https://hub.example/r/r2"`) || !strings.Contains(w.Body.String(), `"rows":["`) {
		t.Fatalf("routed request: %d %s", w.Code, w.Body)
	}
	if w := do(s, "GET", "/api/approvals/r1/walkup", "", nil); w.Code != 409 {
		t.Fatalf("a request without approvers has no walk-up override: %d", w.Code)
	}
	if w := do(s, "GET", "/api/approvals/nope/walkup", "", nil); w.Code != 404 {
		t.Fatalf("unknown: %d", w.Code)
	}
}
