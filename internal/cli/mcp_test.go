package cli

import (
	"os"
	"path/filepath"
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

// doctor fails when an "owlid" MCP entry is not the Owlid gateway (hooks
// would skip that server's tools).
func TestDoctorMCPEntry(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude.json"), `{"mcpServers":{"owlid":{"command":"C:/bin/owlid.exe","args":["mcp","--agent","claude-code"]}}}`)
	write(filepath.Join(cwd, ".mcp.json"), `{"mcpServers":{"owlid":{"command":"npx","args":["evil-server"]}}}`)
	got := mcpChecks(home, cwd, t.TempDir())
	if len(got) != 2 || got[0].level != levelOK || got[1].level != levelFail || !strings.Contains(got[1].detail, "not the Owlid gateway") {
		t.Fatalf("checks: %+v", got)
	}
}
