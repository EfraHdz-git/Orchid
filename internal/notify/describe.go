package notify

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/approval"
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

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PWD|CREDENTIALS?))(\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`),
	regexp.MustCompile(`(?i)(authorization:\s*(?:bearer|basic)\s+)\S+`),
	regexp.MustCompile(`\b(?:sk|pk|rk)-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`),
}

// Redact masks credentials that commonly appear in commands.
func Redact(s string) string {
	s = secretPatterns[0].ReplaceAllString(s, "$1$2***")
	s = secretPatterns[1].ReplaceAllString(s, "$1***")
	for _, re := range secretPatterns[2 : len(secretPatterns)-1] {
		s = re.ReplaceAllString(s, "***")
	}
	return secretPatterns[len(secretPatterns)-1].ReplaceAllString(s, "://***@")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}
