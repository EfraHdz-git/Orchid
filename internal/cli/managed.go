package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/EfraHdz-git/owlid/internal/gateway"
)

// managedPaths are Claude Code's system-wide managed files per OS (from
// Claude Code's managed-settings and managed-mcp documentation).
var managedPaths = map[string][2]string{
	"darwin":  {"/Library/Application Support/ClaudeCode/managed-settings.json", "/Library/Application Support/ClaudeCode/managed-mcp.json"},
	"linux":   {"/etc/claude-code/managed-settings.json", "/etc/claude-code/managed-mcp.json"},
	"windows": {`C:\Program Files\ClaudeCode\managed-settings.json`, `C:\Program Files\ClaudeCode\managed-mcp.json`},
}

// printManaged writes the managed settings that lock Owlid into Claude Code
// on this machine: Owlid's hook as the only hook, bypass mode disabled, and
// Owlid's gateway as the only MCP server. It writes nothing: system files
// need administrator rights and belong to device management (MDM).
func printManaged(o *installOpts, goos string, stdout io.Writer) {
	settings := map[string]any{
		"allowManagedHooksOnly": true,
		"permissions": map[string]any{
			"disableBypassPermissionsMode": "disable",
			"deny":                         []string{"Edit(**/.claude/settings*.json)"},
		},
		"hooks": map[string]any{"PreToolUse": []any{map[string]any{
			"matcher": ".*",
			"hooks":   []map[string]any{{"type": "command", "command": hookCommand(o.agent, o.exe, o.timeout, goos), "timeout": o.timeout}},
		}}},
	}
	mcp := map[string]any{"mcpServers": map[string]any{gateway.ServerName: map[string]any{"command": o.exe, "args": []string{"mcp", "--agent", o.agent}}}}
	paths := managedPaths[goos]
	s, _ := json.MarshalIndent(settings, "", "  ")
	m, _ := json.MarshalIndent(mcp, "", "  ")
	fmt.Fprintf(stdout, "# %s (Owlid's hook only, no bypass mode; users cannot override managed keys)\n%s\n\n", paths[0], s)
	fmt.Fprintf(stdout, "# %s (exclusive: agents reach MCP tools only through Owlid's gateway, which serves the company catalog and personal servers from ~/.owlid/mcp.yaml)\n%s\n\n", paths[1], m)
	fmt.Fprintln(stdout, "# Deploy both with your device management (or as an administrator). See docs/deploy/enforce.md.")
}
