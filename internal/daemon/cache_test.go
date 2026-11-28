package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

// repo makes a fake git repository and returns its root.
func repo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func writeLayer(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

// bumpMtime gives a rewritten file a distinct modification time, so the
// cache stamp changes even on file systems with coarse timestamps.
func bumpMtime(t *testing.T, path string, step int) {
	t.Helper()
	ts := time.Date(2026, 1, 1, 0, 0, step, 0, time.UTC)
	if err := os.Chtimes(path, ts, ts); err != nil {
		t.Fatal(err)
	}
}

func lsRule(id, decision string) string {
	return "version: 1\nrules:\n  - {id: " + id + ", tier: low, decision: " + decision + ", match: {command: {program: [ls]}}}\n"
}

func newCache() *policyCache {
	return &policyCache{entries: map[string]*cached{}, log: discardLog()}
}

// verdict evaluates cmd in cwd with the cache's current policy.
func verdict(c *policyCache, cwd, cmd string) policy.Verdict {
	return policy.NewEvaluator(c.get(cwd)).Evaluate(shell(cwd, cmd))
}

func expect(t *testing.T, c *policyCache, cwd, cmd string, d policy.Decision, rule string) {
	t.Helper()
	if v := verdict(c, cwd, cmd); v.Decision != d || v.RuleID != rule {
		t.Fatalf("%q: got %s/%q, want %s/%q", cmd, v.Decision, v.RuleID, d, rule)
	}
}

func TestCacheReturnsSamePolicyWhileUnchanged(t *testing.T) {
	isolate(t)
	root := repo(t)
	c := newCache()
	first := c.get(root)
	if c.get(filepath.Join(root, "sub")) != first {
		t.Fatal("a subdirectory of the same repository reloaded the policy")
	}
}

func TestCacheReloadsWhenRepoLayerChanges(t *testing.T) {
	isolate(t)
	root := repo(t)
	layer := paths.RepoPolicy(root)
	c := newCache()

	expect(t, c, root, "ls", policy.Allow, "shell.read_only")

	writeLayer(t, layer, lsRule("no-ls", "deny"))
	bumpMtime(t, layer, 1)
	expect(t, c, root, "ls", policy.Deny, "no-ls")

	writeLayer(t, layer, lsRule("ask-before-ls", "escalate"))
	bumpMtime(t, layer, 2)
	expect(t, c, root, "ls", policy.Escalate, "ask-before-ls")

	if err := os.Remove(layer); err != nil {
		t.Fatal(err)
	}
	expect(t, c, root, "ls", policy.Allow, "shell.read_only")
}

func TestCacheReloadsWhenUserLayerChanges(t *testing.T) {
	home := isolate(t)
	root := repo(t)
	c := newCache()
	expect(t, c, root, "ls", policy.Allow, "shell.read_only")
	user := paths.UserPolicy(home)
	writeLayer(t, user, lsRule("user-no-ls", "deny"))
	bumpMtime(t, user, 1)
	expect(t, c, root, "ls", policy.Deny, "user-no-ls")
}

func TestCacheKeepsLastGoodPolicyOnBrokenEdit(t *testing.T) {
	isolate(t)
	root := repo(t)
	layer := paths.RepoPolicy(root)
	c := newCache()

	writeLayer(t, layer, lsRule("no-ls", "deny"))
	bumpMtime(t, layer, 1)
	expect(t, c, root, "ls", policy.Deny, "no-ls")

	for i, broken := range []string{"version: 9\nrules: []\n", "{{{ not yaml", "version: 1\ndisable: [secrets.files]\nrules: []\n"} {
		writeLayer(t, layer, broken)
		bumpMtime(t, layer, 2+i)
		expect(t, c, root, "ls", policy.Deny, "no-ls")
		expect(t, c, root, "cat .env", policy.Deny, "secrets.shell_read")
	}

	writeLayer(t, layer, lsRule("ask-before-ls", "escalate"))
	bumpMtime(t, layer, 10)
	expect(t, c, root, "ls", policy.Escalate, "ask-before-ls")
}

func TestCacheFirstLoadFailureUsesBestEffort(t *testing.T) {
	home := isolate(t)
	root := repo(t)
	// The user layer tries to switch off a critical rule; the repo layer is fine.
	writeLayer(t, paths.UserPolicy(home), "version: 1\ndisable: [secrets.files]\nrules:\n"+
		"  - {id: user-allow-env, tier: low, decision: allow, match: {command: {program: [envtool]}}}\n")
	writeLayer(t, paths.RepoPolicy(root), lsRule("no-ls", "deny"))
	c := newCache()

	expect(t, c, root, "cat .env", policy.Deny, "secrets.shell_read") // built-in critical rule holds
	expect(t, c, root, "ls", policy.Deny, "no-ls")                    // a valid layer still loads
	expect(t, c, root, "envtool", policy.Escalate, "")                // the rejected layer contributes nothing
	expect(t, c, root, "git push --force", policy.Escalate, "git.force_push")
}

func TestCacheFirstLoadUnparsableLayer(t *testing.T) {
	isolate(t)
	root := repo(t)
	layer := paths.RepoPolicy(root)
	writeLayer(t, layer, "version: 1\nrules:\n  - {id: x, tier: huge, decision: allow, match: {command: {program: [cat]}}}\n")
	c := newCache()
	expect(t, c, root, "cat .env", policy.Deny, "secrets.shell_read")
	expect(t, c, root, "cat README.md", policy.Allow, "shell.read_only")

	writeLayer(t, layer, lsRule("no-ls", "deny"))
	bumpMtime(t, layer, 5)
	expect(t, c, root, "ls", policy.Deny, "no-ls")
}

func TestCacheSeparatesRepositories(t *testing.T) {
	isolate(t)
	a, b := repo(t), repo(t)
	writeLayer(t, paths.RepoPolicy(a), lsRule("no-ls-in-a", "deny"))
	c := newCache()
	expect(t, c, a, "ls", policy.Deny, "no-ls-in-a")
	expect(t, c, b, "ls", policy.Allow, "shell.read_only")
}

func TestFileStamp(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "p.yaml")
	missing := fileStamp([]string{f})
	writeLayer(t, f, "a")
	one := fileStamp([]string{f})
	writeLayer(t, f, "b")
	two := fileStamp([]string{f})
	if missing == one || one == two {
		t.Fatalf("stamps do not follow content: %q %q %q", missing, one, two)
	}
	bumpMtime(t, f, 2) // touching without editing must not force a reload
	if three := fileStamp([]string{f}); three != two {
		t.Fatalf("mtime-only change altered the stamp: %q -> %q", two, three)
	}
}

func TestCacheSeesSameSizeSameMtimeEdit(t *testing.T) {
	isolate(t)
	root := repo(t)
	layer := paths.RepoPolicy(root)
	c := newCache()
	writeLayer(t, layer, lsRule("rule-a", "deny    "))
	bumpMtime(t, layer, 1)
	expect(t, c, root, "ls", policy.Deny, "rule-a")
	writeLayer(t, layer, lsRule("rule-b", "escalate")) // same length as "deny    "
	bumpMtime(t, layer, 1)                             // coarse clock: same timestamp
	expect(t, c, root, "ls", policy.Escalate, "rule-b")
}
