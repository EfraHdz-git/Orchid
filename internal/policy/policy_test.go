package policy

import (
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/event"
)

func TestBuiltinIsValid(t *testing.T) {
	f := Builtin()
	if len(f.Rules) < 20 {
		t.Fatalf("built-in pack looks truncated: %d rules", len(f.Rules))
	}
}

func TestParseRejectsBadPolicies(t *testing.T) {
	cases := map[string]string{
		"unknown field":   "version: 1\nrules: []\nbogus: 1\n",
		"wrong version":   "version: 2\nrules: []\n",
		"missing id":      "version: 1\nrules:\n  - {tier: low, decision: allow, match: {kind: [web]}}\n",
		"bad decision":    "version: 1\nrules:\n  - {id: a, tier: low, decision: maybe, match: {kind: [web]}}\n",
		"bad tier":        "version: 1\nrules:\n  - {id: a, tier: huge, decision: allow, match: {kind: [web]}}\n",
		"empty match":     "version: 1\nrules:\n  - {id: a, tier: low, decision: allow, match: {}}\n",
		"no program":      "version: 1\nrules:\n  - {id: a, tier: low, decision: allow, match: {command: {subcommand: [x]}}}\n",
		"cmd not shell":   "version: 1\nrules:\n  - {id: a, tier: low, decision: allow, match: {kind: [web], command: {program: [x]}}}\n",
		"path_not alone":  "version: 1\nrules:\n  - {id: a, tier: low, decision: allow, match: {kind: [web], path_not: [x]}}\n",
		"duplicate id":    "version: 1\nrules:\n  - {id: a, tier: low, decision: allow, match: {kind: [web]}}\n  - {id: a, tier: low, decision: allow, match: {kind: [web]}}\n",
		"bad glob":        "version: 1\nrules:\n  - {id: a, tier: low, decision: allow, match: {path: ['[']}}\n",
		"bad default":     "version: 1\ndefault: {decision: allow}\nrules: []\n",
		"unknown kind":    "version: 1\nrules:\n  - {id: a, tier: low, decision: allow, match: {kind: [teleport]}}\n",
		"not yaml at all": "{{{",
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src), name); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func mustParse(t *testing.T, src string) *File {
	t.Helper()
	f, err := Parse([]byte(src), "test")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestMergeCannotWeakenCriticalRules(t *testing.T) {
	disable := mustParse(t, "version: 1\ndisable: [secrets.files]\nrules: []\n")
	if _, err := Merge(Builtin(), disable); err == nil || !strings.Contains(err.Error(), "cannot disable critical") {
		t.Fatalf("disable critical: err=%v", err)
	}
	replace := mustParse(t, "version: 1\nrules:\n  - {id: secrets.files, tier: low, decision: allow, match: {kind: [web]}}\n")
	if _, err := Merge(Builtin(), replace); err == nil || !strings.Contains(err.Error(), "cannot replace critical") {
		t.Fatalf("replace critical: err=%v", err)
	}
}

func TestMergeLetsRepoRelaxAndTighten(t *testing.T) {
	repo := mustParse(t, `version: 1
default: {decision: deny, tier: high, message: strict repo}
disable: [git.push]
rules:
  - id: git.force_push
    tier: high
    decision: deny
    message: never in this repo
    match: {command: {program: [git], subcommand: [push], flags_any: [force, f]}}
`)
	p, err := Merge(Builtin(), repo)
	if err != nil {
		t.Fatal(err)
	}
	ev := &Evaluator{policy: p}
	cases := map[string]struct {
		d    Decision
		rule string
	}{
		"git push origin main":    {Deny, ""},               // git.push disabled, so the strict default applies
		"git push --force":        {Deny, "git.force_push"}, // replaced and tightened
		"some-unknown-tool --run": {Deny, ""},
	}
	for cmd, want := range cases {
		got := ev.Evaluate(shellCall(cmd))
		if got.Decision != want.d || got.RuleID != want.rule {
			t.Errorf("%q: got %s/%q, want %s/%q", cmd, got.Decision, got.RuleID, want.d, want.rule)
		}
	}
}

func TestOpaqueIsConfigurableAndOfflineDefers(t *testing.T) {
	relaxed := mustParse(t, "version: 1\nopaque: {decision: allow, tier: medium}\nrules: []\n")
	p, err := Merge(Builtin(), relaxed)
	if err != nil {
		t.Fatal(err)
	}
	ev := &Evaluator{policy: p}
	if got := ev.Evaluate(shellCall(`$EDITOR notes.txt`)); got.Decision != Allow || got.RuleID != OpaqueRuleID {
		t.Fatalf("relaxed opaque: %s/%s", got.Decision, got.RuleID)
	}
	if got := ev.Evaluate(shellCall(`$EDITOR x; cat .env`)); got.Decision != Deny {
		t.Fatalf("rules must still apply to the analyzable parts: %s", got.Decision)
	}
	base, _ := Merge(Builtin())
	if got := (&Evaluator{policy: base}).Evaluate(shellCall(`eval "$X"`)); got.Decision != Escalate {
		t.Fatalf("default opaque: %s", got.Decision)
	}
	offline := &Evaluator{policy: CriticalOnly(base)}
	if got := offline.Evaluate(shellCall(`eval "$X"`)); got.Decision != Allow {
		t.Fatalf("offline opaque must defer to the agent, got %s", got.Decision)
	}
	if _, err := Parse([]byte("version: 1\nopaque: {decision: maybe, tier: low}\nrules: []\n"), "bad"); err == nil {
		t.Fatal("invalid opaque accepted")
	}
}

func TestMostSevereWinsRegardlessOfOrder(t *testing.T) {
	f := mustParse(t, `version: 1
rules:
  - {id: deny-last-tier-low, tier: low, decision: deny, match: {command: {program: [tool]}}}
  - {id: allow-first, tier: critical, decision: allow, match: {command: {program: [tool]}}}
  - {id: escalate-high, tier: high, decision: escalate, match: {command: {program: [tool]}}}
`)
	p, err := Merge(f)
	if err != nil {
		t.Fatal(err)
	}
	got := (&Evaluator{policy: p}).Evaluate(shellCall("tool"))
	if got.Decision != Deny || got.RuleID != "deny-last-tier-low" {
		t.Fatalf("got %s/%s", got.Decision, got.RuleID)
	}
	if got.Tier != event.TierLow {
		t.Fatalf("tier %s", got.Tier)
	}
}
