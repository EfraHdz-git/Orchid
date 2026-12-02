package hub

import (
	"context"
	"testing"
	"time"
)

// Backdate moves a request's creation time into the past (tests only).
func (s *Store) Backdate(t *testing.T, id string, by time.Duration) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), `UPDATE requests SET created=created-? WHERE id=?`, int64(by.Seconds()), id); err != nil {
		t.Fatal(err)
	}
}

// BackdateReminder moves a request's last reminder into the past (tests only).
func (s *Store) BackdateReminder(t *testing.T, id string, by time.Duration) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), `UPDATE requests SET reminded_at=reminded_at-? WHERE id=?`, int64(by.Seconds()), id); err != nil {
		t.Fatal(err)
	}
}

// BackdateDevice moves a device's last report into the past (tests only).
func (s *Store) BackdateDevice(t *testing.T, id string, by time.Duration) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), `UPDATE devices SET last_seen=? WHERE id=?`, time.Now().Add(-by).Unix(), id); err != nil {
		t.Fatal(err)
	}
}

// SetNow fixes the store's clock (tests only).
func (s *Store) SetNow(t time.Time) { s.now = func() time.Time { return t } }
