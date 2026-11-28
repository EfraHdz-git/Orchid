package cli

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/daemon"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

// recordingNotifier captures requests instead of sending them.
type recordingNotifier struct {
	mu   sync.Mutex
	reqs []approval.Request
}

func (r *recordingNotifier) Notify(_ context.Context, req approval.Request) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, req)
	return nil
}

func startAwayDaemon(t *testing.T, hold time.Duration) *recordingNotifier {
	t.Helper()
	dir := shortHome(t)
	key, _ := audit.LoadOrCreateKey(paths.DeviceKey(dir))
	store, err := audit.Open(paths.AuditDB(dir), key)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingNotifier{}
	d := daemon.New(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.EnableApprovals(approval.NewManager(rec), "test", hold, dir)
	l, err := ipc.Listen(paths.Socket(dir))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = ipc.Serve(ctx, l, d.Handle); close(done) }()
	t.Cleanup(func() { cancel(); <-done; _ = store.Close() })
	return rec
}

func TestAwayModeParkThenApproveThenRetry(t *testing.T) {
	rec := startAwayDaemon(t, 50*time.Millisecond)
	cwd := t.TempDir()
	push := hookPayload("Bash", `{"command":"git push --force","description":"push it"}`, cwd)

	if got, _ := runHookWith(t, push); got != "ask" {
		t.Fatalf("desk mode: got %q, want the native prompt", got)
	}
	if code, out, errOut := run("away"); code != ExitOK || !strings.Contains(out, "mode:      away") {
		t.Fatalf("away: %d %q %q", code, out, errOut)
	}
	got, reason := runHookWith(t, push)
	if got != "deny" || !strings.Contains(reason, "parked") {
		t.Fatalf("away, unanswered: %q %q", got, reason)
	}
	rec.mu.Lock()
	id := rec.reqs[0].ID
	rec.mu.Unlock()

	if code, out, _ := run("approvals"); code != ExitOK || !strings.Contains(out, id) || !strings.Contains(out, "parked") {
		t.Fatalf("approvals: %q", out)
	}
	if code, _, errOut := run("approve", id); code != ExitOK {
		t.Fatalf("approve: %s", errOut)
	}
	retry := hookPayload("Bash", `{"command":"git push --force","description":"retry after approval"}`, cwd)
	if got, reason := runHookWith(t, retry); got != "allow" || !strings.Contains(reason, "one-time grant") {
		t.Fatalf("retry: %q %q", got, reason)
	}
	if got, _ := runHookWith(t, retry); got != "deny" {
		t.Fatalf("second retry must not reuse the grant: %q", got)
	}
	if code, out, _ := run("audit", "verify"); code != ExitOK || !strings.Contains(out, "valid") {
		t.Fatalf("audit verify: %q", out)
	}
}

func TestAwayModeStillDeniesAndAllowsWithoutAsking(t *testing.T) {
	rec := startAwayDaemon(t, 50*time.Millisecond)
	run("away")
	cwd := t.TempDir()
	if got, _ := runHookWith(t, hookPayload("Read", `{"file_path":".env"}`, cwd)); got != "deny" {
		t.Fatalf(".env: %q", got)
	}
	if got, _ := runHookWith(t, hookPayload("Bash", `{"command":"go test ./..."}`, cwd)); got != "allow" {
		t.Fatalf("go test: %q", got)
	}
	if len(rec.reqs) != 0 {
		t.Fatal("non-escalations must not notify")
	}
}

func TestAwayRequiresNotifier(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	if code, _, errOut := run("away"); code != ExitError || !strings.Contains(errOut, "notify setup") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if code, out, _ := run("status"); code != ExitOK || !strings.Contains(out, "mode:      desk") {
		t.Fatalf("status: %q", out)
	}
}

func TestControlCommandsWithoutDaemon(t *testing.T) {
	shortHome(t)
	for _, args := range [][]string{{"status"}, {"away"}, {"approvals"}, {"approve", "x"}} {
		if code, _, errOut := run(args...); code != ExitError || !strings.Contains(errOut, "daemon") {
			t.Errorf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
}
