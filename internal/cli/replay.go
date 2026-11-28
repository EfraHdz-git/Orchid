package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

const replayUsage = `usage:
  owlid replay [--all] [--limit N] [--json]           replay the local audit log
  owlid replay [--all] [--limit N] [--json] <file>    replay a JSONL file of audit entries or tool calls

Re-evaluates recorded tool calls under the current policy and reports
decisions that would change. --all lists unchanged calls too.
`

// replayRow is one re-evaluated call.
type replayRow struct {
	ToolCall event.ToolCall  `json:"tool_call"`
	Before   policy.Decision `json:"before"`
	After    policy.Hit      `json:"after"`
}

func runReplay(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	all := fs.Bool("all", false, "")
	limit := fs.Int("limit", 0, "")
	asJSON := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		fmt.Fprint(stderr, replayUsage)
		return ExitUsage
	}
	entries, err := loadReplay(fs.Arg(0), *limit)
	if err != nil {
		fmt.Fprintf(stderr, "owlid replay: %v\n", err)
		return ExitError
	}

	evaluators := map[string]*policy.Evaluator{}
	var rows []replayRow
	changed := 0
	for _, e := range entries {
		ev, ok := evaluators[e.ToolCall.Cwd]
		if !ok {
			p, _ := policy.LoadBestEffort(policy.LayerPaths(e.ToolCall.Cwd)...)
			ev = policy.NewEvaluator(p)
			evaluators[e.ToolCall.Cwd] = ev
		}
		tc := e.ToolCall
		after := ev.Evaluate(&tc).Hit
		before := fromOutcome(e.Decision.Outcome)
		if before != after.Decision {
			changed++
		} else if !*all {
			continue
		}
		rows = append(rows, replayRow{ToolCall: tc, Before: before, After: after})
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		for _, r := range rows {
			_ = enc.Encode(r)
		}
		return ExitOK
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "BEFORE\tAFTER\tRULE\tTOOL\tTARGET")
	for _, r := range rows {
		target := r.ToolCall.Normalized.Command
		if target == "" && len(r.ToolCall.Normalized.Paths) > 0 {
			target = r.ToolCall.Normalized.Paths[0]
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Before, r.After.Decision, r.After.RuleID, r.ToolCall.Tool, truncate(target, 60))
	}
	_ = tw.Flush()
	fmt.Fprintf(stdout, "\n%d calls replayed, %d would be decided differently\n", len(entries), changed)
	return ExitOK
}

// fromOutcome maps what the agent was told back to a policy decision.
// Human answers (allow after approval, park) count as escalations.
func fromOutcome(o event.Outcome) policy.Decision {
	switch o {
	case event.OutcomeAllow:
		return policy.Allow
	case event.OutcomeDeny:
		return policy.Deny
	default:
		return policy.Escalate
	}
}

func loadReplay(file string, limit int) ([]audit.Entry, error) {
	var entries []audit.Entry
	if file == "" {
		dir, err := paths.Dir()
		if err != nil {
			return nil, err
		}
		store, err := audit.Open(paths.AuditDB(dir), nil)
		if err != nil {
			return nil, err
		}
		defer func() { _ = store.Close() }()
		rows, err := store.Rows(context.Background(), limit)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			var e audit.Entry
			if json.Unmarshal([]byte(r.Body), &e) == nil {
				e = withHumanDecisions(e)
				entries = append(entries, e)
			}
		}
		return entries, nil
	}

	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for line := 1; sc.Scan(); line++ {
		var e audit.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", file, line, err)
		}
		if e.ToolCall.Tool == "" { // a bare ToolCall rather than an audit entry
			if err := json.Unmarshal(sc.Bytes(), &e.ToolCall); err != nil {
				return nil, fmt.Errorf("%s:%d: %w", file, line, err)
			}
		}
		entries = append(entries, e)
	}
	if limit > 0 && len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	return entries, sc.Err()
}

// withHumanDecisions treats decisions made by a human or a grant as the
// escalations they were, so they do not show up as policy changes.
func withHumanDecisions(e audit.Entry) audit.Entry {
	if e.Decision.DecidedBy != event.DecidedByRules && e.Decision.DecidedBy != event.DecidedBySnapshot {
		e.Decision.Outcome = event.OutcomeAsk
	}
	return e
}
