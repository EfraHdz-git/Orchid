package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func codexHook(t *testing.T, tool, input, cwd string) (decision, reason string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "session_id": "codex-1", "cwd": cwd, "turn_id": "t1",
		"tool_name": tool, "tool_use_id": "u1", "tool_input": json.RawMessage(input),
	})
	stdin = strings.NewReader(string(payload))
	t.Cleanup(func() { stdin = os.Stdin })
	code, out, errOut := run("hook", "codex", "--timeout", "10")
	if code != ExitOK {
		t.Fatalf("hook exit %d: %s", code, errOut)
	}
	if strings.Contains(out, `"ask"`) {
		t.Fatalf("Codex was sent ask, which it treats as a failed hook and runs the tool: %s", out)
	}
	if strings.TrimSpace(out) == "" {
		return "", ""
	}
	var resp struct {
		H struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	return resp.H.Decision, resp.H.Reason
}

var approveCmd = regexp.MustCompile("owlid approve ([0-9a-f]+)")

func TestCodexAtTheDeskParksAndApproves(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	cwd := t.TempDir()

	if got, _ := codexHook(t, "Bash", `{"command":"go test ./..."}`, cwd); got != "" {
		t.Fatalf("allowed call must produce no output, got %q", got)
	}
	got, reason := codexHook(t, "Bash", `{"command":"ls; git push --force"}`, cwd)
	m := approveCmd.FindStringSubmatch(reason)
	if got != "deny" || m == nil {
		t.Fatalf("escalation: %q %q", got, reason)
	}
	if code, out, _ := run("approvals"); code != ExitOK || !strings.Contains(out, m[1]) {
		t.Fatalf("approvals: %q", out)
	}
	if code, _, errOut := run("approve", m[1]); code != ExitOK {
		t.Fatalf("approve: %s", errOut)
	}
	if got, _ := codexHook(t, "Bash", `{"command":"ls; git push --force"}`, cwd); got != "" {
		t.Fatalf("retry after approval must run (no output), got %q", got)
	}
	if got, _ := codexHook(t, "Bash", `{"command":"ls; git push --force"}`, cwd); got != "deny" {
		t.Fatalf("the grant is single use, got %q", got)
	}

	patch := `*** Begin Patch\n*** Add File: .env\n+KEY=1\n*** End Patch`
	if got, reason := codexHook(t, "apply_patch", `{"command":"`+patch+`"}`, cwd); got != "deny" || !strings.Contains(reason, "secrets.files") {
		t.Fatalf("patch to .env: %q %q", got, reason)
	}
	if code, out, _ := run("audit", "verify"); code != ExitOK || !strings.Contains(out, "valid") {
		t.Fatalf("audit: %q", out)
	}
}

func TestCodexOfflineNeverAsks(t *testing.T) {
	shortHome(t) // no daemon
	cwd := t.TempDir()
	if got, _ := codexHook(t, "Bash", `{"command":"cat .env"}`, cwd); got != "deny" {
		t.Fatalf("critical deny offline: %q", got)
	}
	if got, _ := codexHook(t, "Bash", `{"command":"dd if=/dev/zero of=x"}`, cwd); got != "deny" {
		t.Fatalf("critical escalation offline must deny for Codex (no ask), got %q", got)
	}
	if got, _ := codexHook(t, "Bash", `{"command":"git push --force"}`, cwd); got != "" {
		t.Fatalf("non-critical offline defers to Codex, got %q", got)
	}
}

func TestHookCommandQuoting(t *testing.T) {
	cases := []struct {
		agent, exe, goos, want string
	}{
		// Verified live: Codex on Windows runs hooks through PowerShell.
		{"codex", `C:\Users\dev\go\bin\owlid.exe`, "windows", "C:/Users/dev/go/bin/owlid.exe hook codex --timeout 600"},
		{"codex", `C:\Program Files\Owlid\owlid.exe`, "windows", "& 'C:/Program Files/Owlid/owlid.exe' hook codex --timeout 600"},
		{"codex", `C:\it's\owlid.exe`, "windows", "& 'C:/it''s/owlid.exe' hook codex --timeout 600"},
		{"codex", "/usr/local/bin/owlid", "linux", `"/usr/local/bin/owlid" hook codex --timeout 600`},
		// Claude Code runs hooks through a POSIX shell (Git Bash on Windows).
		{"claude-code", `C:\Program Files\Owlid\owlid.exe`, "windows", `"C:/Program Files/Owlid/owlid.exe" hook claude-code --timeout 600`},
	}
	for _, c := range cases {
		if got := hookCommand(c.agent, c.exe, 600, c.goos); got != c.want {
			t.Errorf("%s %s on %s:\n got %s\nwant %s", c.agent, c.exe, c.goos, got, c.want)
		}
	}
}

func TestInitCodex(t *testing.T) {
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	hooks := filepath.Join(codexHome, "hooks.json")
	if err := os.WriteFile(hooks, []byte(`{"description":"mine","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"my-check"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := fakeExe(t)
	code, out, errOut := run("init", "codex", "--exe", exe)
	if code != ExitOK || !strings.Contains(out, "/hooks") {
		t.Fatalf("init: %d %q %q", code, out, errOut)
	}
	data, _ := os.ReadFile(hooks)
	s := string(data)
	if !strings.Contains(s, "hook codex --timeout 600") || !strings.Contains(s, "my-check") || !strings.Contains(s, `"description": "mine"`) {
		t.Fatalf("hooks.json:\n%s", s)
	}
	// Installing for Claude Code must not touch the Codex entry, and vice versa.
	if code, _, _ := run("uninstall", "codex"); code != ExitOK {
		t.Fatal("uninstall failed")
	}
	data, _ = os.ReadFile(hooks)
	if strings.Contains(string(data), "hook codex") || !strings.Contains(string(data), "my-check") {
		t.Fatalf("after uninstall:\n%s", data)
	}
}
