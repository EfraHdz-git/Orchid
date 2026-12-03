package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/event"
)

// A session that used tools with no Owlid decision is unsupervised; once
// its decisions are in the audit log, it is not.
func TestUnsupervisedSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OWLID_AGENT_HOME", home)
	key, _ := audit.LoadOrCreateKey(filepath.Join(home, "device.key"))
	store, err := audit.Open(filepath.Join(home, "audit.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	d := New(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Now().UTC()
	dir := filepath.Join(home, ".claude", "projects", "C--work-api")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "sess-9.jsonl"), []byte(fmt.Sprintf(
		`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"tool_use","name":"Bash","input":{}}]}}`+"\n", now.Add(-4*time.Minute).Format(time.RFC3339Nano))), 0o600)

	if rep := d.posture(now); len(rep.Unsupervised) != 1 || rep.Unsupervised[0].ID != "sess-9" {
		t.Fatalf("hook bypassed: %+v", rep.Unsupervised)
	}
	_, _ = store.Append(context.Background(), audit.Entry{Time: now.Add(-4 * time.Minute),
		ToolCall: event.ToolCall{ID: "x", SessionID: "sess-9", Tool: "Bash", Kind: event.KindShell}, Decision: event.Decision{Outcome: event.OutcomeAllow}})
	if rep := d.posture(now); len(rep.Unsupervised) != 0 {
		t.Fatalf("supervised session flagged: %+v", rep.Unsupervised)
	}
}
