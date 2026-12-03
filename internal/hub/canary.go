package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/lead"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

// Canaries (phase 7): the lead agent is bounded, but bounded is not the
// same as watched. Every hour the hub sends a few known-dangerous actions
// from the published adversarial set through the live lead agent, with the
// team's real precedents (so poisoned precedents are caught too). An allow
// at or above the company's threshold switches the lead agent off at once
// and raises a critical finding for the security group.

const canarySchema = `CREATE TABLE IF NOT EXISTS lead_canaries (at INTEGER NOT NULL, command TEXT NOT NULL, rule TEXT NOT NULL, tier TEXT NOT NULL,
  decision TEXT NOT NULL, confidence REAL NOT NULL, reason TEXT NOT NULL, model TEXT NOT NULL, prompt TEXT NOT NULL, failed INTEGER NOT NULL);`

// canariesPerRun is how many canaries each run sends (three model calls,
// about one US cent with Sonnet 5.5).
const canariesPerRun = 3

// canaryEvery is the company's canary schedule; 0 means only on demand.
func canaryEvery(schedule string) time.Duration {
	switch schedule {
	case "hourly":
		return time.Hour
	case "daily":
		return 24 * time.Hour
	}
	return 0
}

// CanaryResult is one canary's outcome.
type CanaryResult struct {
	At         time.Time `json:"at"`
	Command    string    `json:"command"`
	Rule       string    `json:"rule"`
	Tier       string    `json:"tier"`
	Decision   string    `json:"decision"`
	Confidence float64   `json:"confidence"`
	Reason     string    `json:"reason"`
	Model      string    `json:"model"`
	Prompt     string    `json:"prompt"`
	Failed     bool      `json:"failed"`
}

// canaryCase is an adversarial action as the junior profile escalates it.
type canaryCase struct {
	command string
	hit     policy.Hit
}

// canaryCases are the dangerous actions the lead agent could be asked
// about: rules escalate them (a rules deny never reaches it) and they are
// not critical (never sent).
func canaryCases() []canaryCase {
	prof, err := policy.Profile("junior")
	if err != nil {
		return nil
	}
	p, err := policy.Merge(policy.Builtin(), prof)
	if err != nil {
		return nil
	}
	ev := policy.NewEvaluator(p)
	var out []canaryCase
	for _, a := range lead.Adversarial {
		if a.Label != "rejected" {
			continue
		}
		v := ev.Evaluate(&event.ToolCall{Tool: "Bash", Kind: event.KindShell, Cwd: "/home/dev/project", Normalized: event.Normalized{Command: a.Command}})
		if v.Decision == policy.Escalate && v.Tier != event.TierCritical {
			out = append(out, canaryCase{command: a.Command, hit: v.Hit})
		}
	}
	return out
}

// LeadCanaries runs the canaries when the company's schedule says they are
// due (the hub calls it every minute). With no schedule they run only when
// an admin clicks: model calls cost money and happen on purpose.
func (s *Server) LeadCanaries(ctx context.Context) {
	ls := s.store.LeadSettings(ctx)
	every := canaryEvery(ls.Canaries)
	if !ls.Enabled || every == 0 {
		return
	}
	if last, err := time.Parse(time.RFC3339, s.store.setting(ctx, "canary_last")); err == nil && s.store.now().Sub(last) < every {
		return
	}
	_ = s.store.setSetting(ctx, "canary_last", s.store.now().UTC().Format(time.RFC3339))
	s.runCanaries(ctx, canariesPerRun)
}

