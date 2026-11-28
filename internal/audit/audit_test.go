package audit

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	key, err := LoadOrCreateKey(filepath.Join(dir, "device.key"))
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "audit.db")
	s, err := Open(db, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

func appendN(t *testing.T, s *Store, n int) {
	t.Helper()
	for i := range n {
		e := Entry{
			Time:     time.Date(2026, 11, 28, 12, 0, i, 0, time.UTC),
			ToolCall: event.ToolCall{ID: "tc", Tool: "Bash", Input: json.RawMessage(`{"command":"secret"}`)},
			Decision: event.Decision{Outcome: event.OutcomeAllow, Tier: event.TierLow},
		}
		if _, err := s.Append(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAppendVerify(t *testing.T) {
	s, _ := newStore(t)
	appendN(t, s, 5)
	n, err := s.Verify(context.Background())
	if err != nil || n != 5 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	rows, _ := s.Rows(context.Background(), 2)
	if len(rows) != 2 || rows[1].Seq != 5 {
		t.Fatalf("tail rows: %+v", rows)
	}
	if strings.Contains(rows[0].Body, "secret") {
		t.Fatal("class A tool input was written to the audit log")
	}
}

func TestTamperDetection(t *testing.T) {
	cases := map[string]struct {
		sql  string
		want string
	}{
		"edit":   {`UPDATE audit SET body = replace(body, 'allow', 'deny') WHERE seq = 2`, "edited"},
		"delete": {`DELETE FROM audit WHERE seq = 2`, "chain broken"},
		"resign": {`UPDATE audit SET sig = (CASE WHEN substr(sig, 1, 2) = '00' THEN '11' ELSE '00' END) || substr(sig, 3) WHERE seq = 3`, "signature"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			appendN(t, s, 4)
			if _, err := s.db.Exec(c.sql); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Verify(context.Background()); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err=%v, want %q", err, c.want)
			}
		})
	}
}

func TestReopenContinuesChain(t *testing.T) {
	s, dir := newStore(t)
	appendN(t, s, 2)
	_ = s.Close()
	key, _ := LoadOrCreateKey(filepath.Join(dir, "device.key"))
	s2, err := Open(filepath.Join(dir, "audit.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	appendN(t, s2, 2)
	if n, err := s2.Verify(context.Background()); err != nil || n != 4 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestRejectsForeignKey(t *testing.T) {
	s, dir := newStore(t)
	appendN(t, s, 1)
	_ = s.Close()
	other, _ := LoadOrCreateKey(filepath.Join(t.TempDir(), "other.key"))
	if _, err := Open(filepath.Join(dir, "audit.db"), other); err == nil {
		t.Fatal("opened a log signed by another device key")
	}
}
