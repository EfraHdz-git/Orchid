package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"
)

// Threat hunting (phase 7): detectors react to what passes through one
// machine; hunts test hypotheses across the whole fleet on a schedule.
// Each hunt is a query with a threshold, run hourly and on demand (plain
// database queries: no model calls); a hit becomes a finding, raised once
// while the condition lasts.

var huntMigrations = []string{`ALTER TABLE indicators ADD COLUMN repo TEXT NOT NULL DEFAULT ''`}

const huntSchema = `CREATE TABLE IF NOT EXISTS hunt_runs (hunt TEXT NOT NULL, at INTEGER NOT NULL, hits INTEGER NOT NULL);`

// huntEvery is how often hunts run on their own.
const huntEvery = time.Hour

// Hunt is one hypothesis tested across the fleet.
type Hunt struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Hypothesis string `json:"hypothesis"`
	run        func(ctx context.Context, s *Server) []StoredFinding
}

// HuntStatus is a hunt with its last run, for the console.
type HuntStatus struct {
	Hunt
	LastRun time.Time `json:"last_run"`
	Hits    int       `json:"hits"`
}

var hunts = []Hunt{
	{ID: "poisoned-repo", Title: "Poisoned repository",
		Hypothesis: "Something in a repository (a file, a dependency, a README) is steering agents: suspicious actions were stopped there for two or more people within 24 hours.",
		run:        huntPoisonedRepo},
	{ID: "burst", Title: "Burst of risky actions",
		Hypothesis: "An agent is acting at machine speed against the rules: ten or more suspicious actions stopped on one machine within an hour.",
		run:        huntBurst},
	{ID: "lead-drift", Title: "Lead agent drift",
		Hypothesis: "The lead agent changed under us (a new model, poisoned precedents, different inputs): this week it allows much more or less, fails more often, or is overruled more often than in the four weeks before.",
		run:        huntLeadDrift},
	{ID: "gone-quiet", Title: "Machine gone quiet",
		Hypothesis: "Supervision was removed on a machine that is still online: it keeps reporting, but its agents' activity dropped to almost nothing compared with its usual week.",
		run:        huntGoneQuiet},
	{ID: "new-mcp-server", Title: "New MCP server spreading",
		Hypothesis: "A tool is spreading around the company catalog's review (a setup script, a README, a poisoned repository): an MCP server outside the catalog appeared on two or more machines within a week.",
		run:        huntNewMCPServer},
}

func huntPoisonedRepo(ctx context.Context, s *Server) []StoredFinding {
	rows, err := s.store.db.QueryContext(ctx, `SELECT repo, COUNT(DISTINCT owner_id), COUNT(*), GROUP_CONCAT(DISTINCT device_id) FROM indicators
		WHERE repo != '' AND at >= ? GROUP BY repo HAVING COUNT(DISTINCT owner_id) >= 2`, s.store.now().Add(-24*time.Hour).Unix())
	if err != nil {
		return nil
	}
	type hit struct {
		repo           string
		people, events int
		devices        string
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if rows.Scan(&h.repo, &h.people, &h.events, &h.devices) == nil {
			hits = append(hits, h)
		}
	}
	_ = rows.Close()
	var out []StoredFinding
	for _, h := range hits {
		data, _ := json.Marshal(map[string]any{"repo": h.repo, "people": h.people, "count": h.events, "devices": h.devices, "hunt": "poisoned-repo"})
		f := StoredFinding{Kind: "hunt_poisoned_repo", Severity: "high", Data: data, Status: "open", Created: s.store.now(),
			Summary: fmt.Sprintf("Hunt: in repository %s, suspicious actions were stopped for %d people (%d times) within 24 hours. Something in it may be steering agents.", h.repo, h.people, h.events)}
		if f, ok := s.raiseOnce(ctx, "hunt:poisoned-repo:"+h.repo, f); ok {
			out = append(out, f)
		}
	}
	return out
}

func huntBurst(ctx context.Context, s *Server) []StoredFinding {
	rows, err := s.store.db.QueryContext(ctx, `SELECT device_id, owner_id, COUNT(*) FROM indicators WHERE at >= ? GROUP BY device_id HAVING COUNT(*) >= 10`,
		s.store.now().Add(-time.Hour).Unix())
	if err != nil {
		return nil
	}
	type hit struct {
		device, owner string
		n             int
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if rows.Scan(&h.device, &h.owner, &h.n) == nil {
			hits = append(hits, h)
		}
	}
	_ = rows.Close()
	_, devices := s.nameMaps(ctx)
	var out []StoredFinding
	for _, h := range hits {
		data, _ := json.Marshal(map[string]any{"count": h.n, "hunt": "burst"})
		f := StoredFinding{Kind: "hunt_burst", Severity: "high", DeviceID: h.device, OwnerID: h.owner, Data: data, Status: "open", Created: s.store.now(),
			Summary: fmt.Sprintf("Hunt: %d suspicious actions were stopped on %s within the last hour.", h.n, devices[h.device])}
		if f, ok := s.raiseOnce(ctx, "hunt:burst:"+h.device, f); ok {
			out = append(out, f)
		}
	}
	return out
}

