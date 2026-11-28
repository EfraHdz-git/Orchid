package cli

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

// Many hooks deciding at once must leave one unbroken hash chain: the audit
// store serializes appends, so concurrent decisions cannot fork it.
func TestConcurrentDecisionsKeepAuditChainIntact(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	cwd := t.TempDir()
	sock := paths.Socket(dir)

	const workers, perWorker = 64, 4
	cases := []struct {
		kind    event.Kind
		cmd     string
		path    string
		outcome event.Outcome
	}{
		{event.KindShell, "git status", "", event.OutcomeAllow},
		{event.KindShell, "ls; git push --force", "", event.OutcomeAsk},
		{event.KindFileRead, "", ".env", event.OutcomeDeny},
		{event.KindFileWrite, "", "main.go", event.OutcomeAllow},
	}
	errs := make(chan error, workers*perWorker)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range perWorker {
				c := cases[(w+i)%len(cases)]
				tc := &event.ToolCall{Agent: event.AgentClaudeCode, ID: fmt.Sprintf("w%d-%d", w, i), Tool: "Bash", Kind: c.kind, Cwd: cwd,
					Normalized: event.Normalized{Command: c.cmd}}
				if c.path != "" {
					tc.Tool, tc.Normalized.Paths = "Read", []string{c.path}
				}
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				resp, err := ipc.Call(ctx, sock, ipc.Request{Type: ipc.TypeDecide, ToolCall: tc})
				cancel()
				switch {
				case err != nil:
					errs <- fmt.Errorf("%s: %w", tc.ID, err)
				case resp.Decision == nil || resp.Decision.Outcome != c.outcome || resp.Decision.ToolCallID != tc.ID:
					errs <- fmt.Errorf("%s: got %+v, want %s", tc.ID, resp.Decision, c.outcome)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	code, out, errOut := run("audit", "verify")
	want := fmt.Sprintf("ok: %d entries", workers*perWorker)
	if code != ExitOK || !strings.Contains(out, want) {
		t.Fatalf("audit verify: code=%d out=%q err=%q, want %q", code, out, errOut, want)
	}
}

func TestDaemonRejectsUnknownRequestTypeOverIPC(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := ipc.Call(ctx, paths.Socket(dir), ipc.Request{Type: "teleport"}); err == nil ||
		!strings.Contains(err.Error(), "unknown request type") {
		t.Fatalf("err=%v", err)
	}
	if _, err := ipc.Call(ctx, paths.Socket(dir), ipc.Request{Type: ipc.TypeDecide}); err == nil {
		t.Fatal("decide without a tool call succeeded")
	}
}

// staleSocket leaves a socket file nobody listens on, as after a crash.
func staleSocket(t *testing.T, dir string) {
	t.Helper()
	l, err := net.Listen("unix", paths.Socket(dir))
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = l.Close()
}

func writeFile(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

type hookCase struct {
	tool, input, want, reasonHas string
}

func checkHooks(t *testing.T, cwd string, cases []hookCase) {
	t.Helper()
	for _, c := range cases {
		got, reason := runHookWith(t, hookPayload(c.tool, c.input, cwd))
		if got != c.want || !strings.Contains(reason, c.reasonHas) {
			t.Errorf("%s %s: got %q (%q), want %q containing %q", c.tool, c.input, got, reason, c.want, c.reasonHas)
		}
	}
}

func TestHookOfflineWithStaleSocket(t *testing.T) {
	dir := shortHome(t)
	staleSocket(t, dir)
	checkHooks(t, t.TempDir(), []hookCase{
		{"Read", `{"file_path":".env"}`, "deny", "daemon offline"},
		{"Bash", `{"command":"dd if=a.img of=b.img"}`, "ask", "disk.tools"},
		{"Bash", `{"command":"ls && cat .env"}`, "deny", "secrets.shell_read"},
		{"Bash", `{"command":"git status"}`, "", ""}, // never a silent allow: silence defers to the agent
		{"Bash", `{"command":"git push --force"}`, "", ""},
		{"Edit", `{"file_path":"main.go"}`, "", ""},
	})
}

func TestHookOfflineSkipsBrokenUserLayer(t *testing.T) {
	dir := shortHome(t)
	writeFile(t, paths.UserPolicy(dir), "version: 1\ndisable: [secrets.files]\nrules: []\n")
	checkHooks(t, t.TempDir(), []hookCase{
		{"Read", `{"file_path":".env"}`, "deny", "secrets.files"},
		{"Bash", `{"command":"cat ~/.ssh/id_rsa"}`, "deny", "secrets.shell_read"},
	})

	writeFile(t, paths.UserPolicy(dir), "{{{ not yaml")
	checkHooks(t, t.TempDir(), []hookCase{{"Read", `{"file_path":".env"}`, "deny", "secrets.files"}})
}

func TestHookOfflineEnforcesRepoCriticalRulesOnly(t *testing.T) {
	shortHome(t)
	cwd := t.TempDir()
	writeFile(t, filepath.Join(cwd, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, paths.RepoPolicy(cwd), `version: 1
rules:
  - {id: repo.no-make, tier: critical, decision: deny, message: no make here, match: {command: {program: [make]}}}
  - {id: repo.no-ls, tier: high, decision: deny, match: {command: {program: [ls]}}}
`)
	checkHooks(t, cwd, []hookCase{
		{"Bash", `{"command":"make all"}`, "deny", "repo.no-make"},
		{"Bash", `{"command":"ls"}`, "", ""},
	})
}

// fakeDaemon listens on the state socket and answers every request with h.
func fakeDaemon(t *testing.T, dir string, h ipc.Handler) {
	t.Helper()
	l, err := ipc.Listen(paths.Socket(dir))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = ipc.Serve(ctx, l, h)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func TestHookFallsBackWhenDaemonErrors(t *testing.T) {
	dir := shortHome(t)
	fakeDaemon(t, dir, func(context.Context, ipc.Request) ipc.Response { return ipc.Response{Error: "boom"} })
	checkHooks(t, t.TempDir(), []hookCase{
		{"Read", `{"file_path":".env"}`, "deny", "daemon offline"},
		{"Bash", `{"command":"git status"}`, "", ""},
	})
}

func TestHookFallsBackWhenDaemonReturnsNoDecision(t *testing.T) {
	dir := shortHome(t)
	fakeDaemon(t, dir, func(context.Context, ipc.Request) ipc.Response { return ipc.Response{Version: "x"} })
	checkHooks(t, t.TempDir(), []hookCase{
		{"Read", `{"file_path":".env"}`, "deny", "daemon offline"},
		{"Bash", `{"command":"rm -rf build"}`, "", ""},
	})
}

func TestHookFallsBackWhenDaemonHangs(t *testing.T) {
	dir := shortHome(t)
	release := make(chan struct{})
	fakeDaemon(t, dir, func(ctx context.Context, _ ipc.Request) ipc.Response {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ipc.Response{Decision: &event.Decision{Outcome: event.OutcomeAllow}}
	})
	defer close(release)

	stdin = strings.NewReader(hookPayload("Read", `{"file_path":".env"}`, t.TempDir()))
	t.Cleanup(func() { stdin = os.Stdin })
	start := time.Now()
	code, out, _ := run("hook", "claude-code", "--timeout", "1") // budget floors at one second
	if code != ExitOK || !strings.Contains(out, `"deny"`) || !strings.Contains(out, "daemon offline") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("hook waited %v for a hung daemon", took)
	}
}
