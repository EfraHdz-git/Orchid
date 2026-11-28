package policy

import (
	"path"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// env carries what path matching needs to know about the call.
type env struct {
	cwd             string // slash-separated, cleaned
	home            string // slash-separated, cleaned
	caseInsensitive bool   // Windows file systems
}

// matchesCall applies a rule to a non-shell tool call as a whole.
func (r *Rule) matchesCall(tc *event.ToolCall, e *env) bool {
	m := &r.Match
	if m.Command != nil || !kindOK(m.Kind, tc.Kind) || !toolOK(m.Tool, tc.Tool) {
		return false
	}
	paths := tc.Normalized.Paths
	if len(m.Path) > 0 && !slices.ContainsFunc(paths, func(p string) bool { return e.pathMatches(m, p) }) {
		return false
	}
	if m.OutsideCwd && !slices.ContainsFunc(paths, e.outsideCwd) {
		return false
	}
	return true
}

// matchesCommand applies a rule to one simple command of a shell call.
func (r *Rule) matchesCommand(tc *event.ToolCall, c *Command, e *env) bool {
	m := &r.Match
	if m.OutsideCwd || !kindOK(m.Kind, event.KindShell) || !toolOK(m.Tool, tc.Tool) {
		return false
	}
	if c.RedirectOnly && (m.Command != nil || len(m.Path) == 0) {
		return false // redirect targets only answer path rules
	}
	if m.Command != nil && !m.Command.matches(c, r.Decision) {
		return false
	}
	if len(m.Path) > 0 && !slices.ContainsFunc(c.Paths, func(p string) bool { return e.pathMatches(m, p) }) {
		return false
	}
	return true
}

func kindOK(kinds []event.Kind, k event.Kind) bool {
	return len(kinds) == 0 || slices.Contains(kinds, k)
}

func toolOK(tools []string, t string) bool {
	return len(tools) == 0 || slices.Contains(tools, t)
}

// matches tests a command matcher. Arguments computed at run time cannot be
// checked, so for restrictive rules (escalate, deny) an unknown argument is
// treated as a possible match: "git push $FLAGS" escalates like "--force".
func (cm *CommandMatch) matches(c *Command, d Decision) bool {
	if !slices.ContainsFunc(cm.Program, func(p string) bool { return globFold(p, c.Program) }) {
		return false
	}
	unknownMatches := d != Allow && slices.ContainsFunc(c.Args, func(a Arg) bool { return !a.Literal })
	if len(cm.Subcommand) > 0 {
		sub, known := subcommand(c.Args)
		if (known && !slices.Contains(cm.Subcommand, sub)) || (!known && !unknownMatches) {
			return false
		}
	}
	if len(cm.FlagsAny) > 0 && !unknownMatches {
		flags := flagNames(c.Args)
		if !slices.ContainsFunc(cm.FlagsAny, func(f string) bool { return slices.Contains(flags, f) }) {
			return false
		}
	}
	if len(cm.ArgsAny) > 0 && !unknownMatches {
		hit := slices.ContainsFunc(c.Args, func(a Arg) bool {
			return slices.ContainsFunc(cm.ArgsAny, func(p string) bool { return globFold(p, a.Value) })
		})
		if !hit {
			return false
		}
	}
	return true
}

// subcommand returns the first non-flag argument; known is false when an
// argument computed at run time comes first.
func subcommand(args []Arg) (sub string, known bool) {
	for _, a := range args {
		if !a.Literal {
			return "", false
		}
		if !strings.HasPrefix(a.Value, "-") {
			return a.Value, true
		}
	}
	return "", true
}

// flagNames expands "-rf" to [r f] and "--force-with-lease=x" to
// [force-with-lease]. Arguments after "--" are not flags.
func flagNames(args []Arg) []string {
	var out []string
	for _, a := range args {
		v := a.Value
		switch {
		case !a.Literal || len(v) < 2 || v[0] != '-':
			continue
		case v == "--":
			return out
		case strings.HasPrefix(v, "--"):
			name, _, _ := strings.Cut(v[2:], "=")
			out = append(out, name)
		default:
			for _, ch := range v[1:] {
				out = append(out, string(ch))
			}
		}
	}
	return out
}

func globFold(pattern, s string) bool {
	ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(s))
	return err == nil && ok
}

// pathMatches tests p against the rule's path and path_not patterns.
// Patterns without a slash match the base name; others match the full path.
func (e *env) pathMatches(m *Matcher, p string) bool {
	full := e.resolve(p)
	return e.anyPattern(m.Path, full) && !e.anyPattern(m.PathNot, full)
}

func (e *env) anyPattern(patterns []string, full string) bool {
	base := path.Base(full)
	for _, pat := range patterns {
		target := base
		switch {
		case strings.HasPrefix(pat, "**/"):
			target = strings.TrimPrefix(full, "/") // "**/x" matches at any depth
		case strings.Contains(pat, "/"):
			pat, target = e.resolve(pat), full
		}
		if e.caseInsensitive {
			pat, target = strings.ToLower(pat), strings.ToLower(target)
		}
		if ok, err := doublestar.Match(pat, target); err == nil && ok {
			return true
		}
	}
	return false
}

func (e *env) outsideCwd(p string) bool {
	if e.cwd == "" {
		return false
	}
	full, cwd := e.resolve(p), e.cwd
	if e.caseInsensitive {
		full, cwd = strings.ToLower(full), strings.ToLower(cwd)
	}
	return full != cwd && !strings.HasPrefix(full, strings.TrimSuffix(cwd, "/")+"/")
}

// resolve expands "~", makes p absolute against cwd and cleans it.
func (e *env) resolve(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		p = e.home + p[1:]
	case !isAbs(p) && e.cwd != "":
		p = e.cwd + "/" + p
	}
	return path.Clean(p)
}

func isAbs(p string) bool {
	return strings.HasPrefix(p, "/") || len(p) >= 2 && p[1] == ':'
}

func slashClean(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(strings.ReplaceAll(p, `\`, "/"))
}
