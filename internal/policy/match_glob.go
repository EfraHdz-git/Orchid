package policy

import (
	"path"
	"strings"
)

// Matching a shell wildcard (or a path with run-time parts) against a
// policy path pattern asks whether the two patterns can name the same file.
// Exact intersection would flag "*.go" against "id_rsa*" (the file
// "id_rsa.go"), so this uses a narrower, practical test: one pattern must
// match a simple concrete instance of the other ("*.pem" -> "x.pem",
// "id_rsa*" -> "id_rsa"). That catches ".en*", ".e?v", "~/.ss*/config" and
// "*.pe?" without flagging ordinary globs such as "src/*.ts".

const maxGlobSegments = 64

// globMayMatch reports whether a path glob may name a file the matcher's
// path patterns protect. Base-name patterns are only compared when the
// glob's last segment has a literal character ("config/*" names nothing in
// particular). path_not excludes the glob only when every expansion would be
// excluded.
func (e *env) globMayMatch(m *Matcher, g PathGlob) bool {
	full := e.resolve(g.Pattern)
	if e.caseInsensitive {
		full = strings.ToLower(full)
	}
	base := path.Base(full)
	gsegs := segments(full)
	hit := false
	for _, pat := range m.Path {
		if e.caseInsensitive {
			pat = strings.ToLower(pat)
		}
		switch {
		case strings.HasPrefix(pat, "**/"):
			hit = segsMeet(gsegs, segments(pat), g.MatchesDot)
		case strings.Contains(pat, "/"):
			resolved := e.resolve(pat)
			if e.caseInsensitive {
				resolved = strings.ToLower(resolved)
			}
			hit = segsMeet(gsegs, segments(resolved), g.MatchesDot)
		default:
			hit = hasLiteral(base) && segMeet(base, pat, g.MatchesDot)
		}
		if hit {
			break
		}
	}
	return hit && !e.anyPattern(m.PathNot, full)
}

func segments(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// segsMeet matches two segment lists where "**" in either one stands for
// any number of segments.
func segsMeet(g, p []string, dot bool) bool {
	if len(g) > maxGlobSegments || len(p) > maxGlobSegments {
		return true // absurd input: assume the worst
	}
	memo := map[[2]int]int8{}
	var rec func(i, j int) bool
	rec = func(i, j int) bool {
		key := [2]int{i, j}
		if v, ok := memo[key]; ok {
			return v > 0
		}
		var r bool
		switch {
		case j < len(p) && p[j] == "**":
			r = rec(i, j+1) || (i < len(g) && rec(i+1, j))
		case i < len(g) && g[i] == "**":
			r = rec(i+1, j) || (j < len(p) && rec(i, j+1))
		case i == len(g) || j == len(p):
			r = i == len(g) && j == len(p)
		default:
			r = segMeet(g[i], p[j], dot) && rec(i+1, j+1)
		}
		memo[key] = -1
		if r {
			memo[key] = 1
		}
		return r
	}
	return rec(0, 0)
}

// segMeet reports whether glob segment g and pattern segment p may name the
// same file name. Unless dot is set, a wildcard at the start of g does not
// match a leading ".", as in bash.
func segMeet(g, p string, dot bool) bool {
	gWild := g != "" && strings.ContainsRune("*?[", rune(g[0]))
	for _, c := range concretize(p) {
		if !dot && gWild && strings.HasPrefix(c, ".") {
			continue
		}
		if ok, err := path.Match(g, c); err == nil && ok {
			return true
		}
	}
	for _, c := range concretize(g) {
		if ok, err := path.Match(p, c); err == nil && ok {
			return true
		}
	}
	return false
}

// concretize returns simple instances of a pattern: every "*" empty, and
// every "*" as "x"; "?" becomes "x" and a bracket class its first member.
func concretize(p string) []string {
	var short, long strings.Builder
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '*':
			long.WriteByte('x')
		case '?':
			short.WriteByte('x')
			long.WriteByte('x')
		case '[':
			end := strings.IndexByte(p[i+1:], ']')
			if end < 0 {
				short.WriteByte(c)
				long.WriteByte(c)
				continue
			}
			class := p[i+1 : i+1+end]
			member := byte('x')
			if class != "" && class[0] != '!' && class[0] != '^' && class[0] != '\\' {
				member = class[0]
			}
			short.WriteByte(member)
			long.WriteByte(member)
			i += end + 1
		case '\\':
			if i+1 < len(p) {
				i++
			}
			short.WriteByte(p[i])
			long.WriteByte(p[i])
		default:
			short.WriteByte(c)
			long.WriteByte(c)
		}
	}
	return []string{short.String(), long.String()}
}
