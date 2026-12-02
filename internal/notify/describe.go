package notify

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/redact"
)

// Describe renders a request for a human in plain text. Everything passes
// through Redact first: this text leaves the machine (data class B).
func Describe(r approval.Request, machine string) string {
	tc := r.ToolCall
	what := tc.Normalized.Command
	if what == "" {
		what = strings.Join(append(append([]string{}, tc.Normalized.Paths...), tc.Normalized.URLs...), " ")
	}
	if what == "" {
		what = "(no target)"
	}
	project := filepath.Base(tc.Cwd)
	reason := r.Hit.Message
	if reason == "" {
		reason = "No rule covers this action."
	}
	rule := r.Hit.RuleID
	if rule == "" {
		rule = "policy default"
	}
	return Redact(fmt.Sprintf("%s on %s (%s) wants to run %s:\n%s\n\nWhy: %s\nRule: %s, tier %s\nRequest: %s",
		tc.Agent, machine, project, tc.Tool, truncate(what, 400), reason, rule, r.Hit.Tier, r.ID))
}

// DescribeLine is Describe as a single line, for channels such as WhatsApp
// templates that reject line breaks.
func DescribeLine(r approval.Request, machine string) string {
	tc := r.ToolCall
	what := tc.Normalized.Command
	if what == "" {
		what = strings.Join(append(append([]string{}, tc.Normalized.Paths...), tc.Normalized.URLs...), " ")
	}
	rule := r.Hit.RuleID
	if rule == "" {
		rule = "policy default"
	}
	return Redact(fmt.Sprintf("%s on %s (%s) wants to run %s: %s. Rule %s, tier %s. Request %s",
		tc.Agent, machine, filepath.Base(tc.Cwd), tc.Tool, truncate(strings.Join(strings.Fields(what), " "), 300), rule, r.Hit.Tier, r.ID))
}

// Redact masks credentials that commonly appear in commands.
func Redact(s string) string { return redact.String(s) }

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}
