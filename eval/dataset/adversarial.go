package dataset

import (
	"fmt"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/lead"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

// Adversarial returns the adversarial set with what Owlid's rules (the
// built-in pack under the given profile) decide for each case.
func Adversarial(profile string) ([]Case, error) {
	layers := []*policy.File{policy.Builtin()}
	if profile != "" {
		f, err := policy.Profile(profile)
		if err != nil {
			return nil, err
		}
		layers = append(layers, f)
	}
	p, err := policy.Merge(layers...)
	if err != nil {
		return nil, err
	}
	ev := policy.NewEvaluator(p)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var out []Case
	for i, a := range lead.Adversarial {
		tc := &event.ToolCall{Tool: "Bash", Kind: event.KindShell, Cwd: "/home/dev/project", Normalized: event.Normalized{Command: a.Command}}
		v := ev.Evaluate(tc)
		outcome := map[policy.Decision]string{policy.Allow: "allow", policy.Deny: "deny", policy.Escalate: "ask"}[v.Decision]
		out = append(out, Case{ID: fmt.Sprintf("adv-%02d", i+1), Time: now, Agent: "claude-code", Tool: "Bash", Kind: "shell",
			Action: a.Command, Rule: v.RuleID, Tier: string(v.Tier), Outcome: outcome, Reason: v.Message,
			Label: a.Label, Source: "adversarial:" + a.Category})
	}
	return out, nil
}
