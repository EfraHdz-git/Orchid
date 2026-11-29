// Package antigravity translates Google Antigravity CLI (agy) PreToolUse
// hooks to Owlid's canonical events and back. Antigravity CLI replaced
// Gemini CLI for many users on 2026-06-18, with a new hook schema.
//
// Contract (antigravity.google/docs/hooks, read 2026-11-29; live-validated
// with agy 1.5.20 the same day): ~/.gemini/config/hooks.json holds named hook
// groups, {"owlid": {"enabled": true, "PreToolUse": [{"matcher", "hooks":
// [{"command", "timeout" (seconds)}]}]}}. stdin is camelCase with
// toolCall {name, args}. Decisions: allow (no opinion: the next hook or the
// default policy decides), auto_approve, ask, force_ask, deny. Exit codes and
// failure behavior are not documented, so this adapter always prints an
// explicit decision.
//
// Verified live, and different from the docs: agy 1.5.20 calls read_file
// {Path} and write_file {Path, Content}, not view_file {AbsolutePath} and
// write_to_file {TargetFile}. So paths are taken from any path-like argument,
// and an unrecognized tool that names a path is treated as a write (the
// strictest reading). Also verified live: with --dangerously-skip-permissions
// agy runs a tool its hook answered with force_ask, so escalations are parked
// (deny plus `owlid approve`), never sent as an ask.
package antigravity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/adapter/argx"
	"github.com/EfraHdz-git/owlid/internal/event"
)

// ErrNotGated means the payload carries no tool call.
var ErrNotGated = errors.New("not a PreToolUse payload")

type hookInput struct {
	ConversationID string   `json:"conversationId"`
	WorkspacePaths []string `json:"workspacePaths"`
	ToolCall       *struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"toolCall"`
}

// Parse reads an Antigravity hook payload and returns the canonical tool call.
func Parse(r io.Reader, now time.Time) (*event.ToolCall, error) {
	var in hookInput
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return nil, fmt.Errorf("decode hook input: %w", err)
	}
	if in.ToolCall == nil || in.ToolCall.Name == "" {
		return nil, ErrNotGated
	}
	var args map[string]any
	_ = json.Unmarshal(in.ToolCall.Args, &args)
	str := func(k string) string { return argx.First(args, k) }
	tc := &event.ToolCall{
		ID: event.NewID(now), Time: now.UTC(), Agent: event.AgentAntigravity, SessionID: in.ConversationID,
		Tool: in.ToolCall.Name, Presence: event.PresenceUnknown, Input: in.ToolCall.Args,
	}
	if len(in.WorkspacePaths) > 0 {
		tc.Cwd = in.WorkspacePaths[0]
	}
	if in.ToolCall.Name != "run_command" {
		tc.Normalized.Paths = argx.Strings(args, argx.PathKeys...)
	}
	switch name := in.ToolCall.Name; {
	case name == "run_command":
		tc.Kind, tc.Normalized.Command = event.KindShell, argx.First(args, argx.CommandKeys...)
		if runtime.GOOS == "windows" {
			tc.Normalized.Shell = "powershell"
		}
		// The agent chooses Cwd. Policy always evaluates from the workspace
		// (where repo policy lives and against which writes are "outside"),
		// so a different Cwd becomes an explicit cd the analyzer follows.
		if c := str("Cwd"); c != "" && tc.Normalized.Command != "" {
			if tc.Cwd == "" {
				tc.Cwd = c
			} else if !sameDir(c, tc.Cwd) {
				tc.Normalized.Command = cdPrefix(c, tc.Normalized.Shell) + tc.Normalized.Command
			}
		}
	case writeTools[name]:
		tc.Kind = event.KindFileWrite
	case readTools[name]:
		tc.Kind = event.KindFileRead
		if p := str("Pattern"); p != "" && len(tc.Normalized.Paths) > 0 {
			tc.Normalized.Paths = append(tc.Normalized.Paths, strings.TrimSuffix(tc.Normalized.Paths[0], "/")+"/"+p)
		}
	case name == "search_web" || name == "read_url_content":
		tc.Kind = event.KindWeb
		if u := str("Url"); u != "" {
			tc.Normalized.URLs = []string{u}
		}
	case name == "invoke_subagent" || name == "define_subagent":
		tc.Kind = event.KindSpawnAgent
	case name == "ask_question":
		tc.Kind = event.KindQuestion
	case strings.HasPrefix(name, "mcp"):
		tc.Kind = event.KindMCP
	case len(tc.Normalized.Paths) > 0:
		tc.Kind = event.KindFileWrite // unknown tool naming a path: strictest reading
	default:
		tc.Kind = event.KindOther
	}
	argx.Unresolved(tc)
	return tc, nil
}

func sameDir(a, b string) bool {
	clean := func(p string) string { return strings.ToLower(strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/")) }
	return clean(a) == clean(b)
}

// cdPrefix changes directory in the syntax of the shell the policy parses.
func cdPrefix(dir, shell string) string {
	if shell == "powershell" {
		return "Set-Location -LiteralPath '" + strings.ReplaceAll(dir, "'", "''") + "'; "
	}
	return "cd '" + strings.ReplaceAll(dir, "'", `'\''`) + "' && "
}

var writeTools = map[string]bool{
	"write_file": true, "edit_file": true, "delete_file": true, "move_file": true, // observed / likely live names
	"write_to_file": true, "replace_file_content": true, "multi_replace_file_content": true, // documented
}

var readTools = map[string]bool{
	"read_file": true, "list_files": true, // observed / likely live names
	"view_file": true, "list_dir": true, "find_by_name": true, "grep_search": true, // documented
}

type hookOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

// Render always writes an explicit decision. Owlid's allow is auto_approve
// (skip the prompt Owlid already decided); no decision is allow
// (Antigravity's own policy decides); everything else, escalations included,
// is deny (see the package comment).
func Render(w io.Writer, _ *event.ToolCall, d *event.Decision) error {
	out := hookOutput{Decision: "deny"}
	switch {
	case d == nil:
		out.Decision = "allow"
	case d.Outcome == event.OutcomeAllow:
		out.Decision = "auto_approve"
	}
	if d != nil && d.Outcome != event.OutcomeAllow {
		out.Reason = d.Reason
	}
	return json.NewEncoder(w).Encode(out)
}
