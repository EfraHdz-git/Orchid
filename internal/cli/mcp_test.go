package cli

import (
	"strings"
	"testing"
)

// Calls to tools behind Owlid's MCP gateway are left to the gateway (it
// decides and audits them); other MCP servers' tools are still decided by
// the hook.
func TestHookLeavesGatewayToolsToTheGateway(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	cwd := t.TempDir()
	dec, reason := runHookWith(t, hookPayload("mcp__owlid__files__write_file", `{"path":".env"}`, cwd))
	if dec != "allow" || !strings.Contains(reason, "gateway") {
		t.Fatalf("gateway tool: %s %q", dec, reason)
	}
	if dec, _ := runHookWith(t, hookPayload("mcp__other__write_file", `{"path":"x"}`, cwd)); dec == "allow" {
		t.Fatal("another server's tool must still be decided by policy (default escalate)")
	}
}

func TestMCPInstallDryRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	code, out, errOut := run("mcp", "install", "claude-code", "--dry-run", "--exe", "/usr/local/bin/owlid")
	if code != ExitOK || !strings.Contains(out, "claude mcp add --scope user owlid -- /usr/local/bin/owlid mcp --agent claude-code") {
		t.Fatalf("claude-code: %d %q %q", code, out, errOut)
	}
	code, out, _ = run("mcp", "install", "cursor", "--dry-run", "--exe", "/usr/local/bin/owlid")
	if code != ExitOK || !strings.Contains(out, `"owlid"`) || !strings.Contains(out, `"--agent"`) {
		t.Fatalf("cursor: %d %q", code, out)
	}
}
