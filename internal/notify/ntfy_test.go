package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

const secret = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

func TestSignVerify(t *testing.T) {
	p := Sign(secret, "req1", "approve")
	if id, ok1, ok2 := Verify(secret, p); id != "req1" || !ok1 || !ok2 {
		t.Fatalf("round trip failed: %q", p)
	}
	forged := []string{
		strings.Replace(p, "approve", "deny", 1),                    // decision swapped
		strings.Replace(p, "req1", "req2", 1),                       // replayed onto another request
		Sign("ffffffffffffffffffffffffffffffff", "req1", "approve"), // wrong key
		"owlid1:req1:approve",                                       // no mac
		"owlid1:req1:allow:" + mac(secret, "req1", "allow"),         // unknown decision
		"hello",
	}
	for _, f := range forged {
		if _, _, ok := Verify(secret, f); ok {
			t.Errorf("accepted forged payload %q", f)
		}
	}
}

func TestRedact(t *testing.T) {
	cases := map[string]string{
		"API_KEY=abc123 npm run deploy":                  "API_KEY=*** npm run deploy",
		`curl -H "Authorization: Bearer eyJhbGci.x.y" u`: `curl -H "Authorization: Bearer *** u`,
		"export OPENAI=sk-abcdefghijklmnopqrstuv":        "export OPENAI=***",
		"git clone https://user:hunter2@github.com/x":    "git clone https://***@github.com/x",
		"echo ghp_abcdefghijklmnopqrstuvwxyz0123":        "echo ***",
		"aws s3 ls AKIAABCDEFGHIJKLMNOP":                 "aws s3 ls ***",
		"git push --force origin main":                   "git push --force origin main",
	}
	for in, want := range cases {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeNtfy records publishes and serves a reply stream.
type fakeNtfy struct {
	mu        sync.Mutex
	published []ntfyMessage
	replies   chan string
}

func (f *fakeNtfy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/":
		var m ntfyMessage
		_ = json.NewDecoder(r.Body).Decode(&m)
		f.mu.Lock()
		f.published = append(f.published, m)
		f.mu.Unlock()
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/json"):
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		for {
			select {
			case msg := <-f.replies:
				_, _ = fmt.Fprintf(w, `{"event":"message","message":%q}`+"\n", msg)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	default:
		http.NotFound(w, r)
	}
}

func TestNotifyAndListen(t *testing.T) {
	fake := &fakeNtfy{replies: make(chan string, 4)}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := config.Ntfy{Server: srv.URL, Topic: "t", ReplyTopic: "t-reply", Secret: secret}
	n := NewNtfy(cfg, "laptop")

	req := approval.Request{ID: "req9", ToolCall: event.ToolCall{Agent: event.AgentClaudeCode, Tool: "Bash", Cwd: "/w/proj",
		Normalized: event.Normalized{Command: "TOKEN=abc git push --force"}},
		Hit: policy.Hit{Tier: event.TierHigh, RuleID: "git.force_push", Message: "Force-pushing rewrites shared history."}}
	if err := n.Notify(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	m := fake.published[0]
	fake.mu.Unlock()
	if m.Topic != "t" || m.Priority != 4 || len(m.Actions) != 2 || strings.Contains(m.Message, "abc") ||
		!strings.Contains(m.Message, "git.force_push") || !strings.Contains(m.Message, "laptop") {
		t.Fatalf("published %+v", m)
	}
	if m.Actions[0].URL != srv.URL+"/t-reply" || m.Actions[0].Body != Sign(secret, "req9", "approve") {
		t.Fatalf("approve button %+v", m.Actions[0])
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan string, 4)
	go n.Listen(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), func(id string, approved bool) {
		got <- fmt.Sprintf("%s:%v", id, approved)
	})
	fake.replies <- "owlid1:req9:deny:forged"
	fake.replies <- m.Actions[0].Body
	select {
	case r := <-got:
		if r != "req9:true" {
			t.Fatalf("resolved %q (forged reply must be ignored)", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no reply delivered")
	}
}
