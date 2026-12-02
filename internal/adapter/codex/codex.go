// Package codex translates OpenAI Codex CLI PreToolUse hooks to Owlid's
// canonical events and back.
//
// Contract (developers.openai.com/codex/hooks): hooks.json nests events
// under "hooks"; shell commands (including unified exec) arrive as tool
// "Bash" with tool_input.command; file edits arrive as "apply_patch" with the
// patch in tool_input.command; MCP tools as mcp__<server>__<tool>. Codex
// honors "deny" but NOT "ask": an unsupported "ask" marks the hook failed
// and the tool runs. So this adapter never emits "ask".
package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// HookEvent is the only Codex hook event this adapter gates.
const HookEvent = "PreToolUse"

// ErrNotGated means the payload is not a PreToolUse event.
var ErrNotGated = errors.New("not a PreToolUse event")

type hookInput struct {
	SessionID     string          `json:"session_id"`
	Transcript    string          `json:"transcript_path"`
	Cwd           string          `json:"cwd"`
	HookEventName string          `json:"hook_event_name"`
	ToolName      string          `json:"tool_name"`
	ToolInput     json.RawMessage `json:"tool_input"`
}

// Parse reads a Codex hook payload and returns the canonical tool call.
func Parse(r io.Reader, now time.Time) (*event.ToolCall, error) {
	var in hookInput
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return nil, fmt.Errorf("decode hook input: %w", err)
	}
	if in.HookEventName != HookEvent {
		return nil, ErrNotGated
	}
	if in.ToolName == "" {
		return nil, errors.New("hook input has no tool_name")
	}
	var input map[string]any
	if len(in.ToolInput) > 0 {
		_ = json.Unmarshal(in.ToolInput, &input)
	}
	command := commandOf(input)
	tc := &event.ToolCall{
		ID:        event.NewID(now),
		Time:      now.UTC(),
		Agent:     event.AgentCodex,
		SessionID: in.SessionID,
		Cwd:       in.Cwd,
		Tool:      in.ToolName,
		Presence:  event.PresenceUnknown,
		Input:     in.ToolInput,

		Transcript: in.Transcript,
	}
	switch {
	case in.ToolName == "Bash":
		tc.Kind, tc.Normalized.Command = event.KindShell, command
		if runtime.GOOS == "windows" {
			// Verified live: on Windows Codex runs its shell commands through
			// powershell.exe -Command, so the text is PowerShell.
			tc.Normalized.Shell = "powershell"
		}
	case in.ToolName == "apply_patch" || in.ToolName == "Edit" || in.ToolName == "Write":
		// A patch whose files cannot be found is treated as an unknown action
		// rather than a harmless write, so protected-path rules are not skipped.
		if paths := patchPaths(command); len(paths) > 0 {
			tc.Kind, tc.Normalized.Paths = event.KindFileWrite, paths
		} else {
			tc.Kind = event.KindOther
		}
	case in.ToolName == "spawn_agent" || in.ToolName == "Agent":
		tc.Kind = event.KindSpawnAgent
	case strings.HasPrefix(in.ToolName, "mcp__"):
		tc.Kind = event.KindMCP
	default:
		tc.Kind = event.KindOther
	}
	return tc, nil
}

// commandOf reads tool_input.command, accepting a string or an argv array.
func commandOf(in map[string]any) string {
	switch v := in["command"].(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, p := range v {
			if s, ok := p.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

var patchFile = regexp.MustCompile(`(?m)^\*\*\* (?:Add|Update|Delete) File: (.+?)\s*$|^\*\*\* Move to: (.+?)\s*$`)

// patchPaths extracts every file a Codex patch touches.
func patchPaths(patch string) []string {
	var out []string
	for _, m := range patchFile.FindAllStringSubmatch(patch, -1) {
		if p := m[1] + m[2]; p != "" {
			out = append(out, p)
		}
	}
	return out
}

type hookOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	} `json:"hookSpecificOutput"`
}

// Render writes the hook response. Allow and "no opinion" write nothing:
// Codex then continues under its own approval settings. Everything else,
// including ask, park and unknown outcomes, is a deny.
func Render(w io.Writer, d *event.Decision) error {
	if d == nil || d.Outcome == event.OutcomeAllow {
		return nil
	}
	var out hookOutput
	out.HookSpecificOutput.HookEventName = HookEvent
	out.HookSpecificOutput.PermissionDecision = "deny"
	out.HookSpecificOutput.PermissionDecisionReason = d.Reason
	return json.NewEncoder(w).Encode(out)
}
