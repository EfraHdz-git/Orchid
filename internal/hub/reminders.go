package hub

import (
	"context"
	"fmt"
	"time"
)

// Reminders: a request nobody has decided is announced again on the same
// channels (WhatsApp, Claude, assistants' events, the company webhook) every
// EveryMinutes, at most Max times, until it is decided or expires. A missed
// notification is not a lost request.

var reminderMigrations = []string{
	`ALTER TABLE requests ADD COLUMN reminders INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE requests ADD COLUMN reminded_at INTEGER NOT NULL DEFAULT 0`,
}

// Reminders is the company reminder schedule (part of Notifications).
type Reminders struct {
	Enabled      bool `json:"enabled"`
	EveryMinutes int  `json:"every_minutes"`
	Max          int  `json:"max"`
}

// normalized keeps the schedule sane: every 15 minutes to 24 hours, 1 to 10 times.
func (r Reminders) normalized() Reminders {
	r.EveryMinutes = min(max(r.EveryMinutes, 15), 24*60)
	r.Max = min(max(r.Max, 1), 10)
	return r
}

// claimReminders returns the open requests due for another reminder and
// counts the reminder on each (a request is claimed once per round, even
// with several hub processes).
func (s *Store) claimReminders(ctx context.Context, every time.Duration, most int) ([]*Request, error) {
	now := s.now()
	due, err := s.queryRequests(ctx, `status='open' AND reminders<? AND MAX(created, reminded_at)<=?`, most, now.Add(-every).Unix())
	if err != nil {
		return nil, err
	}
	var out []*Request
	for _, r := range due {
		res, err := s.db.ExecContext(ctx, `UPDATE requests SET reminders=reminders+1, reminded_at=? WHERE id=? AND reminders=? AND status='open'`,
			now.Unix(), r.ID, r.Reminders)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 1 {
			r.Reminders++
			out = append(out, r)
		}
	}
	return out, nil
}

// Remind sends the reminders that are due (the hub runs it every minute).
func (s *Server) Remind(ctx context.Context) {
	rm := s.store.Notifications(ctx).Reminders
	if !rm.Enabled {
		return
	}
	rm = rm.normalized()
	due, err := s.store.claimReminders(ctx, time.Duration(rm.EveryMinutes)*time.Minute, rm.Max)
	if err != nil {
		s.log.Error("reminders", "err", err)
		return
	}
	for _, req := range due {
		s.log.Info("reminder", "id", req.ID, "n", req.Reminders, "waiting", time.Since(req.Created).Round(time.Minute))
		s.notify(ctx, req)
	}
}

// reminderNote prefixes a reminder ("" for the first announcement).
func reminderNote(req *Request) string {
	if req.Reminders == 0 {
		return ""
	}
	return fmt.Sprintf("Reminder: still waiting after %s. ", waited(time.Since(req.Created)))
}

func waited(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 2*time.Hour:
		return fmt.Sprintf("1 h %d min", int(d.Minutes())-60)
	default:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
}

// eventSuffix keeps reminder event ids distinct from the first announcement.
func eventSuffix(req *Request) string {
	if req.Reminders == 0 {
		return ""
	}
	return fmt.Sprintf("_r%d", req.Reminders)
}
