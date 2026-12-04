package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/posture"
)

// The "new MCP server" hunt (phase 7). Devices report the MCP servers
// configured for their agents (name and what runs, nothing else). A server
// outside the company catalog that appeared on two or more machines within
// a week is a lead: a setup script or a README spreading a tool around the
// review, or a poisoned repository telling agents to add one. What each
// machine had at its first report is its baseline, not news.

const deviceMCPSchema = `CREATE TABLE IF NOT EXISTS device_mcp (device_id TEXT NOT NULL, agent TEXT NOT NULL, name TEXT NOT NULL,
  target TEXT NOT NULL, first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL, baseline INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (device_id, agent, name, target));`

// recordMCPServers stores what a device reported. Servers in the device's
// first report are its baseline. Devices on an older version send no list
// (nil), which neither sets nor uses the baseline.
func (s *Store) recordMCPServers(ctx context.Context, deviceID string, servers []posture.MCPServer) {
	if servers == nil {
		return
	}
	key := "mcp_baseline:" + deviceID
	baseline := s.setting(ctx, key) == "" // the first report listing servers (possibly none)
	if baseline {
		_ = s.setSetting(ctx, key, strconv.FormatInt(s.now().Unix(), 10))
	}
	now := s.now().Unix()
	for _, m := range servers {
		_, _ = s.db.ExecContext(ctx, `INSERT INTO device_mcp (device_id,agent,name,target,first_seen,last_seen,baseline) VALUES (?,?,?,?,?,?,?)
			ON CONFLICT(device_id,agent,name,target) DO UPDATE SET last_seen=excluded.last_seen`,
			deviceID, m.Agent, m.Name, m.Target, now, now, baseline)
	}
}

func huntNewMCPServer(ctx context.Context, s *Server) []StoredFinding {
	now := s.store.now()
	rows, err := s.store.db.QueryContext(ctx, `SELECT name, target, COUNT(DISTINCT device_id), GROUP_CONCAT(DISTINCT device_id), MIN(first_seen)
		FROM device_mcp WHERE baseline=0 AND first_seen >= ? AND last_seen >= ? GROUP BY name, target HAVING COUNT(DISTINCT device_id) >= 2`,
		now.AddDate(0, 0, -7).Unix(), now.Add(-24*time.Hour).Unix())
	if err != nil {
		return nil
	}
	type hit struct {
		name, target, devices string
		n                     int
		first                 int64
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if rows.Scan(&h.name, &h.target, &h.n, &h.devices, &h.first) == nil {
			hits = append(hits, h)
		}
	}
	_ = rows.Close()
	if len(hits) == 0 {
		return nil
	}
	catalog := map[string]bool{}
	if cs, err := s.store.Catalog(ctx); err == nil {
		for _, c := range cs {
			if c.Status == CatalogActive {
				catalog[c.Name] = true
			}
		}
	}
	_, names := s.nameMaps(ctx)
	var out []StoredFinding
	for _, h := range hits {
		if catalog[h.name] {
			continue
		}
		var machines []string
		for _, id := range strings.Split(h.devices, ",") {
			machines = append(machines, names[id])
		}
		data, _ := json.Marshal(map[string]any{"server": h.name, "target": h.target, "machines": machines, "hunt": "new-mcp-server"})
		f := StoredFinding{Kind: "hunt_new_mcp_server", Severity: "medium", Data: data, Status: "open", Created: now,
			Summary: fmt.Sprintf("Hunt: MCP server %q (%s), not in the company catalog, appeared on %d machines this week (%s). Find out where it came from; if it is wanted, add it to the catalog so its tools are reviewed.",
				h.name, h.target, h.n, strings.Join(machines, ", "))}
		if f, ok := s.raiseOnce(ctx, "hunt:new-mcp:"+h.name+":"+h.target, f); ok {
			out = append(out, f)
		}
	}
	return out
}
