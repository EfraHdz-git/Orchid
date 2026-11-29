package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProgramNameAndQuoting(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Program Files\Git\cmd\git.EXE`: "git",
		"/usr/bin/kubectl":                 "kubectl",
		"tool.cmd":                         "tool",
		".exe":                             ".exe",
	} {
		if got := programName(in); got != want {
			t.Errorf("programName(%q) = %q, want %q", in, got, want)
		}
	}
	got := posixJoin([]string{"sh", "-c", "rm -rf ~; echo it's", "", "a=b"})
	if want := `sh -c 'rm -rf ~; echo it'\''s' '' a=b`; got != want {
		t.Errorf("posixJoin = %s, want %s", got, want)
	}
}

func TestRunWithDaemon(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	t.Chdir(t.TempDir())
	if code, _, errOut := run("run", "--", "go", "version"); code != ExitOK {
		t.Fatalf("safe command: %d %s", code, errOut)
	}
	if code, _, errOut := run("run", "--", "cat", ".env"); code != ExitBlocked || !strings.Contains(errOut, "secrets") {
		t.Fatalf("secret read: %d %s", code, errOut)
	}
	// The name comes from the target, so a full path is still `cat`.
	if code, _, _ := run("run", "--", "/bin/cat", ".env"); code != ExitBlocked {
		t.Fatal("a full path must not bypass the program name")
	}
	code, _, errOut := run("run", "--", "git", "push", "--force")
	if code != ExitBlocked || !strings.Contains(errOut, "owlid approve") {
		t.Fatalf("escalation without --wait parks: %d %s", code, errOut)
	}
}

// waitedRun starts `owlid run --wait`, resolves the parked request, and
// returns the exit code.
func waitedRun(t *testing.T, approve bool, argv ...string) int {
	t.Helper()
	old := pollInterval
	pollInterval = 20 * time.Millisecond
	t.Cleanup(func() { pollInterval = old })
	done := make(chan int, 1)
	go func() {
		code, _, _ := run(append([]string{"run", "--wait", "--"}, argv...)...)
		done <- code
	}()
	var id string
	for deadline := time.Now().Add(10 * time.Second); id == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if m := approveCmd.FindStringSubmatch(mustRun(t, "approvals")); m != nil {
			id = m[1]
		} else if _, out, _ := run("approvals"); strings.Contains(out, "parked") {
			id = strings.Fields(strings.Split(out, "\n")[1])[0]
		}
	}
	if id == "" {
		t.Fatal("no parked request appeared")
	}
	verb := map[bool]string{true: "approve", false: "deny"}[approve]
	if code, _, errOut := run(verb, id); code != ExitOK {
		t.Fatalf("%s: %s", verb, errOut)
	}
	select {
	case code := <-done:
		return code
	case <-time.After(10 * time.Second):
		t.Fatal("owlid run --wait did not return")
	}
	return 0
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	_, out, _ := run(args...)
	return out
}

func TestRunWaitApprovedAndDenied(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	t.Chdir(t.TempDir())
	// git push --force escalates; in an empty directory it fails harmlessly
	// once launched (not a repository), which proves it was launched.
	if code := waitedRun(t, true, "git", "push", "--force"); code == ExitBlocked || code == ExitOK {
		t.Fatalf("approved command must launch (git fails outside a repo), got %d", code)
	}
	if code := waitedRun(t, false, "git", "push", "--force"); code != ExitBlocked {
		t.Fatalf("denied: %d", code)
	}
	if out := mustRun(t, "approvals"); !strings.Contains(out, "no open approvals") {
		t.Fatalf("the denied retry must not leave a request behind:\n%s", out)
	}
}

func TestRunOffline(t *testing.T) {
	shortHome(t) // no daemon
	t.Chdir(t.TempDir())
	if code, _, errOut := run("run", "--", "go", "version"); code != ExitOK {
		t.Fatalf("offline safe command: %d %s", code, errOut)
	}
	if code, _, _ := run("run", "--", "cat", ".env"); code != ExitBlocked {
		t.Fatal("offline critical deny")
	}
	if code, _, _ := run("run", "--", "dd", "if=/dev/zero", "of=x"); code != ExitBlocked {
		t.Fatal("offline critical escalation has no prompt to fall back on: it must block")
	}
	// Regression (QA): offline, non-critical escalations used to launch.
	// With no prompt to fall back on, only what the policy allows runs.
	if code, _, _ := run("run", "--", "git", "push", "--force"); code != ExitBlocked {
		t.Fatalf("offline escalation launched (exit %d)", code)
	}
	if code, _, _ := run("run", "--", "owlid-does-not-exist"); code != ExitBlocked {
		t.Fatal("an unknown program falls to the policy default (escalate), which blocks offline")
	}
}

// Regression (QA): a grant from `owlid approve` was consumed in any directory.
func TestRunGrantIsScopedToDirectory(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	a, b := t.TempDir(), t.TempDir()
	t.Chdir(a)
	_, _, errOut := run("run", "--", "git", "push", "--force")
	m := approveCmd.FindStringSubmatch(errOut)
	if m == nil {
		t.Fatalf("expected a parked request: %s", errOut)
	}
	if code, _, e := run("approve", m[1]); code != ExitOK {
		t.Fatal(e)
	}
	t.Chdir(b)
	if code, _, _ := run("run", "--", "git", "push", "--force"); code != ExitBlocked {
		t.Fatalf("grant from %s was used in %s (exit %d)", a, b, code)
	}
	t.Chdir(a)
	if code, _, _ := run("run", "--", "git", "push", "--force"); code == ExitBlocked {
		t.Fatal("the grant must still work in its own directory")
	}
}

// Regression (QA): cmd.exe re-parses arguments of .cmd/.bat targets.
func TestUnsafeBatchArgs(t *testing.T) {
	bat := filepath.Join(t.TempDir(), "npm.cmd")
	writeHooks(t, bat, "@echo off\r\n")
	for _, bad := range []string{`a"&type nul > pwned.txt&"b`, "x|y", "100%", "a^b", "line\nbreak", "!x!"} {
		if unsafeBatchArgs([]string{bat, "test", bad}, "windows") == "" {
			t.Errorf("%q passed to a batch file", bad)
		}
	}
	if r := unsafeBatchArgs([]string{bat, "run", "build", "--prefix=./a-b_c"}, "windows"); r != "" {
		t.Errorf("plain arguments refused: %s", r)
	}
	if unsafeBatchArgs([]string{bat, "a&b"}, "linux") != "" {
		t.Error("only Windows runs batch files through cmd.exe")
	}
	exe := filepath.Join(t.TempDir(), "git.exe")
	writeHooks(t, exe, "")
	if unsafeBatchArgs([]string{exe, "commit", "-m", "a & b"}, "windows") != "" {
		t.Error("a real .exe receives argv intact; no restriction needed")
	}
}

// Regression (QA): `x=y.exe git status` read as an assignment, judged as git.
func TestRunQuotesAssignmentLikeProgram(t *testing.T) {
	if got := posixJoin([]string{"x=y", "git", "status"}); got != "'x=y' git status" {
		t.Fatalf("posixJoin = %s", got)
	}
}

func TestStatusShowsStuckAgent(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	cwd := t.TempDir()
	for range 3 {
		if got, _ := codexHook(t, "Bash", `{"command":"cat .env"}`, cwd); got != "deny" {
			t.Fatalf("got %q", got)
		}
	}
	if out := mustRun(t, "status"); !strings.Contains(out, "attention: [loop]") || !strings.Contains(out, "cat .env") {
		t.Fatalf("status:\n%s", out)
	}
}
