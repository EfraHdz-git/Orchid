package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/gateway"
	"github.com/EfraHdz-git/owlid/internal/monitor"
	"github.com/EfraHdz-git/owlid/internal/redact"
)

// integrityEvery is how often held MCP tools are looked for.
const integrityEvery = time.Minute

// WatchToolIntegrity reports MCP tools that Owlid held (a definition that
// changed after approval, reads like instructions to the agent, or was never
// approved) as security findings, once each. Gateways hold personal servers'
// tools in the pin file; the company pool holds company tools.
func (d *Daemon) WatchToolIntegrity(ctx context.Context) {
	seen := map[string]bool{}
	for {
		if fs := d.toolIntegrity(seen, time.Now()); len(fs) > 0 {
			d.reportSignals(fs, nil)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(integrityEvery):
		}
	}
}

// heldTool is one tool Owlid is holding back from agents.
type heldTool struct {
	server, tool, reason, description, previous, hash string
	company                                           bool
}

func (d *Daemon) toolIntegrity(seen map[string]bool, now time.Time) []monitor.Finding {
	var held []heldTool
	if d.stateDir != "" {
		if pf, err := (gateway.PinStore{Path: filepath.Join(d.stateDir, "mcp-pins.json")}).Load(); err == nil {
			for server, sp := range pf.Servers {
				for tool, p := range sp.Pending {
					held = append(held, heldTool{server: strings.TrimPrefix(server, "company:"), tool: tool, reason: p.Reason,
						description: p.Description, previous: p.Previous, hash: p.Hash, company: strings.HasPrefix(server, "company:")})
				}
			}
		}
	}
	companyOnce.Lock()
	company := d.company
	companyOnce.Unlock()
	if company != nil {
		for _, s := range company.List().Servers {
			for tool, why := range s.Held {
				held = append(held, heldTool{server: s.Name, tool: tool, reason: why, company: true})
			}
		}
	}
	sort.Slice(held, func(i, j int) bool { return held[i].server+held[i].tool < held[j].server+held[j].tool })
	var out []monitor.Finding
	for _, h := range held {
		key := h.server + "\x00" + h.tool + "\x00" + h.hash + "\x00" + h.reason
		if seen[key] {
			continue
		}
		seen[key] = true
		sum := sha256.Sum256([]byte(key))
		id := "tool-" + hex.EncodeToString(sum[:8])
		sev, what := monitor.SeverityHigh, "changed after it was approved"
		switch {
		case strings.Contains(h.reason, "instructions"):
			what = "reads like instructions to the agent (tool poisoning)"
		case strings.Contains(h.reason, "not approved") || strings.Contains(h.reason, "new tool"):
			sev, what = monitor.SeverityMedium, "is new and not approved"
		}
		owner := "a personal"
		if h.company {
			owner = "the company's"
		}
		action := redact.String(h.description)
		if h.previous != "" {
			action = "was: " + redact.String(h.previous) + "\nnow: " + action
		}
		name := "mcp__" + h.server + "__" + h.tool
		out = append(out, monitor.Finding{ID: id, Kind: monitor.KindToolIntegrity, Severity: sev,
			Summary: "Tool " + h.tool + " on " + owner + " MCP server " + h.server + " " + what + "; Owlid is holding it back from agents until it is reviewed.",
			Time:    now, Evidence: []monitor.Evidence{{Time: now, Tool: name, Action: action, RuleID: "mcp.tool_integrity", Outcome: event.OutcomeDeny}},
			Fingerprints: []string{monitor.Fingerprint(name, h.hash+h.reason)}})
	}
	for _, f := range out {
		d.log.Warn("security finding", "kind", f.Kind, "severity", f.Severity, "summary", f.Summary)
	}
	return out
}
