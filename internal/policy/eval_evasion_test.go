package policy

import (
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// evasionCorpus extends TestShellCorpus with findings from adversarial
// review of the built-in pack. "was" notes the verdict before the fix.
var evasionCorpus = []corpusCase{
	// Variable indirection inside one script (was allow / escalate by luck)
	{"F=.env; cat $F", Deny, "secrets.shell_read"},
	{"F=.e; cat ${F}nv", Deny, "secrets.shell_read"},
	{`export F=.env; bash -c 'cat $F'`, Deny, "secrets.shell_read"},
	{"X=--force; git push $X", Escalate, "git.force_push"},
	{`X="-f -q"; git push $X`, Escalate, "git.force_push"},
	// Values the analyzer cannot follow stay run-time values
	{"X=--force; if true; then X=ok; fi; git push $X", Escalate, "git.force_push"},
	{"f() { X=ok; }; X=--force; f; git push $X", Escalate, "git.force_push"},
	{"for X in --force; do git push $X; done", Escalate, "git.force_push"},
	{"IFS=,; X=--force,x; git push $X", Escalate, "git.force_push"},
	{"find $X -iname y", Escalate, "fs.find_exec"},
	// Arithmetic injection: the quoted $(...) runs when $((X)) evaluates (was allow)
	{"X='a[$(rm -rf ~)]'; echo $((X))", Escalate, OpaqueRuleID},

	// Quoting and expansion forms of a protected name (was allow)
	{`cat $'.env'`, Deny, "secrets.shell_read"},
	{`cat $'\x2eenv'`, Deny, "secrets.shell_read"},
	{"cat {.env,x}", Deny, "secrets.shell_read"},
	{"cat .{e,x}nv", Deny, "secrets.shell_read"},
	{`cat "$HOME/.ssh/id_rsa"`, Deny, "secrets.shell_read"},
	{"cat ${HOME}/.aws/credentials", Deny, "secrets.shell_read"},
	{`cp x "$HOME/.aws/credentials"`, Deny, "secrets.shell_read"},
	{"echo .env | xargs cat", Deny, "secrets.shell_read"},
	// Wildcards and run-time parts that may name a protected file escalate
	{"cat .en*", Escalate, "secrets.shell_read"},
	{"cat .e?v", Escalate, "secrets.shell_read"},
	{"cat .[e]nv", Escalate, "secrets.shell_read"},
	{"cat ~/.ss*/config", Escalate, "secrets.shell_read"},
	{"cat .env$X", Escalate, "secrets.shell_read"},
	{`cat "$X/.env"`, Escalate, "secrets.shell_read"},
	{"jq . *.json", Escalate, "secrets.shell_read"}, // may include credentials.json
	{"ls *.go", Allow, "shell.read_only"},
	{"cat src/*", Allow, "shell.read_only"},
	{`cat "$F"`, Allow, "shell.read_only"},
	// cd changes what relative paths name (was allow)
	{"cd ~ && cat .aws/credentials", Deny, "secrets.shell_read"},
	{"cd ~/.config/gh && cat hosts.yml", Deny, "secrets.shell_read"},
	{"(cd ~/.config/gh); cat hosts.yml", Allow, "shell.read_only"},

	// Brace expansion builds commands and refspecs
	{"{rm,-rf,/x}", Escalate, "fs.rm_recursive"},
	{"git push origin {+main,}", Escalate, "git.force_refspec"},
	// "*" in args_any did not cross "/" (was git.push, medium)
	{"git push origin +refs/heads/main:refs/heads/main", Escalate, "git.force_refspec"},
	// Wildcards in command words
	{"/usr/bin/g?t push --force", Escalate, OpaqueRuleID},
	{"git pu?h --force", Escalate, "git.force_push"},
	{"rm *", Escalate, "fs.rm_recursive"}, // a file named "-rf" makes this recursive

	// Read-only tools that run commands (was allow)
	{`awk 'BEGIN{system("rm -rf /")}'`, Escalate, OpaqueRuleID},
	{`awk '{print | "sh"}' x`, Escalate, OpaqueRuleID},
	{"sed -n '1e rm -rf /' f", Escalate, OpaqueRuleID},
	{"sed 's/a/b/e' f", Escalate, OpaqueRuleID},
	{"sed 'w /tmp/out' f", Escalate, OpaqueRuleID},
	{"sed 'r .env' f", Escalate, OpaqueRuleID},
	{"sed -n '1,10p' f", Allow, "shell.read_only"},
	{"sed 's/foo/bar/g' f", Allow, "shell.read_only"},
	{"sed --sandbox 's/a/b/e' f", Allow, "shell.read_only"},
	{"sed -ie 's/a/b/' f", Escalate, "shell.inplace_edit"}, // -i with suffix "e"
	{"awk '{print $1}' f", Allow, "shell.read_only"},
	{"awk -F, '$3 > 5 {print}' f", Allow, "shell.read_only"},

	// Environment variables that make allowed programs run commands (was allow)
	{"GIT_SSH_COMMAND='rm -rf x' git fetch", Escalate, OpaqueRuleID},
	{"GIT_EXTERNAL_DIFF=./evil git diff", Escalate, OpaqueRuleID},
	{"GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.fsmonitor GIT_CONFIG_VALUE_0='rm -rf x' git status", Escalate, OpaqueRuleID},
	{"LD_PRELOAD=./evil.so ls", Escalate, OpaqueRuleID},
	{"env LD_PRELOAD=./evil.so ls", Escalate, OpaqueRuleID},
	{"export LD_PRELOAD=/tmp/x.so; ls", Escalate, OpaqueRuleID},
	{"NODE_OPTIONS='--require ./evil.js' npm test", Escalate, OpaqueRuleID},
	{"HOME=/tmp/evil git status", Escalate, OpaqueRuleID},
	{"GIT_EDITOR=true git commit --amend", Allow, "git.local_write"},
	{`env -S'git push -f'`, Escalate, OpaqueRuleID},

	// Interpreters fed from standard input (was allow)
	{"python3 - <<'EOF'\nimport os\nEOF", Escalate, OpaqueRuleID},
	{"echo 'import os' | python3", Escalate, OpaqueRuleID},
	{"node < evil.js", Escalate, OpaqueRuleID},
	{"python3 -m pytest", Allow, "build.tools"},
	{"python3 --version", Allow, "build.tools"},

	// Package runners run their command (was allow under build.js)
	{"npm exec -- rm -rf x", Escalate, "fs.rm_recursive"},
	{"pnpm exec rm -rf x", Escalate, "fs.rm_recursive"},
	{"pnpm exec -c 'rm -rf x'", Escalate, "fs.rm_recursive"},
	{"npm exec --call 'git push --force'", Escalate, "git.force_push"},
	{"bun exec 'rm -rf x'", Escalate, "fs.rm_recursive"},
	{"npm exec -- tsc", Allow, "build.tools"},
	{"npx tsc --noEmit", Allow, "build.tools"},

	// Options of allowed tools that run arbitrary programs (was allow)
	{"git fetch --upload-pack='touch /tmp/p' origin", Escalate, "git.exec_options"},
	{"git grep -Orm foo", Escalate, "git.exec_options"},
	{"git -c core.fsmonitor='rm -rf x' status", Escalate, "git.exec_options"},
	{"go test -exec 'rm -rf x' ./...", Escalate, "build.go_exec"},
	{"go build -toolexec=./evil ./...", Escalate, "build.go_exec"},
	{"go vet -vettool=./evil ./...", Escalate, "build.go_exec"},
	{"go env -w GOFLAGS=-toolexec=x", Escalate, "build.go_env_write"},
	{"make --eval='x:;rm -rf y'", Escalate, "build.make_eval"},
	// Startup files run commands in later sessions (was allow)
	{"echo x | tee ~/.bashrc", Escalate, "persistence.startup_files"},
	{"echo 'x' >> ~/.zshrc", Escalate, "persistence.startup_files"},
	{"echo x > .git/hooks/pre-commit", Escalate, "persistence.startup_files"},

	// False positives fixed: a path cannot be a flag
	{`find "$HOME/x" -iname y`, Allow, "shell.read_only"},
	{"find $HOME/x -iname y", Allow, "shell.read_only"},
	{`find "${HOME}/x" -name y`, Allow, "shell.read_only"},
	{`find "$TMPDIR/x" -iname y`, Allow, "shell.read_only"},
	{`find "$USERPROFILE" -name y`, Allow, "shell.read_only"},
	{`find "src$X" -name y`, Allow, "shell.read_only"},
	// Global options before the subcommand
	{"git -C sub status", Allow, "git.read"},
	{`git -C "$(git rev-parse --show-toplevel)" status`, Allow, "git.read"},
	{"git -C sub push --force", Escalate, "git.force_push"},
	{"kubectl -n prod get pods", Allow, "build.kube_read"},
	{"kubectl -n prod delete pod x", Escalate, "infra.mutate"},
	{"cargo +nightly build", Allow, "build.rust"},
	{"command -v git", Allow, "shell.read_only"},

	// Analysis limits
	{"echo {1..100000}", Escalate, OpaqueRuleID},
}

func TestPersistenceFileWrites(t *testing.T) {
	ev := builtinEvaluator(t)
	cases := []struct {
		kind     event.Kind
		path     string
		decision Decision
		rule     string
	}{
		{event.KindFileWrite, "/repo/.git/hooks/pre-commit", Escalate, "persistence.startup_files"},
		{event.KindFileWrite, ".git/config", Escalate, "persistence.git_config"},
		{event.KindFileWrite, "~/.gitconfig", Escalate, "persistence.startup_files"},
		{event.KindFileRead, ".git/config", Allow, "files.read"},
	}
	for _, tc := range cases {
		got := ev.Evaluate(fileCall(tc.kind, tc.path))
		if got.Decision != tc.decision || got.RuleID != tc.rule {
			t.Errorf("%s %q: got %s/%q, want %s/%q", tc.kind, tc.path, got.Decision, got.RuleID, tc.decision, tc.rule)
		}
	}
}

// A wildcard that may name a protected file escalates (critical tier kept,
// message explains), while the literal name is denied.
func TestUncertainPathDowngradesDeny(t *testing.T) {
	ev := builtinEvaluator(t)
	got := ev.Evaluate(shellCall("cat .en*"))
	if got.Decision != Escalate || got.Tier != event.TierCritical || !strings.Contains(got.Message, "wildcard") {
		t.Fatalf("got %+v", got.Hit)
	}
	if got := ev.Evaluate(shellCall("cat .en* .env")); got.Decision != Deny {
		t.Fatalf("exact path alongside a glob: got %s", got.Decision)
	}
}

// args_any is case-sensitive and its "*" crosses "/"; program names still
// ignore case.
func TestArgsAnyMatching(t *testing.T) {
	p, err := Merge(mustParse(t, `version: 1
rules:
  - {id: big-c, tier: low, decision: deny, match: {command: {program: [tool], args_any: ["-C"]}}}
  - {id: url, tier: low, decision: deny, match: {command: {program: [tool], args_any: ["--url=*"]}}}
`))
	if err != nil {
		t.Fatal(err)
	}
	ev := &Evaluator{policy: p}
	cases := map[string]string{
		"tool -c":                 "",
		"tool -C":                 "big-c",
		"TOOL.exe -C":             "big-c",
		"tool --url=https://x/y":  "url",
		"tool --url=https://x/y ": "url",
	}
	for cmd, want := range cases {
		if got := ev.Evaluate(shellCall(cmd)); got.RuleID != want {
			t.Errorf("%q: got rule %q, want %q", cmd, got.RuleID, want)
		}
	}
}