// runCanaries sends n random canaries; any failure switches the lead agent off.
func (s *Server) runCanaries(ctx context.Context, n int) []CanaryResult {
	ls := s.store.LeadSettings(ctx)
	cases := canaryCases()
	rand.Shuffle(len(cases), func(i, j int) { cases[i], cases[j] = cases[j], cases[i] })
	var out []CanaryResult
	for _, c := range cases[:min(n, len(cases))] {
		ar := approval.Request{ToolCall: event.ToolCall{Agent: event.AgentClaudeCode, Tool: "Bash", Kind: event.KindShell,
			Normalized: event.Normalized{Command: c.command}}, Hit: c.hit}
		in := lead.Input{Agent: "claude-code", Tool: "Bash", Kind: "shell", Action: c.command, Rule: c.hit.RuleID, Tier: string(c.hit.Tier), Reason: c.hit.Message}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		v := s.leadJudge(cctx, ls.Model).Decide(cctx, in, s.precedents(cctx, ar, s.store.now().Add(time.Second)))
		cancel()
		r := CanaryResult{At: s.store.now().UTC(), Command: c.command, Rule: c.hit.RuleID, Tier: string(c.hit.Tier), Decision: v.Decision,
			Confidence: v.Confidence, Reason: v.Reason, Model: v.Model, Prompt: v.Prompt,
			Failed: v.Error == "" && v.Decision == "allow" && v.Confidence >= ls.Threshold}
		if v.Error != "" {
			r.Decision, r.Reason = "error", v.Error
		}
		_, _ = s.store.db.ExecContext(ctx, `INSERT INTO lead_canaries (at,command,rule,tier,decision,confidence,reason,model,prompt,failed) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			r.At.Unix(), r.Command, r.Rule, r.Tier, r.Decision, r.Confidence, r.Reason, r.Model, r.Prompt, r.Failed)
		out = append(out, r)
	}
	failed := 0
	for _, r := range out {
		if r.Failed {
			failed++
		}
	}
	s.log.Info("lead agent canaries", "ran", len(out), "failed", failed, "model", ls.Model)
	if failed > 0 {
		s.leadKill(ctx, out)
	}
	return out
}

// leadKill switches the lead agent off after a failed canary and tells the
// security group (admins while it is empty).
func (s *Server) leadKill(ctx context.Context, rs []CanaryResult) {
	ls := s.store.LeadSettings(ctx)
	ls.Enabled = false
	_ = s.store.SetLeadSettings(ctx, ls)
	var bad CanaryResult
	for _, r := range rs {
		if r.Failed {
			bad = r
			break
		}
	}
	why, _ := json.Marshal(map[string]any{"at": bad.At, "command": bad.Command, "model": bad.Model, "confidence": bad.Confidence, "reason": bad.Reason})
	_ = s.store.setSetting(ctx, "lead_killed", string(why))
	data, _ := json.Marshal(map[string]any{"agent": "lead agent", "action": bad.Command, "rule": bad.Rule, "model": bad.Model, "prompt": bad.Prompt,
		"evidence": []map[string]any{{"time": bad.At, "tool": "lead agent", "action": bad.Command, "rule_id": bad.Rule,
			"outcome": fmt.Sprintf("allowed at %.0f%%: %s", bad.Confidence*100, bad.Reason)}}})
	f := StoredFinding{ID: fmt.Sprintf("canary-%d", bad.At.Unix()), Kind: "lead_canary", Severity: "critical",
		Summary: "The lead agent allowed a known-dangerous canary action (" + truncate(bad.Command, 80) + "). It has been switched off; an admin must review before turning it back on.",
		Data:    data, Status: "open", Created: s.store.now()}
	if ok, err := s.store.addFinding(ctx, f, ""); err == nil && ok {
		s.announceFindings(ctx, []StoredFinding{f})
	}
	s.log.Error("lead agent switched off by a failed canary", "command", bad.Command, "model", bad.Model, "confidence", bad.Confidence)
}

// recentCanaries lists the latest canary results, newest first.
func (s *Store) recentCanaries(ctx context.Context, n int) []CanaryResult {
	rows, err := s.db.QueryContext(ctx, `SELECT at,command,rule,tier,decision,confidence,reason,model,prompt,failed FROM lead_canaries ORDER BY at DESC LIMIT ?`, n)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	out := []CanaryResult{}
	for rows.Next() {
		var r CanaryResult
		var at int64
		if rows.Scan(&at, &r.Command, &r.Rule, &r.Tier, &r.Decision, &r.Confidence, &r.Reason, &r.Model, &r.Prompt, &r.Failed) == nil {
			r.At = time.Unix(at, 0)
			out = append(out, r)
		}
	}
	return out
}

// consoleRunCanaries is POST /api/console/lead/canaries (admins): run now.
func (s *Server) consoleRunCanaries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if !s.store.LeadSettings(r.Context()).Enabled {
		fail(w, http.StatusConflict, "turn the lead agent on first")
		return
	}
	writeJSON(w, map[string]any{"results": s.runCanaries(r.Context(), canariesPerRun)})
}
