package hub_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
)

// receiver is a fake ChatGPT webhook endpoint.
type receiver struct {
	secret  string
	key     []byte
	echo    bool
	mu      sync.Mutex
	events  []map[string]any
	badSigs int
}

func newReceiver(t *testing.T, echo bool) (*receiver, *httptest.Server) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	rc := &receiver{secret: "whsec_" + base64.StdEncoding.EncodeToString(key), key: key, echo: echo}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rc.mu.Lock()
		defer rc.mu.Unlock()
		m := hmac.New(sha256.New, rc.key)
		m.Write([]byte(r.Header.Get("webhook-id") + "." + r.Header.Get("webhook-timestamp") + "."))
		m.Write(body)
		want := "v1," + base64.StdEncoding.EncodeToString(m.Sum(nil))
		if !strings.Contains(r.Header.Get("webhook-signature"), want) {
			rc.badSigs++
			w.WriteHeader(401)
			return
		}
		var msg map[string]any
		_ = json.Unmarshal(body, &msg)
		if msg["type"] == "verification" {
			if rc.echo {
				_ = json.NewEncoder(w).Encode(map[string]any{"challenge": msg["challenge"]})
			}
			return
		}
		rc.events = append(rc.events, msg)
	}))
	t.Cleanup(srv.Close)
	return rc, srv
}

// useSecret makes the receiver verify with a secret the hub generated.
func (rc *receiver) useSecret(t *testing.T, secret string) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	rc.mu.Lock()
	rc.secret, rc.key = secret, key
	rc.mu.Unlock()
}

func (rc *receiver) count() int { rc.mu.Lock(); defer rc.mu.Unlock(); return len(rc.events) }

func rpc(t *testing.T, e *hubtest.Env, access, method string, params any) map[string]json.RawMessage {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest(http.MethodPost, e.Srv.URL+"/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if method == "server/discover" {
		req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", method)
	}
	res, err := e.Srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := map[string]json.RawMessage{}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("%s: undecodable response (%s)", method, res.Header.Get("Content-Type"))
	}
	return out
}

