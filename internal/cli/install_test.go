package cli

import (
	"strings"
	"testing"
)

// --managed prints the managed settings that lock Owlid into Claude Code,
// and writes nothing.
func TestInitManagedPrintsLockedSettings(t *testing.T) {
	shortHome(t)
	code, out, _ := run("init", "claude-code", "--managed", "--exe", "/opt/owlid/owlid")
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, out)
	}
	for _, want := range []string{`"allowManagedHooksOnly": true`, `"disableBypassPermissionsMode": "disable"`,
		`hook claude-code --timeout`, `managed-mcp.json`, `"owlid"`, `"--agent"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in:\n%s", want, out)
		}
	}
	if code, _, _ := run("init", "codex", "--managed"); code != ExitUsage {
		t.Fatal("--managed is for claude-code")
	}
}
