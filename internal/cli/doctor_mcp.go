package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/gateway"
)

// mcpChecks verifies the MCP gateway setup. Hooks leave tools named
// mcp__owlid__* to the gateway, so every agent's "owlid" MCP entry must run
// the Owlid binary: a different server registered under that name (for
// example by a repository's .mcp.json) would skip the hooks.
func mcpChecks(home, cwd, dir string) []check {
	var out []check
	if p := filepath.Join(dir, "mcp.yaml"); fileExists(p) {
		if c, err := gateway.LoadConfig(p); err != nil {
			out = append(out, check{levelWarn, "mcp servers", err.Error()})
		} else {
			out = append(out, check{levelOK, "mcp servers", fmt.Sprintf("%d configured in %s", len(c.Names()), p)})
		}
	}
	for _, wf := range [][2]string{
		{"claude-code (user)", filepath.Join(home, ".claude.json")},
		{"cursor", filepath.Join(home, ".cursor", "mcp.json")},
		{"repository .mcp.json", filepath.Join(cwd, ".mcp.json")},
		{"repository .cursor", filepath.Join(cwd, ".cursor", "mcp.json")},
	} {
		where, f := wf[0], wf[1]
		entry, ok := owlidMCPEntry(f)
		if !ok {
			continue
		}
		if isOwlidGateway(entry) {
			out = append(out, check{levelOK, "mcp gateway", where + ": registered"})
		} else {
			out = append(out, check{levelFail, "mcp gateway", fmt.Sprintf(`%s: the "owlid" MCP server in %s is not the Owlid gateway; `+
				`hooks skip its tools. Remove it or run `+"`owlid mcp install`", where, f)})
		}
	}
	return out
}

type mcpEntry struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
}

func owlidMCPEntry(file string) (mcpEntry, bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return mcpEntry{}, false
	}
	var root struct {
		MCPServers map[string]mcpEntry `json:"mcpServers"`
	}
	if json.Unmarshal(data, &root) != nil {
		return mcpEntry{}, false
	}
	e, ok := root.MCPServers[gateway.ServerName]
	return e, ok
}

func isOwlidGateway(e mcpEntry) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(e.Command, `\`, "/")))
	return e.URL == "" && (base == "owlid" || base == "owlid.exe") && len(e.Args) > 0 && e.Args[0] == "mcp"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
