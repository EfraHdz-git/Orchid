// Package stats turns the device's audit log into daily counts per
// repository (data class D: numbers only, no commands or paths), which the
// hub sums into the team's report: how often agents ran without
// interrupting anyone, and near misses. Counts are per repository, never per
// person (principle P2).
package stats

import (
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/monitor"
)

// RepoDay is one repository's counts for one UTC day.
type RepoDay struct {
	Day      string `json:"day"` // YYYY-MM-DD, UTC
	Repo     string `json:"repo"`
	Total    int    `json:"total"`     // decisions (retries of approved actions excluded)
	Auto     int    `json:"auto"`      // allowed by the rules: ran without anyone
	Lead     int    `json:"lead"`      // settled by the lead agent
	Human    int    `json:"human"`     // a person was asked (prompt, phone, hub)
	Denied   int    `json:"denied"`    // blocked
	NearMiss int    `json:"near_miss"` // suspicious high or critical actions that were stopped or asked
}

// Daily counts entries by UTC day and repository.
func Daily(entries []audit.Entry) []RepoDay {
	byKey := map[string]*RepoDay{}
	for _, e := range entries {
		d := e.Decision
		if d.DecidedBy == event.DecidedByGrant {
			continue // the retry of an action a person already approved
		}
		day, repo := e.Time.UTC().Format("2006-01-02"), RepoName(e.ToolCall)
		k := day + "\x00" + repo
		r := byKey[k]
		if r == nil {
			r = &RepoDay{Day: day, Repo: repo}
			byKey[k] = r
		}
		r.Total++
		switch {
		case d.DecidedBy == event.DecidedByLeadAgent:
			r.Lead++
		case d.Outcome == event.OutcomeAllow && (d.DecidedBy == event.DecidedByRules || d.DecidedBy == ""):
			r.Auto++
		case d.Outcome == event.OutcomeDeny && (d.DecidedBy == event.DecidedByRules || d.DecidedBy == ""):
			r.Denied++
		default: // asked at the prompt, parked, or decided by a person remotely
			r.Human++
		}
		if monitor.IndicatorOf(d) {
			r.NearMiss++
		}
	}
	out := make([]RepoDay, 0, len(byKey))
	for _, r := range byKey {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day+out[i].Repo < out[j].Day+out[j].Repo })
	return out
}

// RepoName names a call's repository: its remote without credentials or
// scheme (github.com/org/repo), else the folder name.
func RepoName(tc event.ToolCall) string {
	if tc.Repo != nil && tc.Repo.Remote != "" {
		r := strings.TrimSuffix(tc.Repo.Remote, ".git")
		if u, err := url.Parse(r); err == nil && u.Host != "" {
			return u.Host + u.Path
		}
		if at := strings.Index(r, "@"); at >= 0 { // git@github.com:org/repo
			r = r[at+1:]
		}
		return strings.Replace(r, ":", "/", 1)
	}
	root := tc.Cwd
	if tc.Repo != nil && tc.Repo.Root != "" {
		root = tc.Repo.Root
	}
	if b := filepath.Base(filepath.Clean(strings.ReplaceAll(root, "\\", "/"))); b != "." && b != "/" {
		return b
	}
	return "(unknown)"
}
