package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/desktop"
	"github.com/EfraHdz-git/owlid/internal/gateway"
)

// Desktop notifications for the developer at this machine: new company
// tools for their agents, and decisions on their own parked requests.

func (d *Daemon) toast(title, text, url string) {
	go func() {
		if err := desktop.Notify(title, text, url); err != nil {
			d.log.Debug("desktop notification not shown", "err", err)
		}
	}()
}

// hubLink is a page on the hub ("" without one).
func (d *Daemon) hubLink(path string) string {
	if d.hub == nil {
		return ""
	}
	return strings.TrimRight(d.hub.URL(), "/") + path
}

// seenTools is what the developer was last told about: server -> tools.
type seenTools map[string][]string

func (d *Daemon) seenPath() string {
	if d.stateDir == "" {
		return ""
	}
	return filepath.Join(d.stateDir, "catalog-seen.json")
}

// ApplyCatalog runs the company servers from the catalog and tells the
// developer what changed for them since they were last told.
func (d *Daemon) ApplyCatalog(ctx context.Context, cat gateway.CompanyCatalog) {
	d.Company().Apply(ctx, cat)
	now := seenTools{}
	needs := map[string]string{}
	titles := map[string]string{}
	for _, s := range d.Company().List().Servers {
		titles[s.Name] = s.Title
		if s.NeedsCredential {
			needs[s.Name] = s.Title
			continue
		}
		for _, t := range s.Tools {
			now[s.Name] = append(now[s.Name], t.Name)
		}
		sort.Strings(now[s.Name])
	}
	var before seenTools
	if p := d.seenPath(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(data, &before)
		}
		data, _ := json.Marshal(now)
		_ = os.WriteFile(p, data, 0o600)
	}
	if before == nil && d.seenPath() != "" {
		before = seenTools{} // first run on this machine: everything is new
	}
	for _, n := range catalogNews(before, now, titles) {
		d.toast("Owlid: company tools", n.text, d.hubLink("/console/tools?server="+url.QueryEscape(n.server)))
	}
	for name, t := range needs {
		d.toast("Owlid: token needed", t+" needs your own token before your agents can use it. Click to add it.",
			d.hubLink("/console/tools?server="+url.QueryEscape(name)))
	}
}

type news struct{ server, text string }

// catalogNews describes added tools and removed servers.
func catalogNews(before, now seenTools, titles map[string]string) []news {
	var out []news
	for server, tools := range now {
		var added []string
		for _, t := range tools {
			if !contains(before[server], t) {
				added = append(added, t)
			}
		}
		if len(added) > 0 {
			out = append(out, news{server, fmt.Sprintf("New for your agents: %s (%s). Click for what it does and how to use it.", titles[server], strings.Join(added, ", "))})
		}
	}
	for server := range before {
		if _, ok := now[server]; !ok {
			out = append(out, news{server, fmt.Sprintf("Your agents no longer have %s: the company removed it or changed your access.", server)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].text < out[j].text })
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// toastParkedDecision tells the developer that a request their agent
// stopped waiting for was decided.
func (d *Daemon) toastParkedDecision(req approval.Request, approved bool, by string) {
	action := req.ToolCall.Normalized.Command
	if action == "" {
		action = strings.Join(req.ToolCall.Normalized.Paths, " ")
	}
	if len(action) > 120 {
		action = action[:117] + "..."
	}
	by = strings.TrimPrefix(by, "hub:")
	if approved {
		d.toast("Owlid: request approved", fmt.Sprintf("%s approved: %s. Tell your agent to continue; it may retry that exact action once.", by, action), d.hubLink("/r/"+req.ID))
		return
	}
	d.toast("Owlid: request denied", fmt.Sprintf("%s denied: %s. Your agent should not retry it.", by, action), d.hubLink("/r/"+req.ID))
}
