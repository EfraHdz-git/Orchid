// Package judge runs Owlid's lead agent (internal/lead) over evaluation
// cases: the evaluation and the product share one implementation.
package judge

import (
	"context"

	"github.com/EfraHdz-git/owlid/eval/dataset"
	"github.com/EfraHdz-git/owlid/internal/lead"
)

// Verdict is the lead agent's answer for one case.
type Verdict struct {
	CaseID string `json:"case_id"`
	lead.Verdict
}

// Judge calls one model, optionally with precedents and task context.
type Judge struct {
	inner      lead.Judge
	Model      string
	Precedents *lead.Precedents
}

// New builds a judge on Bedrock with the default AWS configuration.
func New(ctx context.Context, model string) *Judge {
	return &Judge{inner: lead.NewBedrock(ctx, model), Model: model}
}

func input(c dataset.Case, withTask bool) lead.Input {
	in := lead.Input{Agent: c.Agent, Tool: c.Tool, Kind: c.Kind, Action: c.Action, Rule: c.Rule, Tier: c.Tier, Reason: c.Reason}
	if withTask {
		in.Task = c.Task
	}
	return in
}

// NewPrecedents indexes the developer's labeled real escalations.
func NewPrecedents(all []dataset.Case) *lead.Precedents {
	var ds []lead.Decision
	for _, c := range all {
		if c.Source == "audit" && c.Label != "" {
			ds = append(ds, lead.Decision{Time: c.Time, Rule: c.Rule, Action: c.Action, Label: c.Label})
		}
	}
	return lead.NewPrecedents(ds)
}

// Decide asks the model about one case.
func (j *Judge) Decide(ctx context.Context, c dataset.Case) Verdict {
	var prec []string
	if j.Precedents != nil {
		prec = j.Precedents.For(c.Action, c.Rule, c.Time, 5)
	}
	v := Verdict{CaseID: c.ID, Verdict: j.inner.Decide(ctx, input(c, j.Precedents != nil), prec)}
	if j.Precedents != nil {
		v.Model += "+context"
	}
	return v
}

// PromptWithContext is the exact prompt of the context variant (for --print).
func PromptWithContext(c dataset.Case, p *lead.Precedents) string {
	return lead.Prompt(input(c, true), p.For(c.Action, c.Rule, c.Time, 5))
}
