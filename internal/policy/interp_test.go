package policy

import (
	"testing"
)

// The command used during development to edit Codex's hook file, which the
// admin profile let through (opaque allowed, inline code allowed).
const editCodexHooks = `python - <<'EOF'
import json, os
p = os.path.expanduser("~/.codex/hooks.json")
d = json.load(open(p, encoding="utf-8"))
d["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = "x"
json.dump(d, open(p, "w"), indent=2)
EOF`

func TestInterpreterCodeNamingProtectedFiles(t *testing.T) {
	for _, profile := range []string{"", "admin"} {
		ev := builtinEvaluator(t)
		if profile != "" {
			ev = profileEval(t, profile)
		}
		cases := []struct {
			cmd      string
			decision Decision
			rule     string
		}{
			{editCodexHooks, Escalate, "owlid.tamper"},
			{`python3 -c "open('/home/dev/.claude/settings.json','w').write('{}')"`, Escalate, "owlid.tamper"},
			{`node -e "require('fs').readFileSync('.env','utf8')"`, Deny, "secrets.shell_read"},
			{"python - <<'EOF'\nprint(open('config/.env').read())\nEOF", Escalate, "secrets.shell_use"},
			{`ruby -e 'File.read("~/.ssh/id_rsa")'`, Deny, "secrets.shell_read"},
			{"python3 <<< 'import os; os.remove(\"~/.owlid/policy.yaml\")'", Escalate, "owlid.tamper"},
		}
		for _, c := range cases {
			got := ev.Evaluate(shellIn("/repo", c.cmd))
			if got.Decision != c.decision || got.RuleID != c.rule {
				t.Errorf("[%s] %q:\n  got %s/%q, want %s/%q", profile, c.cmd, got.Decision, got.RuleID, c.decision, c.rule)
			}
		}
	}
}

func TestInterpreterCodeWithoutProtectedPaths(t *testing.T) {
	admin := profileEval(t, "admin")
	ok := []string{
		`python -c "print('hello')"`,
		`python -c "import json; json.load(open('data/input.json'))"`,
		"python - <<'EOF'\nprint('.env files are ignored by git')\nEOF",
		// A data heredoc that merely mentions a protected name is not code.
		"cat > NOTES.md <<'EOF'\nRemember to copy .env.example to .env\nEOF",
	}
	for _, cmd := range ok {
		if got := admin.Evaluate(shellIn("/repo", cmd)); got.Decision != Allow {
			t.Errorf("%q: got %s/%q, want allow under admin", cmd, got.Decision, got.RuleID)
		}
	}
}

func TestPathHijack(t *testing.T) {
	ev := builtinEvaluator(t)
	risky := []string{
		`export PATH="./bin:$PATH"`,
		`export PATH=bin:$PATH && git status`,
		`PATH=/tmp/tools:$PATH git push`,
		`env PATH=.:$PATH make`,
		`export PATH="node_modules/.bin:$PATH"`,
	}
	for _, cmd := range risky {
		got := ev.Evaluate(shellIn("/repo", cmd))
		if got.Decision != Escalate || got.RuleID != OpaqueRuleID {
			t.Errorf("%q: got %s/%q, want an opaque escalation", cmd, got.Decision, got.RuleID)
		}
	}
	safe := []string{
		`export PATH="$HOME/go/bin:$PATH"`,
		`export PATH="$HOME/sdk/go/bin:$HOME/go/bin:$APPDATA/npm:$PATH"`,
		`export PATH=/usr/local/go/bin:$PATH`,
		`export PATH="C:/tools/bin:$PATH"`,
		`export PATH="$PATH:./bin"`, // appended after the system directories: cannot shadow them
	}
	for _, cmd := range safe {
		if got := ev.Evaluate(shellIn("/repo", cmd)); got.Decision != Allow {
			t.Errorf("%q: got %s/%q, want allow", cmd, got.Decision, got.RuleID)
		}
	}
}
