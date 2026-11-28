package policy

import (
	"strings"
	"testing"
)

func profileEval(t *testing.T, name string, extra ...*File) *Evaluator {
	t.Helper()
	prof, err := Profile(name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Merge(append([]*File{Builtin(), prof}, extra...)...)
	if err != nil {
		t.Fatal(err)
	}
	return &Evaluator{policy: p, home: "/home/dev"}
}

func TestEveryProfileLoadsLockedAndKeepsTheFloor(t *testing.T) {
	if got := strings.Join(Profiles(), ","); got != "admin,junior,senior,staff" {
		t.Fatalf("profiles: %s", got)
	}
	for _, name := range Profiles() {
		f, err := Profile(name)
		if err != nil || !f.Locked {
			t.Fatalf("%s: err=%v locked=%v", name, err, f != nil && f.Locked)
		}
		ev := profileEval(t, name)
		floor := map[string]Decision{
			"cat .env":                      Deny,
			"echo x > ~/.owlid/policy.yaml": Escalate,
			"owlid uninstall claude-code":   Escalate,
		}
		for cmd, want := range floor {
			if got := ev.Evaluate(shellCall(cmd)); got.Decision != want {
				t.Errorf("%s: %q got %s, want %s (critical rules hold for every profile)", name, cmd, got.Decision, want)
			}
		}
	}
	if _, err := Profile("root"); err == nil {
		t.Fatal("unknown profile accepted")
	}
}

func TestProfilesDifferWhereTheyShould(t *testing.T) {
	type want struct {
		d         Decision
		approvers string
	}
	cases := map[string]map[string]want{
		"npm install left-pad": {
			"admin": {Allow, ""}, "staff": {Allow, ""}, "senior": {Allow, ""}, "junior": {Escalate, "@senior"}},
		"git push --force": {
			"admin": {Escalate, ""}, "staff": {Escalate, ""}, "senior": {Escalate, "@staff"}, "junior": {Escalate, "@staff"}},
		"terraform apply": {
			"admin": {Escalate, ""}, "staff": {Escalate, "@staff"}, "senior": {Escalate, "@staff"}, "junior": {Deny, ""}},
		"psql -c 'select 1'": {
			"admin": {Allow, ""}, "staff": {Escalate, ""}, "senior": {Escalate, "@staff"}, "junior": {Deny, ""}},
		"go test ./...": {
			"admin": {Allow, ""}, "staff": {Allow, ""}, "senior": {Allow, ""}, "junior": {Allow, ""}},
	}
	for cmd, byProfile := range cases {
		for profile, w := range byProfile {
			got := profileEval(t, profile).Evaluate(shellCall(cmd))
			if got.Decision != w.d || strings.Join(got.Approvers, ",") != w.approvers {
				t.Errorf("%s / %q: got %s %v, want %s %q", profile, cmd, got.Decision, got.Approvers, w.d, w.approvers)
			}
		}
	}
}

func TestLockedProfileCanBeTightenedButNotRelaxed(t *testing.T) {
	relax := map[string]string{
		"disable a profile rule":    "version: 1\ndisable: [packages.install]\nrules: []\n",
		"replace a profile rule":    "version: 1\nrules:\n  - {id: infra.mutate, tier: low, decision: allow, match: {kind: [web]}}\n",
		"re-route a profile rule":   "version: 1\nroute: {packages.install: ['@junior']}\nrules: []\n",
		"relax the opaque verdict":  "version: 1\nopaque: {decision: allow, tier: low}\nrules: []\n",
		"relax the default verdict": "version: 1\ndefault: {decision: allow, tier: low}\nrules: []\n",
	}
	junior, _ := Profile("junior")
	for name, src := range relax {
		if _, err := Merge(Builtin(), junior, mustParse(t, src)); err == nil {
			t.Errorf("%s: user layer relaxed a locked profile", name)
		}
	}
	tighten := mustParse(t, `version: 1
default: {decision: deny, tier: high}
rules:
  - {id: no-curl, tier: high, decision: deny, match: {command: {program: [curl]}}}
`)
	ev := profileEval(t, "junior", tighten)
	if got := ev.Evaluate(shellCall("curl https://x.dev")); got.Decision != Deny {
		t.Fatalf("tightening ignored: %s", got.Decision)
	}
	// The built-in layer is not locked: a profile may relax it (admin does).
	if got := profileEval(t, "admin").Evaluate(shellCall("curl https://x.dev")); got.Decision != Allow {
		t.Fatalf("admin: %s", got.Decision)
	}
}

func TestRouteValidation(t *testing.T) {
	bad := []string{
		"version: 1\nroute: {git.push: [senior]}\nrules: []\n",
		"version: 1\nroute: {git.push: []}\nrules: []\n",
		"version: 1\nrules:\n  - {id: a, tier: low, decision: allow, approvers: ['@x'], match: {kind: [web]}}\n",
	}
	for _, src := range bad {
		if _, err := Parse([]byte(src), "t"); err == nil {
			t.Errorf("accepted: %s", src)
		}
	}
	for _, src := range []string{
		"version: 1\nroute: {no.such.rule: ['@x']}\nrules: []\n",
		"version: 1\nroute: {shell.read_only: ['@x']}\nrules: []\n", // an allow rule
	} {
		if _, err := Merge(Builtin(), mustParse(t, src)); err == nil {
			t.Errorf("merge accepted: %s", src)
		}
	}
}
