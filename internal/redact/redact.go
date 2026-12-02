// Package redact masks credentials in text before it leaves the machine.
package redact

import "regexp"

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PWD|CREDENTIALS?))(\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`),
	regexp.MustCompile(`(?i)(authorization:\s*(?:bearer|basic)\s+)\S+`),
	regexp.MustCompile(`\b(?:sk|pk|rk)-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`),
}

// String masks credentials that commonly appear in commands and prompts.
func String(s string) string {
	s = secretPatterns[0].ReplaceAllString(s, "$1$2***")
	s = secretPatterns[1].ReplaceAllString(s, "$1***")
	for _, re := range secretPatterns[2 : len(secretPatterns)-1] {
		s = re.ReplaceAllString(s, "***")
	}
	return secretPatterns[len(secretPatterns)-1].ReplaceAllString(s, "://***@")
}
