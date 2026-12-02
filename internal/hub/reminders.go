package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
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
	digested := s.digest(ctx, due)
	for _, req := range due {
		s.log.Info("reminder", "id", req.ID, "n", req.Reminders, "waiting", time.Since(req.Created).Round(time.Minute))
		if len(digested) == 0 {
			s.notify(ctx, req)
		} else {
			s.notifyPeople(ctx, req, digested, true)
		}
	}
}

// digest sends one summary to each person with two or more requests due
// for a reminder, instead of a ping per request: most severe first, how
// long each has waited, the lead agent's suggestion, and the inbox link.
// It returns who got one.
func (s *Server) digest(ctx context.Context, due []*Request) map[string]bool {
	if len(due) < 2 {
		return nil
	}
	users, err := s.store.Users(ctx)
	if err != nil {
		return nil
	}
	ns := s.store.Notifications(ctx)
	away := s.store.Away(ctx)
	sent := map[string]bool{}
	for _, u := range users {
		if away[u.ID] {
			continue // per-request reminders still reach someone (see firstWave)
		}
		var mine []*Request
		for _, r := range due {
			if MayDecide(u, r) == nil {
				mine = append(mine, r)
			}
		}
		if len(mine) < 2 {
			continue
		}
		s.tellPerson(ctx, ns, u, fmt.Sprintf("Owlid: %d requests waiting for you", len(mine)), s.digestText(ctx, mine), "digest")
		sent[u.ID] = true
		s.log.Info("digest", "user", u.Name, "requests", len(mine))
	}
	return sent
}

func (s *Server) digestText(ctx context.Context, reqs []*Request) string {
	slices.SortStableFunc(reqs, func(a, b *Request) int {
		if d := tierRank[b.Tier] - tierRank[a.Tier]; d != 0 {
			return d
		}
		return a.Created.Compare(b.Created)
	})
	var b strings.Builder
	for _, r := range reqs {
		var ar approval.Request
		_ = json.Unmarshal(r.Data, &ar)
		owner := r.OwnerID
		if o, err := s.store.User(ctx, r.OwnerID); err == nil {
			owner = o.Display
		}
		fmt.Fprintf(&b, "- [%s] %s (%s, %s).%s\n", r.Tier, truncate(strings.Join(strings.Fields(rawAction(ar)), " "), 120), owner, waited(time.Since(r.Created)), leadNote(r))
	}
	b.WriteString("Open your inbox: " + s.cfg.URL + "/")
	return b.String()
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
