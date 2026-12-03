package hubtest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

// Env is a hub on a TLS test server (Secure, __Host- cookies need https).
type Env struct {
	T      *testing.T
	Srv    *httptest.Server
	Public string // the hub's public origin; passkeys need a domain, not an IP
	Store  *hub.Store
	Hub    *hub.Server
	HubKey ed25519.PublicKey
	KeyB64 string
}

// NewEnv starts a hub with a fresh data directory.
func NewEnv(t *testing.T) *Env { return NewEnvWith(t, nil) }

// NewEnvWith starts a hub whose config is adjusted by tweak.
func NewEnvWith(t *testing.T, tweak func(*hub.Config)) *Env {
	t.Helper()
	dir := t.TempDir()
	store, err := hub.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	signer, err := hub.LoadOrCreateSigner(filepath.Join(dir, "hub.key"))
	if err != nil {
		t.Fatal(err)
	}
	e := &Env{T: t, Store: store, KeyB64: signer.Public()}
	var s *hub.Server
	e.Srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.Handler().ServeHTTP(w, r) }))
	t.Cleanup(e.Srv.Close)
	e.Public = strings.Replace(e.Srv.URL, "127.0.0.1", "localhost", 1)
	cfg := &hub.Config{URL: e.Public}
	if tweak != nil {
		tweak(cfg)
	}
	s, err = hub.New(cfg, store, signer, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	e.Hub = s
	e.HubKey, _ = base64.StdEncoding.DecodeString(signer.Public())
	return e
}

// Person is a browser with a cookie jar and a registered passkey.
type Person struct {
	E    *Env
	C    *http.Client
	Auth *Authenticator
	Name string
}

// Person adds someone with role and registers their passkey via the API.
func (e *Env) Person(name, role string) *Person { return e.PersonWithPhone(name, role, "") }

// PersonWithPhone is Person with a WhatsApp number.
func (e *Env) PersonWithPhone(name, role, phone string) *Person {
	e.T.Helper()
	return e.PersonIn(name, role, phone, nil)
}

