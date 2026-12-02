package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/lead"
)

// Questions (Claude Code's AskUserQuestion) are answered, not approved: a
// person picks among the agent's own options on the request page, or the
// lead agent does when it is confident. The answers travel in the signed
// decision and the device checks them against what it asked. No free text
// ever reaches a session (principle P7).

// ViaWeb marks answers given on the hub's request page.
const ViaWeb = "web"

var answerMigrations = []string{`ALTER TABLE requests ADD COLUMN answers TEXT NOT NULL DEFAULT ''`}

// ErrNeedsAnswers refuses a plain approval of a question: approving would
// let the agent go on without an answer.
var ErrNeedsAnswers = errors.New("this is a question: answer it on its page")

// questionsOf returns a request's questions (nil when it is not a question).
func questionsOf(r *Request) []event.Question {
	var ar approval.Request
	_ = json.Unmarshal(r.Data, &ar)
	return ar.ToolCall.Normalized.Questions
}

// SetAnswers stores the answers of an open question, before it is decided.
func (s *Store) SetAnswers(ctx context.Context, id string, answers map[string]string) error {
	data, _ := json.Marshal(answers)
	res, err := s.db.ExecContext(ctx, `UPDATE requests SET answers=? WHERE id=? AND status='open'`, string(data), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("the request is no longer open")
	}
	return nil
}

// answerRequest records answers as an approval by who, signed, and wakes
// the device.
func (s *Server) answerRequest(ctx context.Context, req *Request, answers map[string]string, by, via string, evidence []byte) error {
	if err := event.ValidAnswers(questionsOf(req), answers); err != nil {
		return err
	}
	if err := s.store.SetAnswers(ctx, req.ID, answers); err != nil {
		return err
	}
	d := Decision{RequestID: req.ID, DeviceID: req.DeviceID, Approved: true, By: by, Via: via, At: time.Now().UTC().Truncate(time.Second), Answers: answers}
	s.signer.Sign(&d)
	if err := s.store.Decide(ctx, req.ID, true, by, via, d.At, evidence, d.Signature); err != nil {
		return err
	}
	s.log.Info("question answered", "id", req.ID, "by", by, "via", via)
	s.decided(ctx, req)
	return nil
}

// answer is POST /api/requests/{id}/answer from the request page.
func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Answers map[string]string `json:"answers"`
	}
	if decode(r, &body) != nil {
		fail(w, http.StatusBadRequest, "answers are required")
		return
	}
	req, err := s.store.Request(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "no such request")
		return
	}
	if err := MayDecide(u, req); err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	switch {
	case req.Status != StatusOpen:
		fail(w, http.StatusConflict, "the request is no longer open")
		return
	case len(questionsOf(req)) == 0:
		fail(w, http.StatusBadRequest, "this request is not a question")
		return
	case req.Tier == string(event.TierHigh) || req.Tier == string(event.TierCritical):
		fail(w, http.StatusForbidden, "high-risk questions are answered at the agent's own prompt")
		return
	}
	if err := s.answerRequest(r.Context(), req, body.Answers, u.Name, ViaWeb, nil); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// triageQuestion lets the lead agent answer a question when it is
// confident (low and medium risk only); otherwise people answer it, with
// the lead agent's suggestion in their notification.
func (s *Server) triageQuestion(ctx context.Context, req *Request, in lead.Input, qs []event.Question, ls LeadSettings) bool {
	ans, ok := s.leadJudge(ctx, ls.Model).(lead.Answerer)
	if !ok {
		return false
	}
	in.Action = event.QuestionText(qs)
	v := ans.Answer(ctx, in, qs, s.answerPrecedents(ctx, qs, time.Now().Add(time.Second)))
	_ = s.store.SetLead(ctx, req.ID, v)
	s.log.Info("lead agent", "id", req.ID, "decision", v.Decision, "confidence", v.Confidence, "err", v.Error, "ms", v.LatencyMS)
	if v.Error != "" || v.Decision != "answer" || v.Confidence < ls.Threshold || !leadMayAllow(req.Tier) {
		return false
	}
	evidence, _ := json.Marshal(map[string]any{"surface": "lead", "model": v.Model, "confidence": v.Confidence, "reason": v.Reason})
	return s.answerRequest(ctx, req, v.Answers, LeadAgentName, ViaLead, evidence) == nil
}

// answerPrecedents are people's earlier answers to similar questions.
func (s *Server) answerPrecedents(ctx context.Context, qs []event.Question, before time.Time) []string {
	past, err := s.store.queryRequestsOrdered(ctx, `status='approved' AND answers!='' AND via != ?`, `ORDER BY created DESC LIMIT 500`, ViaLead)
	if err != nil {
		return nil
	}
	var ds []lead.Decision
	for _, p := range past {
		if pq := questionsOf(p); len(pq) > 0 {
			ds = append(ds, lead.Decision{Time: p.Created, Rule: "agent.question", Action: event.QuestionText(pq), Label: "answered " + answerText(p.Answers)})
		}
	}
	return lead.NewPrecedents(ds).For(event.QuestionText(qs), "agent.question", before, 5)
}

// answerText renders answers for people and the lead agent.
func answerText(answers map[string]string) string {
	parts := make([]string, 0, len(answers))
	for q, a := range answers {
		parts = append(parts, fmt.Sprintf("%q: %s", q, a))
	}
	slices.Sort(parts)
	return strings.Join(parts, "; ")
}
