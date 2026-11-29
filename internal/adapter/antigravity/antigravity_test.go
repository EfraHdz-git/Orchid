package antigravity

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func TestParse(t *testing.T) {
	cases := []struct {
		payload string
		kind    event.Kind
		check   func(*event.ToolCall) bool
	}{
		{`{"conversationId":"c1","workspacePaths":["/w"],"toolCall":{"name":"run_command","args":{"CommandLine":"git push -f","Cwd":"/w/sub"}}}`,
			event.KindShell, func(tc *event.ToolCall) bool {
				// The agent-chosen Cwd becomes an explicit cd; policy runs from the workspace.
				return strings.HasSuffix(tc.Normalized.Command, "git push -f") && strings.Contains(tc.Normalized.Command, "'/w/sub'") &&
					tc.Cwd == "/w" && tc.SessionID == "c1"
			}},
		{`{"workspacePaths":["/w"],"toolCall":{"name":"view_file","args":{"AbsolutePath":"/w/.env"}}}`,
			event.KindFileRead, func(tc *event.ToolCall) bool {
				return slices.Equal(tc.Normalized.Paths, []string{"/w/.env"}) && tc.Cwd == "/w"
			}},
		{`{"toolCall":{"name":"replace_file_content","args":{"TargetFile":"/w/a.go"}}}`,
			event.KindFileWrite, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.Paths, []string{"/w/a.go"}) }},
		{`{"toolCall":{"name":"find_by_name","args":{"SearchDirectory":"/w/","Pattern":"*.pem"}}}`,
			event.KindFileRead, func(tc *event.ToolCall) bool {
				return slices.Equal(tc.Normalized.Paths, []string{"/w/", "/w/*.pem"})
			}},
		{`{"toolCall":{"name":"read_url_content","args":{"Url":"https://x.test"}}}`,
			event.KindWeb, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.URLs, []string{"https://x.test"}) }},
		// Live names (agy 1.5.20), which differ from the docs.
		{`{"toolCall":{"name":"read_file","args":{"Path":"C:\\tmp\\.env"}}}`,
			event.KindFileRead, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.Paths, []string{`C:\tmp\.env`}) }},
		{`{"toolCall":{"name":"write_file","args":{"Path":"/h/.owlid/x","Content":"t"}}}`,
			event.KindFileWrite, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.Paths, []string{"/h/.owlid/x"}) }},
		{`{"toolCall":{"name":"brand_new_tool","args":{"FilePath":"/h/.env"}}}`, event.KindFileWrite, nil},
		// Argument names are matched without case; an unreadable target is
		// downgraded to KindOther so the policy default (escalate) decides.
		{`{"toolCall":{"name":"write_file","args":{"path":"/w/.env"}}}`,
			event.KindFileWrite, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.Paths, []string{"/w/.env"}) }},
		{`{"toolCall":{"name":"move_file","args":{"Source":"/w/a","Destination":"/h/.owlid/b"}}}`,
			event.KindFileWrite, func(tc *event.ToolCall) bool { return len(tc.Normalized.Paths) == 2 }},
		{`{"toolCall":{"name":"run_command","args":{"Command":"git push --force"}}}`,
			event.KindShell, func(tc *event.ToolCall) bool { return tc.Normalized.Command == "git push --force" }},
		{`{"toolCall":{"name":"write_file","args":{"Blob":"/w/.env"}}}`, event.KindOther, nil},
		{`{"toolCall":{"name":"run_command","args":{"Script":"rm -rf /"}}}`, event.KindOther, nil},
		{`{"toolCall":{"name":"invoke_subagent","args":{}}}`, event.KindSpawnAgent, nil},
		{`{"toolCall":{"name":"something_new","args":{}}}`, event.KindOther, nil},
	}
	for _, c := range cases {
		tc, err := Parse(strings.NewReader(c.payload), now)
		if err != nil {
			t.Fatalf("%s: %v", c.payload, err)
		}
		if tc.Kind != c.kind || tc.Agent != event.AgentAntigravity || (c.check != nil && !c.check(tc)) {
			t.Errorf("%s: got %+v", c.payload, tc)
		}
	}
	if _, err := Parse(strings.NewReader(`{"conversationId":"c1"}`), now); !errors.Is(err, ErrNotGated) {
		t.Errorf("no tool call: %v", err)
	}
}

func TestRender(t *testing.T) {
	tc := &event.ToolCall{Agent: event.AgentAntigravity, Kind: event.KindShell}
	cases := []struct {
		d    *event.Decision
		want string
	}{
		{nil, "allow"},
		{&event.Decision{Outcome: event.OutcomeAllow}, "auto_approve"},
		{&event.Decision{Outcome: event.OutcomeAsk, Reason: "why"}, "deny"}, // skip-permissions mode runs a force_ask
		{&event.Decision{Outcome: event.OutcomeDeny, Reason: "why"}, "deny"},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		if err := Render(&buf, tc, c.d); err != nil {
			t.Fatal(err)
		}
		var out hookOutput
		if err := json.Unmarshal(buf.Bytes(), &out); err != nil || out.Decision != c.want {
			t.Errorf("%+v: %s", c.d, buf.String())
		}
		if c.d != nil && c.d.Outcome != event.OutcomeAllow && out.Reason != "why" {
			t.Errorf("reason lost: %s", buf.String())
		}
	}
}
