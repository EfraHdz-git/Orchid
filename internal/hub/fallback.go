package hub

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Fallback chains and availability (phase 6). Who may approve a request is
// unchanged (devices check it against the signed roster); what changes is
// who hears first. A routed request is announced to its own group first
// (role or extra group named in its approvers), skipping people who marked
// themselves unavailable. If nobody decides within the company's fallback
// delay, everyone else who may approve (higher roles) is told too. With no
// available direct approver, everyone eligible hears at once.

const availabilitySchema = `CREATE TABLE IF NOT EXISTS availability (user_id TEXT PRIMARY KEY, away INTEGER NOT NULL DEFAULT 0, since INTEGER NOT NULL);`

var fallbackMigrations = []string{`ALTER TABLE requests ADD COLUMN fallback INTEGER NOT NULL DEFAULT 0`}

// Fallback is the company's escalation delay (part of Notifications).
type Fallback struct {
	Enabled      bool `json:"enabled"`
	AfterMinutes int  `json:"after_minutes"`
}

func (f Fallback) after() time.Duration {
	return time.Duration(min(max(f.AfterMinutes, 5), 240)) * time.Minute
}

// Away lists the people who marked themselves unavailable.
func (s *Store) Away(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM availability WHERE away=1`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}

// SetAway records a person's availability.
func (s *Store) SetAway(ctx context.Context, userID string, away bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO availability (user_id,away,since) VALUES (?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET away=excluded.away, since=excluded.since`, userID, away, s.now().Unix())
	return err
}

func (s *Store) markFallback(ctx context.Context, id string) bool {
	res, err := s.db.ExecContext(ctx, `UPDATE requests SET fallback=1 WHERE id=? AND fallback=0`, id)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

func (s *Store) fallbackDone(ctx context.Context, id string) bool {
	var f int
	_ = s.db.QueryRowContext(ctx, `SELECT fallback FROM requests WHERE id=?`, id).Scan(&f)
	return f == 1
}

// direct reports whether u is in one of the request's own groups.
func direct(u *User, req *Request) bool {
	for _, g := range req.Approvers {
		g = strings.TrimPrefix(g, "@")
		if u.Role == g || slices.Contains(u.Groups, g) {
			return true
		}
	}
	return false
}

// firstWave is who hears about a request now: its available direct
// approvers while the fallback has not run, otherwise everyone eligible who
// is available. Unavailable people are skipped unless nobody else could
// decide.
func (s *Server) firstWave(ctx context.Context, req *Request, users []*User) map[string]bool {
	away := s.store.Away(ctx)
	eligible, available := map[string]bool{}, map[string]bool{}
	for _, u := range users {
		if MayDecide(u, req) == nil {
			eligible[u.ID] = true
			if !away[u.ID] {
				available[u.ID] = true
			}
		}
	}
	if len(available) == 0 {
		available = eligible
	}
	if !s.store.Notifications(ctx).Fallback.Enabled || len(req.Approvers) == 0 || s.store.fallbackDone(ctx, req.ID) {
		return available
	}
	wave := map[string]bool{}
	for _, u := range users {
		if available[u.ID] && direct(u, req) {
			wave[u.ID] = true
		}
	}
	if len(wave) == 0 { // nobody of the group is available: straight to the backups
		s.store.markFallback(ctx, req.ID)
		s.log.Info("no direct approver available; announcing to everyone eligible", "id", req.ID)
		return available
	}
	return wave
}

// Fallbacks tells the backups about routed requests nobody decided within
// the delay (the hub runs it every minute).
func (s *Server) Fallbacks(ctx context.Context) {
	fb := s.store.Notifications(ctx).Fallback
	if !fb.Enabled {
		return
	}
	due, err := s.store.queryRequests(ctx, `status='open' AND fallback=0 AND approvers!='[]' AND approvers!='null' AND created<=?`, s.store.now().Add(-fb.after()).Unix())
	if err != nil {
		return
	}
	users, _ := s.store.Users(ctx)
	for _, req := range due {
		wave := s.firstWave(ctx, req, users) // who already heard
		if !s.store.markFallback(ctx, req.ID) {
			continue
		}
		s.log.Info("fallback", "id", req.ID, "after", fb.after())
		s.notifyPeople(ctx, req, wave, false)
	}
}

// consoleAvailability is POST /api/console/me/availability {away}.
func (s *Server) consoleAvailability(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Away bool `json:"away"`
	}
	if decode(r, &in) != nil {
		fail(w, http.StatusBadRequest, "away is required")
		return
	}
	if err := s.store.SetAway(r.Context(), u.ID, in.Away); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("availability", "user", u.Name, "away", in.Away)
	writeJSON(w, map[string]bool{"away": in.Away})
}
