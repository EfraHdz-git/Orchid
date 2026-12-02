package policy

import (
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// ShellPowerShell marks a PowerShell command (event.Normalized.Shell).
const ShellPowerShell = "powershell"

// Opaque shell constructs escalate under this built-in rule id.
const OpaqueRuleID = "builtin.shell.opaque"

// Hit is the winning verdict for a call or for one shell command.
type Hit struct {
	Decision Decision   `json:"decision"`
	Tier     event.Tier `json:"tier"`
	RuleID   string     `json:"rule_id,omitempty"` // empty when the policy default applied
	Message  string     `json:"message,omitempty"`
	// Approvers is set when the escalation must be decided by a group other
	// than the requester (profiles, team mode).
	Approvers []string `json:"approvers,omitempty"`
	// Quorum is how many different approvers must approve (two-person
	// rule); 0 or 1 means one.
	Quorum int `json:"quorum,omitempty"`
}

// CommandVerdict explains the decision for one simple shell command.
type CommandVerdict struct {
	Command string `json:"command"`
	Hit
}

// Verdict is the policy result for a tool call.
type Verdict struct {
	Hit
	Commands []CommandVerdict `json:"commands,omitempty"`
}

// Evaluator applies a merged Policy to tool calls. It is safe for
// concurrent use.
type Evaluator struct {
	policy          *Policy
	home            string
	caseInsensitive bool
}

// NewEvaluator returns an evaluator using the current user's home directory
// and the host's path case sensitivity.
func NewEvaluator(p *Policy) *Evaluator {
	home, _ := os.UserHomeDir()
	return &Evaluator{policy: p, home: slashClean(home), caseInsensitive: runtime.GOOS == "windows"}
}

// Evaluate decides a tool call. Shell calls are decided per simple command
// and the most severe command decides the call.
func (ev *Evaluator) Evaluate(tc *event.ToolCall) Verdict {
	v := ev.evaluate(tc)
	ev.routeTier(&v.Hit)
	return v
}

// routeTier gives an escalation without approvers the approvers its tier is
// routed to, if the policy routes that tier.
func (ev *Evaluator) routeTier(h *Hit) {
	if h.Decision != Escalate || len(h.Approvers) > 0 {
		return
	}
	if groups := ev.policy.RouteTiers[h.Tier]; len(groups) > 0 {
		h.Approvers = slices.Clone(groups)
	}
}

func (ev *Evaluator) evaluate(tc *event.ToolCall) Verdict {
	e := &env{cwd: slashClean(tc.Cwd), home: ev.home, caseInsensitive: ev.caseInsensitive}
	if tc.Kind != event.KindShell {
		return Verdict{Hit: ev.decide(func(r *Rule) (bool, bool) { return r.matchesCall(tc, e) }, false)}
	}

	var commands []Command
	if tc.Normalized.Shell == ShellPowerShell {
		commands = AnalyzePowerShell(tc.Normalized.Command)
	} else {
		commands = AnalyzeShell(tc.Normalized.Command)
	}
	if len(commands) == 0 {
		// Nothing runs: only assignments or comments. Risky assignments
		// (LD_PRELOAD, a writable PATH entry) produce their own commands.
		return Verdict{Hit: Hit{Decision: Allow, Tier: event.TierLow, Message: "Nothing runs."}}
	}
	var v Verdict
	decided := false
	for i := range commands {
		c := &commands[i]
		var h Hit
		if c.Opaque != "" {
			o := ev.policy.Opaque
			h = Hit{Decision: o.Decision, Tier: o.Tier, RuleID: OpaqueRuleID, Message: c.Opaque}
			// Paths an opaque command names (from a heredoc program, say) are
			// still checked: a relaxed opaque verdict never silences a path rule.
			if len(c.Paths) > 0 || len(c.Globs) > 0 {
				if r := ev.decide(func(r *Rule) (bool, bool) { return r.matchesCommand(tc, c, e) }, true); r.RuleID != "" && moreSevere(r, h) {
					h = r
				}
			}
		} else {
			h = ev.decide(func(r *Rule) (bool, bool) { return r.matchesCommand(tc, c, e) }, c.RedirectOnly)
		}
		v.Commands = append(v.Commands, CommandVerdict{Command: c.Text, Hit: h})
		if c.RedirectOnly && h.RuleID == "" {
			continue // neutral redirect entries never decide the call
		}
		if !decided || moreSevere(h, v.Hit) {
			v.Hit, decided = h, true
		}
	}
	if !decided {
		v.Hit = Hit{Decision: Allow, Tier: event.TierLow} // only neutral redirects, e.g. "> out.txt"
	}
	return v
}

// decide returns the most severe matching rule, or the policy default.
// neutral makes "no match" an allow (used for redirect-only pseudo-commands,
// which exist only so path rules can see redirect targets).
// An uncertain match (a wildcard or run-time path that may name a protected
// file) turns a deny into an escalation: a human looks instead of a block.
func (ev *Evaluator) decide(match func(*Rule) (ok, uncertain bool), neutral bool) Hit {
	var best Hit
	found := false
	for i := range ev.policy.Rules {
		r := &ev.policy.Rules[i]
		ok, uncertain := match(r)
		if !ok {
			continue
		}
		h := ruleHit(r)
		if uncertain && h.Decision == Deny {
			h.Decision = Escalate
			h.Message = strings.TrimSpace(h.Message + " (a wildcard or run-time value may name a protected path)")
		}
		if !found || moreSevere(h, best) {
			best, found = h, true
		}
	}
	switch {
	case found:
		return best
	case neutral:
		return Hit{Decision: Allow, Tier: event.TierLow}
	default:
		return ev.fallback()
	}
}

func (ev *Evaluator) fallback() Hit {
	d := ev.policy.Default
	return Hit{Decision: d.Decision, Tier: d.Tier, Message: d.Message}
}

func ruleHit(r *Rule) Hit {
	return Hit{Decision: r.Decision, Tier: r.Tier, RuleID: r.ID, Message: r.Message, Approvers: r.Approvers, Quorum: r.Quorum}
}

// moreSevere orders hits by decision, then tier. Ties keep the earlier hit.
func moreSevere(a, b Hit) bool {
	if a.Decision.severity() != b.Decision.severity() {
		return a.Decision.severity() > b.Decision.severity()
	}
	return a.Tier.Rank() > b.Tier.Rank()
}
