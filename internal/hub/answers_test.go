package hub_test

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/hub/hubtest"
	"github.com/EfraHdz-git/owlid/internal/lead"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

var frameworkQ = []event.Question{{Question: "Which framework?", Header: "Framework", Options: []string{"React", "Vue"}}}

func askQuestion(dev *hubtest.Device, id string) {
	dev.Call(http.MethodPost, "/device/v1/requests", approval.Request{ID: id, Created: time.Now(),
		ToolCall: event.ToolCall{ID: id, Agent: event.AgentClaudeCode, Tool: "AskUserQuestion", Kind: event.KindQuestion, Cwd: "/repo",
			Normalized: event.Normalized{Questions: frameworkQ}},
		Hit: policy.Hit{RuleID: "agent.question", Tier: event.TierLow, Message: "The agent is asking you a question."}}, 200)
}

// deliveredAnswers polls the device's decisions and verifies the hub's
// signature, which must cover the answers.
func deliveredAnswers(t *testing.T, e *hubtest.Env, dev *hubtest.Device, id string) map[string]string {
	t.Helper()
	key, _ := base64.StdEncoding.DecodeString(e.KeyB64)
	for range 100 {
		var got struct{ Decisions []hub.Decision }
		_ = json.Unmarshal(dev.Call(http.MethodGet, "/device/v1/events?wait=0", nil, 200), &got)
		for _, d := range got.Decisions {
			if d.RequestID != id {
				continue
			}
			sig, _ := base64.StdEncoding.DecodeString(d.Signature)
			if !d.Approved || !ed25519.Verify(key, d.Statement(), sig) {
				t.Fatalf("decision not approved or signature does not cover it: %+v", d)
			}
			tampered := d
			tampered.Answers = map[string]string{"Which framework?": "Vue"}
			if ed25519.Verify(key, tampered.Statement(), sig) {
				t.Fatal("the signature must cover the answers")
			}
			return d.Answers
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no decision delivered for %s", id)
	return nil
}

func TestPeopleAnswerQuestionsWithTheAgentsOwnOptions(t *testing.T) {
	e := hubtest.NewEnv(t)
	jo := e.Person("jo", "junior")
	dev := e.Enroll(jo)

	askQuestion(dev, "q-1")
	if got := get(t, jo, "/api/console/requests", 200); !strings.Contains(got, `"action":"Which framework? [one of: React | Vue]"`) {
		t.Fatalf("the console names the question (its clickable label): %s", got)
	}
	jo.Post("/api/requests/q-1/answer", map[string]any{"answers": map[string]string{"Which framework?": "Svelte"}}, http.StatusBadRequest)
	jo.Post("/api/requests/q-1/answer", map[string]any{"answers": map[string]string{}}, http.StatusBadRequest)
	jo.Post("/api/requests/q-1/answer", map[string]any{"answers": map[string]string{"Which framework?": "React"}}, 200)
	if got := deliveredAnswers(t, e, dev, "q-1"); got["Which framework?"] != "React" {
		t.Fatalf("answers delivered: %v", got)
	}
	jo.Post("/api/requests/q-1/answer", map[string]any{"answers": map[string]string{"Which framework?": "Vue"}}, http.StatusConflict) // answered once

	// Approving a question without answers would leave the agent waiting
	// at an empty terminal: refused. Denying is still allowed.
	askQuestion(dev, "q-2")
	jo.WaitForOpen("q-2")
	jo.Decide("q-2", "approve", http.StatusConflict)
	jo.Decide("q-2", "deny", 200)

	// Only questions are answered this way.
	dev.EscalateTier("cmd-1", event.TierMedium)
	jo.Post("/api/requests/cmd-1/answer", map[string]any{"answers": map[string]string{"x": "y"}}, http.StatusBadRequest)
}

// answering is a lead agent that answers when it is sure.
type answering struct {
	scripted
	conf float64
	seen []string
}

func (a *answering) Answer(_ context.Context, in lead.Input, qs []event.Question, prec []string) lead.AnswerVerdict {
	a.seen = append(a.seen, strings.Join(prec, "|"))
	return lead.AnswerVerdict{Verdict: lead.Verdict{Decision: "answer", Confidence: a.conf, Reason: "the request says React", Model: "test"},
		Answers: map[string]string{qs[0].Question: "React"}}
}

func TestLeadAgentAnswersWhenConfident(t *testing.T) {
	j := &answering{conf: 0.6}
	e := hubtest.NewEnvWith(t, func(c *hub.Config) { c.LeadJudge = j })
	admin := e.Person("ad", "admin")
	jo := e.Person("jo", "junior")
	dev := e.Enroll(jo)
	admin.Post("/api/console/lead", map[string]any{"enabled": true, "model": "us.anthropic.claude-sonnet-5-5", "threshold": 0.8}, 200)

	// Below the threshold: the person answers, with the suggestion shown.
	askQuestion(dev, "lq-1")
	jo.WaitForOpen("lq-1")
	r, _ := e.Store.Request(context.Background(), "lq-1")
	if !strings.Contains(string(r.Lead), "React") {
		t.Fatalf("suggestion stored: %s", r.Lead)
	}
	jo.Post("/api/requests/lq-1/answer", map[string]any{"answers": map[string]string{"Which framework?": "React"}}, 200)

	// Confident: answered by the lead agent, nobody interrupted; the
	// person's earlier answer was its precedent.
	j.conf = 0.9
	askQuestion(dev, "lq-2")
	if got := deliveredAnswers(t, e, dev, "lq-2"); got["Which framework?"] != "React" {
		t.Fatalf("lead agent's answers: %v", got)
	}
	if r, _ := e.Store.Request(context.Background(), "lq-2"); r.DecidedBy != hub.LeadAgentName {
		t.Fatalf("decided by %q", r.DecidedBy)
	}
	if last := j.seen[len(j.seen)-1]; !strings.Contains(last, "answered") || !strings.Contains(last, "React") {
		t.Fatalf("earlier human answers are precedents: %q", last)
	}
}
