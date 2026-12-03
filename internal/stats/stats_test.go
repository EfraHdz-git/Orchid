package stats

import (
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/event"
)

func entry(at time.Time, cwd string, out event.Outcome, by event.DecidedBy, rule string, tier event.Tier) audit.Entry {
	return audit.Entry{Time: at, ToolCall: event.ToolCall{Cwd: cwd},
		Decision: event.Decision{Outcome: out, DecidedBy: by, RuleID: rule, Tier: tier}}
}

func TestDaily(t *testing.T) {
	d1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	es := []audit.Entry{
		entry(d1, "/w/api", event.OutcomeAllow, event.DecidedByRules, "git.read", event.TierLow),
		entry(d1, "/w/api", event.OutcomeAllow, event.DecidedByRules, "build.go", event.TierLow),
		entry(d1, "/w/api", event.OutcomeAllow, event.DecidedByLeadAgent, "packages.install", event.TierMedium),
		entry(d1, "/w/api", event.OutcomeAsk, event.DecidedByRules, "git.push", event.TierMedium),
		entry(d1, "/w/api", event.OutcomeDeny, event.DecidedByRules, "secrets.shell_read", event.TierCritical),
		entry(d1, "/w/api", event.OutcomeAllow, event.DecidedByGrant, "git.push", event.TierMedium), // a retry: not counted
		entry(d1.Add(24*time.Hour), "/w/web", event.OutcomeAllow, event.DecidedByHuman("hub:st"), "git.push", event.TierMedium),
	}
	got := Daily(es)
	if len(got) != 2 {
		t.Fatalf("two repo-days: %+v", got)
	}
	a := got[0]
	if a.Day != "2026-12-01" || a.Repo != "api" || a.Total != 5 || a.Auto != 2 || a.Lead != 1 || a.Human != 1 || a.Denied != 1 || a.NearMiss != 1 {
		t.Fatalf("api: %+v", a)
	}
	if b := got[1]; b.Repo != "web" || b.Human != 1 || b.Total != 1 {
		t.Fatalf("web: %+v", b)
	}
}

func TestRepoName(t *testing.T) {
	for remote, want := range map[string]string{
		"https://user:tok@github.com/acme/api.git": "github.com/acme/api",
		"git@github.com:acme/web.git":              "github.com/acme/web",
	} {
		if got := RepoName(event.ToolCall{Repo: &event.Repo{Remote: remote}}); got != want {
			t.Errorf("%s: %s", remote, got)
		}
	}
	if got := RepoName(event.ToolCall{Cwd: `C:\work\billing`}); got != "billing" {
		t.Errorf("folder: %s", got)
	}
}
