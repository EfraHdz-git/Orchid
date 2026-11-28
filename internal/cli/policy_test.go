package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicyTestShellJSON(t *testing.T) {
	code, out, errOut := run("policy", "test", "--json", "--cwd", t.TempDir(), "ls; git push --force")
	if code != ExitOK {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	var v struct {
		Decision string `json:"decision"`
		RuleID   string `json:"rule_id"`
		Commands []any  `json:"commands"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("bad JSON %q: %v", out, err)
	}
	if v.Decision != "escalate" || v.RuleID != "git.force_push" || len(v.Commands) != 2 {
		t.Fatalf("got %+v", v)
	}
}

func TestPolicyTestRead(t *testing.T) {
	code, out, _ := run("policy", "test", "--cwd", t.TempDir(), "--read", ".env")
	if code != ExitOK || !strings.Contains(out, "decision: deny") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestPolicyExtraLayer(t *testing.T) {
	dir := t.TempDir()
	layer := filepath.Join(dir, "strict.yaml")
	src := "version: 1\nrules:\n  - {id: no-ls, tier: low, decision: deny, match: {command: {program: [ls]}}}\n"
	if err := os.WriteFile(layer, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run("policy", "test", "--cwd", dir, "--policy", layer, "ls")
	if code != ExitOK || !strings.Contains(out, "rule no-ls") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestPolicyCheckInvalid(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("version: 9\nrules: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run("policy", "check", bad); code != ExitError || !strings.Contains(errOut, "invalid") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestPolicyUsage(t *testing.T) {
	for _, args := range [][]string{{"policy"}, {"policy", "bogus"}, {"policy", "test"}} {
		if code, _, _ := run(args...); code != ExitUsage {
			t.Errorf("%v: code=%d", args, code)
		}
	}
}