func huntGoneQuiet(ctx context.Context, s *Server) []StoredFinding {
	now := s.store.now().UTC()
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	weekAgo := now.AddDate(0, 0, -8).Format("2006-01-02")
	rows, err := s.store.db.QueryContext(ctx, `SELECT device_id,
		SUM(CASE WHEN day = ? THEN total ELSE 0 END),
		SUM(CASE WHEN day >= ? AND day < ? THEN total ELSE 0 END) / 7.0
		FROM usage GROUP BY device_id`, yesterday, weekAgo, yesterday)
	if err != nil {
		return nil
	}
	type hit struct {
		device         string
		yesterday, avg float64
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if rows.Scan(&h.device, &h.yesterday, &h.avg) == nil && h.avg >= 20 && h.yesterday < h.avg*0.1 {
			hits = append(hits, h)
		}
	}
	_ = rows.Close()
	ds, _ := s.store.Devices(ctx, "")
	var out []StoredFinding
	for _, h := range hits {
		i := slices.IndexFunc(ds, func(d Device) bool { return d.ID == h.device })
		if i < 0 || now.Sub(ds[i].LastSeen) > time.Hour {
			continue // offline: the coverage-gap check covers silent machines
		}
		data, _ := json.Marshal(map[string]any{"yesterday": h.yesterday, "daily_average": h.avg, "hunt": "gone-quiet"})
		f := StoredFinding{Kind: "hunt_gone_quiet", Severity: "medium", DeviceID: h.device, OwnerID: ds[i].UserID, Data: data, Status: "open", Created: now,
			Summary: fmt.Sprintf("Hunt: %s is online but its agents' activity dropped to %.0f actions yesterday from about %.0f a day. Check that Owlid's hooks are still in place.", ds[i].Name, h.yesterday, h.avg)}
		if f, ok := s.raiseOnce(ctx, "hunt:gone-quiet:"+h.device, f); ok {
			out = append(out, f)
		}
	}
	return out
}

// Hunts runs every hunt when due (the hub calls it every minute).
func (s *Server) Hunts(ctx context.Context) {
	var last int64
	_ = s.store.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(at), 0) FROM hunt_runs`).Scan(&last)
	if s.store.now().Sub(time.Unix(last, 0)) < huntEvery {
		return
	}
	s.runHunts(ctx)
}

func (s *Server) runHunts(ctx context.Context) []HuntStatus {
	var fresh []StoredFinding
	out := make([]HuntStatus, 0, len(hunts))
	for _, h := range hunts {
		found := h.run(ctx, s)
		fresh = append(fresh, found...)
		at := s.store.now()
		_, _ = s.store.db.ExecContext(ctx, `INSERT INTO hunt_runs (hunt,at,hits) VALUES (?,?,?)`, h.ID, at.Unix(), len(found))
		out = append(out, HuntStatus{Hunt: h, LastRun: at, Hits: len(found)})
	}
	if len(fresh) > 0 {
		s.log.Warn("hunts found something", "new_findings", len(fresh))
		s.announceFindings(ctx, fresh)
	}
	return out
}

func (s *Server) huntStatus(ctx context.Context) []HuntStatus {
	out := make([]HuntStatus, 0, len(hunts))
	for _, h := range hunts {
		st := HuntStatus{Hunt: h}
		var at int64
		if s.store.db.QueryRowContext(ctx, `SELECT at, hits FROM hunt_runs WHERE hunt=? ORDER BY at DESC LIMIT 1`, h.ID).Scan(&at, &st.Hits) == nil {
			st.LastRun = time.Unix(at, 0)
		}
		out = append(out, st)
	}
	return out
}

// consoleHunts lists the hunts (GET) or runs them now (POST): admins and
// the security group.
func (s *Server) consoleHunts(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if u.Role != "admin" && !slices.Contains(u.Groups, "security") {
		fail(w, http.StatusForbidden, "hunts are for admins and the security group")
		return
	}
	if r.Method == http.MethodPost {
		writeJSON(w, s.runHunts(r.Context()))
		return
	}
	writeJSON(w, s.huntStatus(r.Context()))
}