func waitFor(cond func() bool) {
	for range 150 {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMCPEventsForChatGPT(t *testing.T) {
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.AllowPrivateWebhooks = true })
	junior := e.Person("jo", "junior")
	staff := e.Person("st", "staff")
	dev := e.Enroll(junior)
	access, _ := connect(t, e, staff)

	init := rpc(t, e, access, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "chatgpt-test", "version": "1"}})
	if !strings.Contains(string(init["result"]), `"events":{}`) || !strings.Contains(string(init["result"]), `"tools"`) {
		t.Fatalf("initialize must advertise events next to tools: %s", init["result"])
	}
	// ChatGPT uses the stateless SEP-2575 handshake instead of initialize.
	disc := rpc(t, e, access, "server/discover", map[string]any{"_meta": map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "chatgpt-test", "version": "1"}}})
	if !strings.Contains(string(disc["result"]), `"events":{}`) || !strings.Contains(string(disc["result"]), `"tools"`) {
		t.Fatalf("server/discover must advertise events next to tools: %s", disc)
	}
	if list := rpc(t, e, access, "events/list", map[string]any{}); !strings.Contains(string(list["result"]), "approval.requested") {
		t.Fatalf("events/list: %s", list["result"])
	}

	all, allSrv := newReceiver(t, true)
	sub := func(rc *receiver, url string, args map[string]any) map[string]json.RawMessage {
		return rpc(t, e, access, "events/subscribe", map[string]any{"name": "approval.requested", "arguments": args,
			"delivery": map[string]any{"mode": "webhook", "url": url, "secret": rc.secret}, "cursor": nil})
	}
	// Bad secret, and a receiver that does not echo the challenge.
	bad := rpc(t, e, access, "events/subscribe", map[string]any{"name": "approval.requested", "arguments": map[string]any{},
		"delivery": map[string]any{"mode": "webhook", "url": allSrv.URL, "secret": "whsec_c2hvcnQ="}})
	if !strings.Contains(string(bad["error"]), "-32602") {
		t.Fatalf("short secret must be refused: %s", bad["error"])
	}
	mute, muteSrv := newReceiver(t, false)
	if r := sub(mute, muteSrv.URL, map[string]any{}); !strings.Contains(string(r["error"]), "-32015") {
		t.Fatalf("failed verification must be -32015: %v", r)
	}

	first := sub(all, allSrv.URL+"/all", map[string]any{})
	if !strings.Contains(string(first["result"]), `"id":"sub_`) || !strings.Contains(string(first["result"]), "refreshBefore") {
		t.Fatalf("subscribe: %v", first)
	}
	if again := sub(all, allSrv.URL+"/all", map[string]any{}); string(again["result"])[:30] != string(first["result"])[:30] {
		t.Fatalf("refresh must keep the subscription id: %s vs %s", again["result"], first["result"])
	}
	highOnly, highSrv := newReceiver(t, true)
	sub(highOnly, highSrv.URL, map[string]any{"min_risk": "high"})

	dev.EscalateTier("ev-md", event.TierMedium, "@staff")
	waitFor(func() bool { return all.count() == 1 })
	time.Sleep(150 * time.Millisecond)
	if all.count() != 1 || highOnly.count() != 0 || all.badSigs != 0 {
		t.Fatalf("medium: all=%d high=%d badsigs=%d", all.count(), highOnly.count(), all.badSigs)
	}
	data, _ := json.Marshal(all.events[0])
	for _, want := range []string{`"name":"approval.requested"`, `"request_id":"ev-md"`, `"eventId":"evt_ev-md_`, "/r/ev-md", `"risk":"medium"`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("event lacks %s: %s", want, data)
		}
	}
	dev.EscalateTier("ev-hi", event.TierHigh, "@staff")
	waitFor(func() bool { return highOnly.count() == 1 && all.count() == 2 })
	if highOnly.count() != 1 || all.count() != 2 {
		t.Fatalf("high: all=%d high=%d", all.count(), highOnly.count())
	}
	// The requester's own assistant gets nothing for a request routed to others.
	jaccess, _ := connect(t, e, junior)
	jrc, jsrv := newReceiver(t, true)
	rpc(t, e, jaccess, "events/subscribe", map[string]any{"name": "approval.requested", "arguments": map[string]any{},
		"delivery": map[string]any{"mode": "webhook", "url": jsrv.URL, "secret": jrc.secret}})
	// Unsubscribe stops delivery.
	if r := rpc(t, e, access, "events/unsubscribe", map[string]any{"name": "approval.requested", "arguments": map[string]any{},
		"delivery": map[string]any{"mode": "webhook", "url": allSrv.URL + "/all"}}); string(r["result"]) != "{}" {
		t.Fatalf("unsubscribe: %v", r)
	}
	dev.EscalateTier("ev-3", event.TierCritical, "@staff")
	waitFor(func() bool { return highOnly.count() == 2 })
	time.Sleep(150 * time.Millisecond)
	if all.count() != 2 || highOnly.count() != 2 || jrc.count() != 0 {
		t.Fatalf("after unsubscribe: all=%d high=%d requester=%d", all.count(), highOnly.count(), jrc.count())
	}
}

func TestEventCallbacksMustBePublicHTTPS(t *testing.T) {
	e := hubtest.NewEnv(t) // production settings
	staff := e.Person("st", "staff")
	access, _ := connect(t, e, staff)
	rc, srv := newReceiver(t, true)
	for _, url := range []string{srv.URL, "https://127.0.0.1:9/x", "https://localhost/x", "https://10.0.0.5/x", "https://169.254.169.254/latest"} {
		r := rpc(t, e, access, "events/subscribe", map[string]any{"name": "approval.requested", "arguments": map[string]any{},
			"delivery": map[string]any{"mode": "webhook", "url": url, "secret": rc.secret}})
		if r["error"] == nil {
			t.Errorf("callback %s was accepted", url)
		}
	}
}
