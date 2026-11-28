package policy

import "strings"

// sed and awk are read-only tools in the built-in pack, but their scripts
// can run commands (sed "e", s///e; awk system() and pipes) and read or
// write files the policy never sees (sed r/w, awk getline). These scanners
// find those features; anything they cannot read escalates.

const sedRunsReason = "sed script can run commands or read and write files (e, r, w), or cannot be analyzed"

// sedRisk returns a reason when a sed invocation may run commands or touch
// files outside its arguments.
func sedRisk(args []Arg) string {
	var scripts []Arg
	explicit := false
	for i := 0; i < len(args); i++ {
		x := args[i]
		v := x.Value
		switch {
		case x.exact() && v == "--sandbox":
			return "" // GNU sed rejects e, r and w in sandbox mode
		case !x.exact() && !explicit && len(scripts) == 0:
			return sedRunsReason // the script (or a flag) is computed at run time
		case !x.exact():
			continue
		case v == "-f" || strings.HasPrefix(v, "--file"):
			return sedRunsReason // script in a file
		case v == "-e" || v == "--expression":
			explicit = true
			if i+1 < len(args) {
				scripts = append(scripts, args[i+1])
				i++
			}
		case strings.HasPrefix(v, "--expression="):
			explicit = true
			scripts = append(scripts, Arg{Value: v[len("--expression="):], Literal: true})
		case strings.HasPrefix(v, "--"):
			if v == "--line-length" {
				i++
			}
		case isShortFlagCluster(v):
			consumed, script, risky := sedCluster(v[1:])
			if risky {
				return sedRunsReason
			}
			if script != nil {
				explicit = true
				if *script == "" && i+1 < len(args) {
					scripts = append(scripts, args[i+1])
					i++
				} else if *script != "" {
					scripts = append(scripts, Arg{Value: *script, Literal: true})
				}
			} else if consumed && i+1 < len(args) {
				i++
			}
		case !explicit && len(scripts) == 0:
			scripts = append(scripts, x)
		}
	}
	for _, s := range scripts {
		if !s.exact() || sedScriptRisky(s.Value) {
			return sedRunsReason
		}
	}
	return ""
}

// sedCluster parses a short option cluster such as "ne" or "i.bak". It
// reports whether the next argument is consumed as a value, the attached
// script for -e (empty when it is the next argument), and -f.
func sedCluster(c string) (consumed bool, script *string, risky bool) {
	for i := 0; i < len(c); i++ {
		switch c[i] {
		case 'i':
			return false, nil, false // the rest is a backup suffix
		case 'e':
			rest := c[i+1:]
			return false, &rest, false
		case 'f':
			return false, nil, true
		case 'l':
			return i+1 == len(c), nil, false
		}
	}
	return false, nil, false
}

// sedScriptRisky scans a sed script for the e, r, R, w and W commands and
// the e and w flags of s. It is conservative: unusual syntax counts as risky.
func sedScriptRisky(s string) bool {
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case strings.IndexByte(" \t\n;{}!,~+$0123456789", c) >= 0:
			i++
			continue
		case c == '/':
			i = skipModifiers(s, skipDelimited(s, i+1, '/'))
			continue
		case c == '\\':
			if i+1 >= len(s) {
				return true
			}
			i = skipModifiers(s, skipDelimited(s, i+2, s[i+1]))
			continue
		case c == '#' || c == ':' || c == 'a' || c == 'i' || c == 'c' || c == 'b' || c == 't' || c == 'T' || c == 'v':
			i = skipLine(s, i+1, c != '#' && c != 'a' && c != 'i' && c != 'c')
			continue
		case c == 'e' || c == 'r' || c == 'R' || c == 'w' || c == 'W':
			return true
		case c == 's' || c == 'y':
			if i+1 >= len(s) {
				return true
			}
			d := s[i+1]
			if d == '\\' || d == '\n' {
				return true
			}
			i = skipDelimited(s, skipDelimited(s, i+2, d), d)
			if c == 's' {
				for i < len(s) && strings.IndexByte("gpiImM0123456789", s[i]) >= 0 {
					i++
				}
				if i < len(s) && (s[i] == 'e' || s[i] == 'w') {
					return true
				}
			}
			continue
		case strings.IndexByte("pdDnNgGhHxlLqQzFP=", c) >= 0:
			i++
			continue
		}
		return true // something this scanner does not know
	}
	return false
}

// skipDelimited returns the index just past the next unescaped d.
func skipDelimited(s string, i int, d byte) int {
	for ; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case d:
			return i + 1
		}
	}
	return len(s)
}

func skipModifiers(s string, i int) int {
	for i < len(s) && (s[i] == 'I' || s[i] == 'M') {
		i++
	}
	return i
}

// skipLine skips to the end of the line, or also to ";" for labels.
func skipLine(s string, i int, semicolon bool) int {
	for ; i < len(s); i++ {
		if s[i] == '\n' || (semicolon && s[i] == ';') {
			return i + 1
		}
	}
	return len(s)
}

const awkRunsReason = "awk program can run commands (system, pipes) or read files with getline"

// awkRisk returns a reason when an awk program may run commands. Programs
// in files (-f) are treated like scripts and left to the rules.
func awkRisk(args []Arg) string {
	for i := 0; i < len(args); i++ {
		x := args[i]
		v := x.Value
		switch {
		case !x.exact():
			return awkRunsReason // the program (or a flag) is computed at run time
		case v == "-f" || v == "--file" || strings.HasPrefix(v, "-f") || strings.HasPrefix(v, "--file="):
			return ""
		case v == "-e" || v == "--source" || v == "-l" || v == "--load" || strings.HasPrefix(v, "--source="):
			return awkRunsReason
		case v == "-F" || v == "-v" || v == "--assign" || v == "--field-separator":
			i++
		case v == "--":
			if i+1 < len(args) && args[i+1].exact() && !awkProgramRisky(args[i+1].Value) {
				return ""
			}
			return awkRunsReason
		case strings.HasPrefix(v, "-") && v != "-":
			continue
		default:
			if awkProgramRisky(v) {
				return awkRunsReason
			}
			return ""
		}
	}
	return ""
}

func awkProgramRisky(p string) bool {
	var b strings.Builder
	inString := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case inString && c == '\\':
			i++
		case c == '"':
			inString = !inString
		case !inString:
			b.WriteByte(c)
		}
	}
	code := strings.ReplaceAll(b.String(), "||", "")
	return strings.Contains(code, "|") || strings.Contains(code, "system") ||
		strings.Contains(code, "getline") || strings.Contains(code, "@load")
}
