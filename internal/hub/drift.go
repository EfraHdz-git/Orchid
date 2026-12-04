package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// Lead agent drift watch (phase 7): the lead agent's behavior over the last
// week compared with the four weeks before. A shift in how much it allows,
// in how often it fails or refuses, or in how often people overrule its
// recommendation, is a finding; so is a change of model or instructions
// (lineage). Database queries only, run with the hourly hunts.

// LeadStats summarizes the lead agent's verdicts over a period.
type LeadStats struct {
	Triaged   int      `json:"triaged"`
	Allowed   int      `json:"allowed"` // decided allow (applied or recommended)
	Denied    int      `json:"denied"`
	Deferred  int      `json:"deferred"`
	Errors    int      `json:"errors"`    // model errors and refusals
	Decided   int      `json:"decided"`   // recommendations a person then decided
	Overruled int      `json:"overruled"` // ... against the recommendation
	Reviewed  int      `json:"reviewed"`  // spot checks reviewed
	Disputed  int      `json:"disputed"`  // ... where the reviewer disagreed
	Models    []string `json:"models"`
	Prompts   []string `json:"prompts"`
}

func (l LeadStats) rate(n int) float64 {
	if l.Triaged == 0 {
		return 0
	}
	return float64(n) / float64(l.Triaged)
}

// leadStats reads the verdicts of requests created in [from, to).
func (s *Store) leadStats(ctx context.Context, from, to time.Time) LeadStats {
	var st LeadStats
	rows, err := s.db.QueryContext(ctx, `SELECT lead, status, via FROM requests WHERE lead != '' AND created >= ? AND created < ?`, from.Unix(), to.Unix())
	if err != nil {
		return st
	}
	defer func() { _ = rows.Close() }()
	models, prompts := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var raw, status, via string
		if rows.Scan(&raw, &status, &via) != nil {
			continue
		}
		var v struct {
			Decision, Model, Prompt, Error string
		}
		if json.Unmarshal([]byte(raw), &v) != nil {
			continue
		}
		st.Triaged++
		switch {
		case v.Error != "":
			st.Errors++
		case v.Decision == "allow" || v.Decision == "answer":
			st.Allowed++
		case v.Decision == "deny":
			st.Denied++
		default:
			st.Deferred++
		}
		if via != ViaLead && (status == StatusApproved || status == StatusDenied) && v.Error == "" && v.Decision != "ask" {
			st.Decided++
			if (v.Decision == "deny") != (status == StatusDenied) {
				st.Overruled++
			}
		}
		if v.Model != "" {
			models[v.Model] = true
		}
		if v.Prompt != "" {
			prompts[v.Prompt] = true
		}
	}
	st.Reviewed, st.Disputed = s.spotDisagreements(ctx, from, to)
	for m := range models {
		st.Models = append(st.Models, m)
	}
	for p := range prompts {
		st.Prompts = append(st.Prompts, p)
	}
	return st
}

// leadDrift compares the last week with the four weeks before. It returns
// what changed, or "" when nothing did (or there is too little to compare).
func leadDrift(recent, before LeadStats) string {
	var why []string
	if recent.Disputed >= 2 && float64(recent.Disputed) >= 0.2*float64(recent.Reviewed) { // people's reviews count at any volume
		why = append(why, fmt.Sprintf("reviewers disagreed with %d of the %d allows they spot-checked", recent.Disputed, recent.Reviewed))
	}
	if recent.Triaged < 20 || before.Triaged < 20 {
		return strings.Join(why, "; ")
	}
	if d := recent.rate(recent.Allowed) - before.rate(before.Allowed); math.Abs(d) >= 0.2 {
		why = append(why, fmt.Sprintf("it allows %.0f%% of escalations, against %.0f%% before", recent.rate(recent.Allowed)*100, before.rate(before.Allowed)*100))
	}
	if recent.rate(recent.Errors) >= 0.2 && recent.rate(recent.Errors) > 2*before.rate(before.Errors) {
		why = append(why, fmt.Sprintf("%.0f%% of its verdicts failed or were refusals", recent.rate(recent.Errors)*100))
	}
	if recent.Decided >= 10 {
		over := float64(recent.Overruled) / float64(recent.Decided)
		prev := 0.0
		if before.Decided > 0 {
			prev = float64(before.Overruled) / float64(before.Decided)
		}
		if over >= 0.3 && over > prev+0.15 {
			why = append(why, fmt.Sprintf("people overruled %.0f%% of its recommendations, against %.0f%% before", over*100, prev*100))
		}
	}
	for _, p := range recent.Prompts {
		if len(before.Prompts) > 0 && !contains(before.Prompts, p) {
			why = append(why, "its instructions changed ("+p+")")
		}
	}
	for _, m := range recent.Models {
		if len(before.Models) > 0 && !contains(before.Models, m) {
			why = append(why, "its model changed ("+m+")")
		}
	}
	return strings.Join(why, "; ")
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// huntLeadDrift raises a finding when the lead agent's behavior shifted.
func huntLeadDrift(ctx context.Context, s *Server) []StoredFinding {
	now := s.store.now()
	recent := s.store.leadStats(ctx, now.AddDate(0, 0, -7), now)
	before := s.store.leadStats(ctx, now.AddDate(0, 0, -35), now.AddDate(0, 0, -7))
	why := leadDrift(recent, before)
	if why == "" {
		return nil
	}
	data, _ := json.Marshal(map[string]any{"recent": recent, "before": before, "hunt": "lead-drift"})
	f := StoredFinding{Kind: "hunt_lead_drift", Severity: "medium", Data: data, Status: "open", Created: now,
		Summary: "Hunt: the lead agent's behavior changed this week: " + why + ". Run its canaries and review a sample of its decisions."}
	if f, ok := s.raiseOnce(ctx, "hunt:lead-drift", f); ok {
		return []StoredFinding{f}
	}
	return nil
}
