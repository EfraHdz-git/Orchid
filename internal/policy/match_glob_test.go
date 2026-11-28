package policy

import (
	"slices"
	"testing"
)

func TestConcretize(t *testing.T) {
	cases := map[string][]string{
		"*.pem":    {".pem", "x.pem"},
		"id_rsa*":  {"id_rsa", "id_rsax"},
		".e?v":     {".exv", ".exv"},
		".[e]nv":   {".env", ".env"},
		"[!a]b":    {"xb", "xb"},
		`a\*b`:     {"a*b", "a*b"},
		"[unclose": {"[unclose", "[unclose"},
	}
	for p, want := range cases {
		if got := concretize(p); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", p, got, want)
		}
	}
}

func TestSegMeet(t *testing.T) {
	cases := []struct {
		g, p string
		dot  bool
		want bool
	}{
		{".en*", ".env", false, true},
		{"*.pe?", "*.pem", false, true},
		{"server.p*", "*.pem", false, false}, // known gap of the concrete-instance test
		{"*.go", "id_rsa*", false, false},
		{"*.go", "*.pem", false, false},
		{"*.json", "credentials.json", false, true},
		{"*env", ".env", false, false}, // bash: a leading wildcard skips dot files
		{"*env", ".env", true, true},   // a run-time value or dotglob does not
		{"?env", ".env", false, false},
		{".*", ".env", false, true},
		{"id*", "id_rsa*", false, true},
		{"[", ".env", false, false}, // invalid pattern never matches
	}
	for _, c := range cases {
		if got := segMeet(c.g, c.p, c.dot); got != c.want {
			t.Errorf("segMeet(%q, %q, dot=%v) = %v, want %v", c.g, c.p, c.dot, got, c.want)
		}
	}
}

func TestSegsMeet(t *testing.T) {
	cases := []struct {
		g, p string
		want bool
	}{
		{"/home/dev/.ss*/config", "/home/dev/.ssh/**", true},
		{"/home/dev/*/config", "/home/dev/.ssh/**", false},
		{"/home/**/hooks/x", "**/.git/hooks/**", true},
		{"/repo/src/*.go", "/home/dev/.ssh/**", false},
		{"/home/dev/.ssh", "/home/dev/.ssh/**", true},
		{"/a/b", "/a/b/c", false},
	}
	for _, c := range cases {
		if got := segsMeet(segments(c.g), segments(c.p), false); got != c.want {
			t.Errorf("segsMeet(%q, %q) = %v, want %v", c.g, c.p, got, c.want)
		}
	}
	long := make([]string, maxGlobSegments+1)
	if !segsMeet(long, []string{"x"}, false) {
		t.Error("absurdly deep paths must be assumed to match")
	}
}

func TestGlobMayMatch(t *testing.T) {
	e := &env{cwd: "/repo", home: "/home/dev"}
	m := &Matcher{Path: []string{".env", ".env.*", "~/.ssh/**"}, PathNot: []string{"*.example"}}
	cases := []struct {
		g    PathGlob
		want bool
	}{
		{PathGlob{Pattern: ".en*"}, true},
		{PathGlob{Pattern: ".env.*"}, true},
		{PathGlob{Pattern: ".env.*.example"}, false}, // every expansion is excluded
		{PathGlob{Pattern: "config/*"}, false},       // names nothing in particular
		{PathGlob{Pattern: "~/.ss*/x"}, true},
		{PathGlob{Pattern: "*env"}, false},
		{PathGlob{Pattern: "*env", MatchesDot: true}, true},
	}
	for _, c := range cases {
		if got := e.globMayMatch(m, c.g); got != c.want {
			t.Errorf("%+v: got %v, want %v", c.g, got, c.want)
		}
	}
	ci := &env{cwd: "C:/Repo", home: "C:/Users/dev", caseInsensitive: true}
	if !ci.globMayMatch(m, PathGlob{Pattern: `.EN*`}) || !ci.globMayMatch(m, PathGlob{Pattern: `~\.SS*\x`}) {
		t.Error("case-insensitive file systems must match regardless of case")
	}
}

func TestHasLiteral(t *testing.T) {
	cases := map[string]bool{"*": false, "./*": false, "*/*": false, "?[]": false, "../*": false,
		".*": true, "*.go": true, "a": true, "$": true}
	for p, want := range cases {
		if got := hasLiteral(p); got != want {
			t.Errorf("hasLiteral(%q) = %v, want %v", p, got, want)
		}
	}
}
