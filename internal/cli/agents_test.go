package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agentHook(t *testing.T, agent string, payload any) map[string]string {
	t.Helper()
	data, _ := json.Marshal(payload)
	stdin = strings.NewReader(string(data))
	t.Cleanup(func() { stdin = os.Stdin })
	code, out, errOut := run("hook", agent, "--timeout", "10")
	if code != ExitOK {
		t.Fatalf("hook exit %d: %s", code, errOut)
	}
	var resp map[string]string
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("%s must always print a decision, got %q: %v", agent, out, err)
	}
	return resp
}

func cursorShell(t *testing.T, cmd, cwd string) map[string]string {
	return agentHook(t, "cursor", map[string]any{
		"hook_event_name": "beforeShellExecution", "conversation_id": "cur-1", "command": cmd, "cwd": cwd,
	})
}

func TestCursorThroughDaemon(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	cwd := t.TempDir()
	if r := cursorShell(t, "go test ./...", cwd); r["permission"] != "allow" {
		t.Fatalf("safe shell: %v", r)
	}
	// Cursor's --force mode runs an "ask", so escalations are parked.
	if r := cursorShell(t, "git push --force", cwd); r["permission"] != "deny" || !strings.Contains(r["agent_message"], "owlid approve") {
		t.Fatalf("shell escalation must be parked, never sent as ask: %v", r)
	}
	// Reads have no native prompt: a secret is denied outright.
	r := agentHook(t, "cursor", map[string]any{
		"hook_event_name": "beforeReadFile", "file_path": filepath.Join(cwd, ".env"), "content": "K=1", "workspace_roots": []string{cwd},
	})
	if r["permission"] != "deny" || !strings.Contains(r["agent_message"], "secrets") {
		t.Fatalf("read .env: %v", r)
	}
}

func TestCursorOffline(t *testing.T) {
	shortHome(t) // no daemon
	cwd := t.TempDir()
	if r := cursorShell(t, "cat .env", cwd); r["permission"] != "deny" {
		t.Fatalf("critical deny offline: %v", r)
	}
	if r := cursorShell(t, "git push --force", cwd); r["permission"] != "ask" {
		t.Fatalf("offline non-critical shell falls back to Cursor's own flow: %v", r)
	}
	if r := cursorShell(t, "dd if=/dev/zero of=x", cwd); r["permission"] != "deny" {
		t.Fatalf("offline critical escalation must deny, never ask: %v", r)
	}
}

func TestAntigravityThroughDaemon(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	cwd := t.TempDir()
	call := func(name string, args map[string]any) string {
		return agentHook(t, "antigravity", map[string]any{
			"conversationId": "ag-1", "workspacePaths": []string{cwd}, "toolCall": map[string]any{"name": name, "args": args},
		})["decision"]
	}
	if got := call("run_command", map[string]any{"CommandLine": "go test ./..."}); got != "auto_approve" {
		t.Fatalf("safe: %q", got)
	}
	// Skip-permissions mode runs a force_ask, so escalations are parked.
	if got := call("run_command", map[string]any{"CommandLine": "git push --force"}); got != "deny" {
		t.Fatalf("escalation: %q", got)
	}
	if got := call("view_file", map[string]any{"AbsolutePath": filepath.Join(cwd, ".env")}); got != "deny" {
		t.Fatalf("secret: %q", got)
	}
	// Regression (QA): the agent-chosen Cwd became the policy's cwd, so a
	// relative write there was "inside" and allowed.
	// Not a temp directory: those are exempt from shell.write_outside_cwd.
	outside := filepath.Join(filepath.VolumeName(cwd)+string(filepath.Separator), "srv", "owlid-qa-outside")
	if got := call("run_command", map[string]any{"CommandLine": "echo hi > x.txt", "Cwd": outside}); got == "auto_approve" {
		t.Fatalf("a write in an agent-chosen directory outside the workspace was allowed")
	}
	if got := call("run_command", map[string]any{"CommandLine": "go test ./...", "Cwd": cwd}); got != "auto_approve" {
		t.Fatalf("Cwd equal to the workspace must not change the decision: %q", got)
	}
	// The names agy 1.5.20 actually sends.
	if got := call("read_file", map[string]any{"Path": filepath.Join(cwd, ".env")}); got != "deny" {
		t.Fatalf("live read_file of a secret: %q", got)
	}
	if got := call("write_file", map[string]any{"Path": filepath.Join(dir, "x.txt"), "Content": "t"}); got != "deny" {
		t.Fatalf("live write_file into the Owlid state dir: %q", got)
	}
}

func writeHooks(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInitCursor(t *testing.T) {
	exe := fakeExe(t)
	file := filepath.Join(t.TempDir(), "hooks.json")
	writeHooks(t, file, `{"version":1,"hooks":{"afterFileEdit":[{"command":"fmt"}],"beforeShellExecution":[{"command":"mine"}]}}`)
	for range 2 { // idempotent
		if code, _, errOut := run("init", "cursor", "--settings", file, "--exe", exe); code != ExitOK {
			t.Fatal(errOut)
		}
	}
	s := readFile(t, file)
	if strings.Count(s, "hook cursor") != 4 || !strings.Contains(s, `"mine"`) || !strings.Contains(s, `"fmt"`) || !strings.Contains(s, `"failClosed": true`) {
		t.Fatalf("cursor hooks.json:\n%s", s)
	}
	if l, _, d := checkJSONHook("cursor", file); l != levelOK {
		t.Fatalf("doctor: %s", d)
	}
	if code, _, errOut := run("uninstall", "cursor", "--settings", file); code != ExitOK {
		t.Fatal(errOut)
	}
	if s := readFile(t, file); strings.Contains(s, "hook cursor") || !strings.Contains(s, `"mine"`) || strings.Contains(s, "preToolUse") {
		t.Fatalf("after uninstall:\n%s", s)
	}
	if l, _, _ := checkJSONHook("cursor", file); l != levelFail {
		t.Fatal("doctor must fail once the hook is removed")
	}
}

func TestInitAntigravity(t *testing.T) {
	exe := fakeExe(t)
	file := filepath.Join(t.TempDir(), "config", "hooks.json")
	writeHooks(t, file, `{"lint":{"enabled":true,"PostToolUse":[]}}`)
	if code, out, errOut := run("init", "antigravity", "--settings", file, "--exe", exe); code != ExitOK || !strings.Contains(out, "/hooks") {
		t.Fatal(out, errOut)
	}
	if s := readFile(t, file); !strings.Contains(s, `"lint"`) || strings.Count(s, "hook antigravity") != 1 {
		t.Fatalf("antigravity hooks.json:\n%s", s)
	}
	if l, _, d := checkJSONHook("antigravity", file); l != levelOK {
		t.Fatalf("doctor: %s", d)
	}
	if code, _, errOut := run("uninstall", "antigravity", "--settings", file); code != ExitOK {
		t.Fatal(errOut)
	}
	if s := readFile(t, file); strings.Contains(s, "owlid") || !strings.Contains(s, `"lint"`) {
		t.Fatalf("after uninstall:\n%s", s)
	}
}