// PersonIn is PersonWithPhone with extra groups (e.g. "security").
func (e *Env) PersonIn(name, role, phone string, groups []string) *Person {
	e.T.Helper()
	_, invite, err := e.Store.AddUser(context.Background(), name, "", role, phone, groups, time.Hour)
	if err != nil {
		e.T.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(e.Public)
	p := &Person{E: e, C: &http.Client{Transport: e.Srv.Client().Transport, Jar: jar}, Auth: New(u.Hostname(), e.Public), Name: name}
	begin := p.Post("/api/register/begin", map[string]string{"invite": invite}, 200)
	cred, err := p.Auth.Create(begin["options"])
	if err != nil {
		e.T.Fatal(err)
	}
	p.PostRaw("/api/register/finish?ceremony="+Str(begin["ceremony"])+"&invite="+invite, cred, 200)
	return p
}

// Str decodes a JSON string value.
func Str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// Do sends a request; origin adds the same-origin header a browser sends.
func (p *Person) Do(method, path string, body []byte, origin bool, want int) map[string]json.RawMessage {
	p.E.T.Helper()
	req, _ := http.NewRequest(method, p.E.Srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin {
		req.Header.Set("Origin", p.E.Public)
	}
	res, err := p.C.Do(req)
	if err != nil {
		p.E.T.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		p.E.T.Fatalf("%s %s: got %d want %d: %s", method, path, res.StatusCode, want, data)
	}
	out := map[string]json.RawMessage{}
	_ = json.Unmarshal(data, &out)
	return out
}

// Post sends JSON.
func (p *Person) Post(path string, v any, want int) map[string]json.RawMessage {
	data, _ := json.Marshal(v)
	return p.Do(http.MethodPost, path, data, true, want)
}

// PostRaw sends a raw JSON body.
func (p *Person) PostRaw(path string, data []byte, want int) map[string]json.RawMessage {
	return p.Do(http.MethodPost, path, data, true, want)
}

// Decide runs the full passkey confirmation of a decision; want is the
// status of the begin step (the finish step must then succeed).
func (p *Person) Decide(id, action string, want int) {
	p.E.T.Helper()
	begin := p.Post("/api/requests/"+id+"/decide/begin", map[string]string{"action": action}, want)
	if want != 200 {
		return
	}
	assertion, err := p.Auth.Get(begin["options"])
	if err != nil {
		p.E.T.Fatal(err)
	}
	p.PostRaw("/api/requests/"+id+"/decide/finish?ceremony="+Str(begin["ceremony"])+"&action="+action, assertion, 200)
}

// WaitForOpen polls p's inbox until request id appears.
func (p *Person) WaitForOpen(id string) {
	p.E.T.Helper()
	for range 200 {
		if strings.Contains(string(p.Do(http.MethodGet, "/api/inbox", nil, false, 200)["open"]), id) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	p.E.T.Fatalf("request %s never reached %s's inbox", id, p.Name)
}

// Device is a daemon enrolled by its owner.
type Device struct {
	E     *Env
	Token string
	ID    string
	User  string
}

// Enroll runs the device-code flow, confirmed by owner.
func (e *Env) Enroll(owner *Person) *Device {
	e.T.Helper()
	anon := &Person{E: e, C: e.Srv.Client()}
	dc := anon.Do(http.MethodPost, "/device/v1/code", []byte(`{"name":"laptop-1"}`), false, 200)
	body := []byte(`{"device_code":"` + Str(dc["device_code"]) + `"}`)
	anon.Do(http.MethodPost, "/device/v1/token", body, false, http.StatusPreconditionRequired)
	owner.Post("/api/device-codes/"+Str(dc["user_code"]), map[string]bool{"approve": true}, 200)
	tok := anon.Do(http.MethodPost, "/device/v1/token", body, false, 200)
	if Str(tok["hub_key"]) != e.KeyB64 {
		e.T.Fatal("hub key mismatch")
	}
	anon.Do(http.MethodPost, "/device/v1/token", body, false, 400) // single use
	return &Device{E: e, Token: Str(tok["token"]), ID: Str(tok["device_id"]), User: Str(tok["user"])}
}

// Call is an authenticated daemon request.
func (d *Device) Call(method, path string, body any, want int) []byte {
	d.E.T.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, d.E.Srv.URL+path, bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+d.Token)
	res, err := d.E.Srv.Client().Do(req)
	if err != nil {
		d.E.T.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		d.E.T.Fatalf("%s %s: got %d want %d: %s", method, path, res.StatusCode, want, out)
	}
	return out
}

// Escalate sends a force-push request (high risk) routed to approvers.
func (d *Device) Escalate(id string, approvers ...string) {
	d.EscalateTier(id, event.TierHigh, approvers...)
}

// EscalateTier sends a request at a given risk tier.
func (d *Device) EscalateTier(id string, tier event.Tier, approvers ...string) {
	d.Call(http.MethodPost, "/device/v1/requests", ForcePush(id, tier, approvers...), 200)
}

// ForcePush is the request Escalate sends (tests rebuild it to verify).
func ForcePush(id string, tier event.Tier, approvers ...string) approval.Request {
	return approval.Request{ID: id, Created: time.Now(),
		ToolCall: event.ToolCall{ID: id, Agent: event.AgentClaudeCode, Tool: "Bash", Kind: event.KindShell, Cwd: "/repo",
			Normalized: event.Normalized{Command: "git push --force origin main"}},
		Hit: policy.Hit{RuleID: "git.force_push", Tier: tier, Message: "Force-pushing rewrites shared history.", Approvers: approvers}}
}

// SignAs makes p's passkey sign an arbitrary challenge (to simulate a
// forged roster or approval), returning the assertion in transport form.
func (p *Person) SignAs(challenge []byte) hub.Assertion {
	p.E.T.Helper()
	opts, _ := json.Marshal(map[string]any{"publicKey": map[string]string{"challenge": base64.RawURLEncoding.EncodeToString(challenge)}})
	raw, err := p.Auth.Get(opts)
	if err != nil {
		p.E.T.Fatal(err)
	}
	a, err := hub.AssertionFromBrowser(raw)
	if err != nil {
		p.E.T.Fatal(err)
	}
	return a
}

// Decisions fetches undelivered decisions without waiting.
func (d *Device) Decisions() []hub.Decision {
	var out struct {
		Decisions []hub.Decision `json:"decisions"`
	}
	_ = json.Unmarshal(d.Call(http.MethodGet, "/device/v1/events?wait=0", nil, 200), &out)
	return out.Decisions
}

// SignRoster has p (an admin) sign the current team roster with their
// passkey, as on the hub's Team page. want is the begin step's status.
// PublishBundle signs and publishes a bundle with the person's passkey.
func (p *Person) PublishBundle(name string, body any, want int) map[string]json.RawMessage {
	p.E.T.Helper()
	begin := p.Post("/api/console/bundles/"+name+"/publish/begin", body, want)
	if want != 200 || string(begin["unchanged"]) == "true" {
		return begin
	}
	assertion, err := p.Auth.Get(begin["options"])
	if err != nil {
		p.E.T.Fatal(err)
	}
	return p.PostRaw("/api/console/bundles/"+name+"/publish/finish?ceremony="+Str(begin["ceremony"]), assertion, 200)
}

func (p *Person) SignRoster(want int) {
	p.E.T.Helper()
	begin := p.Post("/api/roster/sign/begin", map[string]string{}, want)
	if want != 200 {
		return
	}
	assertion, err := p.Auth.Get(begin["options"])
	if err != nil {
		p.E.T.Fatal(err)
	}
	p.PostRaw("/api/roster/sign/finish?ceremony="+Str(begin["ceremony"]), assertion, 200)
}

// Get returns a GET response body as text (for list endpoints).
func (p *Person) Get(path string, want int) string {
	p.E.T.Helper()
	req, _ := http.NewRequest(http.MethodGet, p.E.Srv.URL+path, nil)
	res, err := p.C.Do(req)
	if err != nil {
		p.E.T.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		p.E.T.Fatalf("GET %s: got %d want %d: %s", path, res.StatusCode, want, data)
	}
	return string(data)
}

// PublishProfile publishes a company profile for role, signing with p's passkey.
func (p *Person) PublishProfile(role, yaml string, want int) map[string]json.RawMessage {
	p.E.T.Helper()
	begin := p.Post("/api/console/profiles/"+role+"/publish/begin", map[string]string{"yaml": yaml}, want)
	if want != 200 || string(begin["unchanged"]) == "true" {
		return begin
	}
	assertion, err := p.Auth.Get(begin["options"])
	if err != nil {
		p.E.T.Fatal(err)
	}
	return p.PostRaw("/api/console/profiles/"+role+"/publish/finish?ceremony="+Str(begin["ceremony"]), assertion, 200)
}
