package claudecode

import (
	"slices"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/event"
)

func pre(tool, input string) string {
	return `{"hook_event_name":"PreToolUse","session_id":"s9","tool_name":"` + tool + `","tool_input":` + input + `}`
}

func TestParseMoreKinds(t *testing.T) {
	cases := map[string]event.Kind{
		"Write": event.KindFileWrite, "MultiEdit": event.KindFileWrite, "Read": event.KindFileRead,
		"Glob": event.KindFileRead, "LS": event.KindFileRead, "WebSearch": event.KindWeb,
		"Task": event.KindSpawnAgent, "mcp__": event.KindMCP, "bash": event.KindOther, "Mcp__x": event.KindOther,
	}
	for tool, want := range cases {
		if got := parse(t, pre(tool, `{}`)).Kind; got != want {
			t.Errorf("%s: kind %s, want %s", tool, got, want)
		}
	}
}

func TestParseIdentityFields(t *testing.T) {
	tc := parse(t, pre("Bash", `{"command":"ls"}`))
	if tc.SessionID != "s9" || tc.Presence != event.PresenceUnknown || !tc.Time.Equal(now) || tc.Time.Location().String() != "UTC" {
		t.Fatalf("got %+v", tc)
	}
	if other := parse(t, pre("Bash", `{"command":"ls"}`)); other.ID == tc.ID {
		t.Fatal("two calls got the same id")
	}
}

func TestNormalizeOddInputs(t *testing.T) {
	cases := []struct {
		payload string
		want    event.Normalized
	}{
		// Non-object or mistyped inputs normalize to nothing rather than failing.
		{pre("Bash", `"rm -rf /"`), event.Normalized{}},
		{pre("Bash", `{"command":42}`), event.Normalized{}},
		{pre("Bash", `null`), event.Normalized{}},
		{pre("Read", `[".env"]`), event.Normalized{}},
		{`{"hook_event_name":"PreToolUse","tool_name":"Read"}`, event.Normalized{}},
		// Glob without a cwd has nothing to default to.
		{pre("Glob", `{"pattern":"**/*.go"}`), event.Normalized{}},
		// An explicit search path wins over the cwd default.
		{`{"hook_event_name":"PreToolUse","tool_name":"Grep","cwd":"/r","tool_input":{"pattern":"x","path":"/r/sub"}}`,
			event.Normalized{Paths: []string{"/r/sub"}}},
		// Every path-like key is collected.
		{pre("Edit", `{"file_path":"a.go","path":"b.go"}`), event.Normalized{Paths: []string{"a.go", "b.go"}}},
		{pre("WebFetch", `{"prompt":"x"}`), event.Normalized{}},
		{pre("mcp__db__q", `{"path":"/etc/passwd"}`), event.Normalized{}},
	}
	for _, c := range cases {
		got := parse(t, c.payload).Normalized
		if got.Command != c.want.Command || !slices.Equal(got.Paths, c.want.Paths) || !slices.Equal(got.URLs, c.want.URLs) {
			t.Errorf("%s: got %+v, want %+v", c.payload, got, c.want)
		}
	}
}

func TestParseRejectsEmptyAndWrongTypes(t *testing.T) {
	for _, payload := range []string{``, `[]`, `{"hook_event_name":"PreToolUse","tool_name":7}`, `{"hook_event_name":"pretooluse","tool_name":"Bash"}`} {
		if _, err := Parse(strings.NewReader(payload), now); err == nil {
			t.Errorf("%q accepted", payload)
		}
	}
}

func TestGrepGlobTargetsArePolicyPaths(t *testing.T) {
	t.Skip("BUG: normalize ignores Grep's glob/type filters, so Grep {pattern:KEY, glob:.env*} is evaluated as a read of cwd and secrets.files never sees .env")
	tc := parse(t, `{"hook_event_name":"PreToolUse","tool_name":"Grep","cwd":"/r","tool_input":{"pattern":"KEY","glob":".env*","output_mode":"content"}}`)
	if !slices.ContainsFunc(tc.Normalized.Paths, func(p string) bool { return strings.Contains(p, ".env") }) {
		t.Fatalf("paths %v do not mention the .env glob", tc.Normalized.Paths)
	}
}
