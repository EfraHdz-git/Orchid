package codex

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

var now = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func parse(t *testing.T, payload string) *event.ToolCall {
	t.Helper()
	tc, err := Parse(strings.NewReader(payload), now)
	if err != nil {
		t.Fatal(err)
	}
	return tc
}

const patch = `*** Begin Patch
*** Update File: src/app.go
@@
-a
+b
*** Add File: .env
+KEY=1
*** Delete File: old.txt
*** Update File: a.go
*** Move to: b.go
*** End Patch`

func TestParse(t *testing.T) {
	cases := []struct {
		payload string
		kind    event.Kind
		check   func(event.Normalized) bool
	}{
		{`{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"/r","tool_input":{"command":"ls; git push -f"}}`,
			event.KindShell, func(n event.Normalized) bool { return n.Command == "ls; git push -f" }},
		{`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":["bash","-lc","rm -rf build"]}}`,
			event.KindShell, func(n event.Normalized) bool { return n.Command == "bash -lc rm -rf build" }},
		{`{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{"command":` + jsonString(patch) + `}}`,
			event.KindFileWrite, func(n event.Normalized) bool {
				return slices.Equal(n.Paths, []string{"src/app.go", ".env", "old.txt", "a.go", "b.go"})
			}},
		{`{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{"command":"not a patch"}}`,
			event.KindOther, nil},
		{`{"hook_event_name":"PreToolUse","tool_name":"mcp__github__create_pr","tool_input":{}}`, event.KindMCP, nil},
		{`{"hook_event_name":"PreToolUse","tool_name":"spawn_agent","tool_input":{}}`, event.KindSpawnAgent, nil},
		{`{"hook_event_name":"PreToolUse","tool_name":"update_plan","tool_input":{}}`, event.KindOther, nil},
	}
	for _, c := range cases {
		tc := parse(t, c.payload)
		if tc.Kind != c.kind || (c.check != nil && !c.check(tc.Normalized)) || tc.Agent != event.AgentCodex {
			t.Errorf("%s: kind=%s normalized=%+v agent=%s", c.payload, tc.Kind, tc.Normalized, tc.Agent)
		}
	}
	if _, err := Parse(strings.NewReader(`{"hook_event_name":"Stop"}`), now); !errors.Is(err, ErrNotGated) {
		t.Errorf("Stop: %v", err)
	}
	if _, err := Parse(strings.NewReader(`garbage`), now); err == nil {
		t.Error("garbage accepted")
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// The critical property: nothing renders as "ask" (Codex runs the tool on
// an unsupported ask), and allow writes nothing.
func TestRenderNeverAsks(t *testing.T) {
	for _, o := range []event.Outcome{event.OutcomeAsk, event.OutcomeDeny, event.OutcomePark, "bogus"} {
		var b bytes.Buffer
		if err := Render(&b, &event.Decision{Outcome: o, Reason: "r"}); err != nil {
			t.Fatal(err)
		}
		var out hookOutput
		if err := json.Unmarshal(b.Bytes(), &out); err != nil || out.HookSpecificOutput.PermissionDecision != "deny" ||
			out.HookSpecificOutput.HookEventName != "PreToolUse" || out.HookSpecificOutput.PermissionDecisionReason != "r" {
			t.Errorf("%s rendered %q", o, b.String())
		}
	}
	for _, d := range []*event.Decision{nil, {Outcome: event.OutcomeAllow}} {
		var b bytes.Buffer
		if err := Render(&b, d); err != nil || b.Len() != 0 {
			t.Errorf("%+v rendered %q, want nothing", d, b.String())
		}
	}
}
