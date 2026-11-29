// Package cursor translates Cursor agent hooks to Owlid's canonical events
// and back.
//
// Contract (cursor.com/docs/agent/hooks, read 2026-11-29; live-validated with
// the agent CLI the same day): hooks.json is {"version": 1, "hooks": {event:
// [{command, timeout (seconds), failClosed, matcher}]}}. Owlid registers
// beforeShellExecution, beforeMCPExecution, beforeReadFile and preToolUse
// (Write|Delete|Grep|Task), always with failClosed, under which a crash,
// timeout or empty output blocks the action. So this adapter ALWAYS prints a
// decision.
//
// Verified live (2026-11-29, Cursor agent CLI): in --force ("run
// everything") mode Cursor treats a hook's "ask" as approval and runs the
// command, and the hook input does not say which mode is active. So an
// escalation is never sent as "ask": the daemon parks it for `owlid approve`
// or the UI, and the agent is told to stop. "ask" is used only when Owlid has
// no opinion (daemon down, no critical rule), which is exactly Cursor's
// behavior without Owlid.
package cursor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// Events Owlid registers for.
const (
	EventShell = "beforeShellExecution"
	EventMCP   = "beforeMCPExecution"
	EventRead  = "beforeReadFile"
	EventTool  = "preToolUse"
)

// ErrNotGated means the payload is an event this adapter does not gate.
var ErrNotGated = errors.New("not a gated Cursor event")

type hookInput struct {
	Event          string          `json:"hook_event_name"`
	ConversationID string          `json:"conversation_id"`
	WorkspaceRoots []string        `json:"workspace_roots"`
	Cwd            string          `json:"cwd"`
	Command        string          `json:"command"`
	FilePath       string          `json:"file_path"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	MCPServer      string          `json:"mcp_server_name"`
}

// Parse reads a Cursor hook payload and returns the canonical tool call.
func Parse(r io.Reader, now time.Time) (*event.ToolCall, error) {
	var in hookInput
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return nil, fmt.Errorf("decode hook input: %w", err)
	}
	tc := &event.ToolCall{
		ID:        event.NewID(now),
		Time:      now.UTC(),
		Agent:     event.AgentCursor,
		SessionID: in.ConversationID,
		Cwd:       in.Cwd,
		Presence:  event.PresenceUnknown,
	}
	if tc.Cwd == "" && len(in.WorkspaceRoots) > 0 {
		tc.Cwd = in.WorkspaceRoots[0]
	}
	switch in.Event {
	case EventShell:
		tc.Tool, tc.Kind = "Shell", event.KindShell
		tc.Normalized.Command = in.Command
		if runtime.GOOS == "windows" {
			tc.Normalized.Shell = "powershell"
		}
	case EventMCP:
		if in.MCPServer == "" {
			// Cursor's guidance: treat a missing server name as suspicious.
			tc.Tool, tc.Kind = "mcp__unknown__"+in.ToolName, event.KindMCP
		} else {
			tc.Tool, tc.Kind = "mcp__"+in.MCPServer+"__"+in.ToolName, event.KindMCP
		}
		tc.Input = in.ToolInput
	case EventRead:
		// The payload carries the whole file: never keep it (it is class A,
		// and large files would exceed the IPC message limit).
		tc.Tool, tc.Kind = "Read", event.KindFileRead
		tc.Normalized.Paths = []string{in.FilePath}
	case EventTool:
		var input map[string]any
		_ = json.Unmarshal(in.ToolInput, &input)
		tc.Tool, tc.Input = in.ToolName, in.ToolInput
		tc.Kind = kindOf(in.ToolName)
		for _, k := range []string{"file_path", "path", "target_file", "filePath", "target_directory"} {
			if p, ok := input[k].(string); ok && p != "" {
				tc.Normalized.Paths = append(tc.Normalized.Paths, p)
			}
		}
		if g, ok := input["glob"].(string); ok && g != "" && tc.Kind == event.KindFileRead {
			base := tc.Cwd
			if len(tc.Normalized.Paths) > 0 {
				base = tc.Normalized.Paths[0]
			}
			tc.Normalized.Paths = append(tc.Normalized.Paths, strings.TrimSuffix(base, "/")+"/"+g)
		}
		if c, ok := input["command"].(string); ok && tc.Kind == event.KindShell {
			tc.Normalized.Command = c
		}
	default:
		return nil, ErrNotGated
	}
	return tc, nil
}

func kindOf(tool string) event.Kind {
	switch {
	case tool == "Write" || tool == "Delete":
		return event.KindFileWrite
	case tool == "Read" || tool == "Grep":
		return event.KindFileRead
	case tool == "Shell":
		return event.KindShell
	case tool == "Task":
		return event.KindSpawnAgent
	case strings.HasPrefix(tool, "MCP:"):
		return event.KindMCP
	}
	return event.KindOther
}

type hookOutput struct {
	Permission   string `json:"permission"`
	UserMessage  string `json:"user_message,omitempty"`
	AgentMessage string `json:"agent_message,omitempty"`
}

// Render always writes a decision (failClosed blocks on empty output).
// With no decision (the daemon is down and no critical rule applies), shell
// and MCP calls go to Cursor's own permission flow and other calls proceed,
// as without Owlid. Every escalation is a deny (see the package comment).
func Render(w io.Writer, tc *event.ToolCall, d *event.Decision) error {
	ownFlow := tc != nil && (tc.Kind == event.KindShell || tc.Kind == event.KindMCP)
	out := hookOutput{Permission: "deny"}
	switch {
	case d == nil && ownFlow:
		out.Permission, out.UserMessage = "ask", "Owlid is not running, so Cursor's own permissions apply."
	case d == nil || d.Outcome == event.OutcomeAllow:
		out.Permission = "allow"
	}
	if d != nil && out.Permission != "allow" {
		out.UserMessage, out.AgentMessage = d.Reason, d.Reason
	}
	return json.NewEncoder(w).Encode(out)
}
