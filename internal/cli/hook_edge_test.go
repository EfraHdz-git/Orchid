package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/paths"
)

func TestHookUsageErrors(t *testing.T) {
	shortHome(t)
	for _, args := range [][]string{
		{"hook"},
		{"hook", "gemini-cli"},
		{"hook", "claude-code", "extra"},
		{"hook", "claude-code", "--timeout", "soon"},
		{"hook", "claude-code", "--bogus"},
	} {
		code, out, errOut := run(args...)
		if code != ExitUsage || out != "" || !strings.Contains(errOut, "usage: owlid hook") {
			t.Errorf("%v: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
}

func TestHookBadPayloadStaysSilent(t *testing.T) {
	shortHome(t)
	for _, payload := range []string{
		`{"hook_event_name":"PreToolUse","tool_input":{"command":"rm -rf /"}}`, // no tool_name
		``,
		`{"hook_event_name":"PreToolUse","tool_name":"Bash"`, // truncated
	} {
		stdin = strings.NewReader(payload)
		code, out, errOut := run("hook", "claude-code")
		stdin = os.Stdin
		if code != ExitOK || out != "" || !strings.HasPrefix(errOut, "owlid hook:") {
			t.Errorf("%q: code=%d out=%q err=%q", payload, code, out, errOut)
		}
	}
}

func TestHookNonObjectToolInputOffline(t *testing.T) {
	shortHome(t)
	// A Bash call whose input is not an object has no command to analyze; the
	// offline hook must not turn that into an allow.
	got, _ := runHookWith(t, hookPayload("Bash", `"rm -rf /"`, t.TempDir()))
	if got == "allow" {
		t.Fatal("non-object tool_input was allowed")
	}
}

func TestAuditVerifyEmptyState(t *testing.T) {
	shortHome(t)
	code, out, errOut := run("audit", "verify")
	if code != ExitOK || !strings.Contains(out, "ok: 0 entries") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = run("audit", "tail")
	if code != ExitOK || !strings.HasPrefix(out, "SEQ") || strings.Count(out, "\n") != 1 {
		t.Fatalf("tail on empty log: code=%d out=%q", code, out)
	}
}

func TestAuditUsage(t *testing.T) {
	shortHome(t)
	for _, args := range [][]string{{"audit"}, {"audit", "bogus"}, {"audit", "tail", "-n", "0"}, {"audit", "tail", "-n", "x"}} {
		if code, _, errOut := run(args...); code != ExitUsage || !strings.Contains(errOut, "usage:") {
			t.Errorf("%v: code=%d err=%q", args, code, errOut)
		}
	}
}

func TestAuditVerifyBeforeFirstDaemonRun(t *testing.T) {
	dir := filepath.Join(shortHome(t), "never-created")
	t.Setenv(paths.EnvHome, dir)
	code, out, errOut := run("audit", "verify")
	if code != ExitOK || !strings.Contains(out, "0 entries") {
		t.Fatalf("fresh install: code=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("a read-only command created the state directory")
	}
}

func TestAuditTailShowsDecisions(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	cwd := t.TempDir()
	runHookWith(t, hookPayload("Bash", `{"command":"git status\ngit log"}`, cwd))
	runHookWith(t, hookPayload("Read", `{"file_path":"`+strings.Repeat("d/", 40)+`x.go"}`, cwd))
	code, out, _ := run("audit", "tail", "-n", "5")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != ExitOK || len(lines) != 3 {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if !strings.Contains(lines[1], "git status git log") || !strings.Contains(lines[2], "...") {
		t.Fatalf("newlines not flattened or long target not truncated:\n%s", out)
	}
}

func TestHookSkipsByteOrderMark(t *testing.T) {
	shortHome(t) // no daemon: critical rules still apply
	stdin = strings.NewReader("\xef\xbb\xbf" + `{"hook_event_name":"PreToolUse","session_id":"s","cwd":"/r","tool_name":"Bash","tool_input":{"command":"cat .env"}}`)
	t.Cleanup(func() { stdin = os.Stdin })
	code, out, errOut := run("hook", "codex")
	if code != ExitOK || !strings.Contains(out, "deny") || errOut != "" {
		t.Fatalf("BOM-prefixed input: %d %q %q", code, out, errOut)
	}
}
