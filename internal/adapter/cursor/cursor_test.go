package cursor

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
		tool    string
		kind    event.Kind
		check   func(*event.ToolCall) bool
	}{
		{`{"hook_event_name":"beforeShellExecution","conversation_id":"c1","command":"git push -f","cwd":"/r"}`,
			"Shell", event.KindShell, func(tc *event.ToolCall) bool { return tc.Normalized.Command == "git push -f" && tc.Cwd == "/r" }},
		{`{"hook_event_name":"beforeMCPExecution","tool_name":"create_pr","mcp_server_name":"github","tool_input":{"x":1}}`,
			"mcp__github__create_pr", event.KindMCP, nil},
		{`{"hook_event_name":"beforeMCPExecution","tool_name":"x"}`, "mcp__unknown__x", event.KindMCP, nil},
		{`{"hook_event_name":"beforeReadFile","file_path":"/r/.env","content":"SECRET=1","workspace_roots":["/r"]}`,
			"Read", event.KindFileRead, func(tc *event.ToolCall) bool {
				return slices.Equal(tc.Normalized.Paths, []string{"/r/.env"}) && tc.Input == nil && tc.Cwd == "/r"
			}},
		{`{"hook_event_name":"preToolUse","tool_name":"Write","tool_input":{"file_path":"/r/a.go"}}`,
			"Write", event.KindFileWrite, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.Paths, []string{"/r/a.go"}) }},
		{`{"hook_event_name":"preToolUse","tool_name":"Grep","cwd":"/r","tool_input":{"pattern":"k","glob":"*.pem"}}`,
			"Grep", event.KindFileRead, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.Paths, []string{"/r/*.pem"}) }},
		{`{"hook_event_name":"preToolUse","tool_name":"Task","tool_input":{}}`, "Task", event.KindSpawnAgent, nil},
		{`{"hook_event_name":"preToolUse","tool_name":"Delete","tool_input":{"target":"/r/.env"}}`,
			"Delete", event.KindFileWrite, func(tc *event.ToolCall) bool { return slices.Equal(tc.Normalized.Paths, []string{"/r/.env"}) }},
		// A target Owlid cannot read must not be allowed as a plain write.
		{`{"hook_event_name":"preToolUse","tool_name":"Delete","tool_input":{"blob":"/r/.env"}}`, "Delete", event.KindOther, nil},
	}
	for _, c := range cases {
		tc, err := Parse(strings.NewReader(c.payload), now)
		if err != nil {
			t.Fatalf("%s: %v", c.payload, err)
		}
		if tc.Tool != c.tool || tc.Kind != c.kind || tc.Agent != event.AgentCursor || (c.check != nil && !c.check(tc)) {
			t.Errorf("%s: got %+v", c.payload, tc)
		}
	}
	if _, err := Parse(strings.NewReader(`{"hook_event_name":"afterFileEdit"}`), now); !errors.Is(err, ErrNotGated) {
		t.Errorf("afterFileEdit: %v", err)
	}
}

func TestRenderAlwaysDecides(t *testing.T) {
	shell := &event.ToolCall{Agent: event.AgentCursor, Kind: event.KindShell}
	write := &event.ToolCall{Agent: event.AgentCursor, Kind: event.KindFileWrite}
	ask := &event.Decision{Outcome: event.OutcomeAsk, Reason: "why"}
	cases := []struct {
		tc   *event.ToolCall
		d    *event.Decision
		want string
	}{
		{shell, nil, "ask"},
		{write, nil, "allow"},
		{shell, &event.Decision{Outcome: event.OutcomeAllow}, "allow"},
		{shell, ask, "deny"}, // --force mode runs an "ask": never sent for escalations
		{write, ask, "deny"},
		{shell, &event.Decision{Outcome: event.OutcomeDeny, Reason: "why"}, "deny"},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		if err := Render(&buf, c.tc, c.d); err != nil {
			t.Fatal(err)
		}
		var out hookOutput
		if err := json.Unmarshal(buf.Bytes(), &out); err != nil || out.Permission != c.want {
			t.Errorf("%v %+v: %s", c.tc.Kind, c.d, buf.String())
		}
		if c.d != nil && c.want != "allow" && out.AgentMessage != "why" {
			t.Errorf("reason lost: %s", buf.String())
		}
	}
}
