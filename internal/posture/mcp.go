package posture

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/redact"
)

// MCPServer is an MCP server configured for an agent on this machine. Only
// the name and what it runs (a program and its package, or a URL's host)
// are reported: never environment variables, headers, paths or queries,
// which can hold credentials.
type MCPServer struct {
	Agent  string `json:"agent"`
	Name   string `json:"name"`
	Target string `json:"target"`
}

// maxProjects bounds how many project folders are read for project-scoped
// servers.
const maxProjects = 50

// MCPServers lists the MCP servers configured for Claude Code (user,
// local and project scopes), Cursor and Codex under home. Owlid's own
// gateway is left out.
func MCPServers(home string) []MCPServer {
	out := []MCPServer{} // never nil: an empty list is a report
	add := func(agent string, servers map[string]mcpDef) {
		for name, d := range servers {
			if name == "owlid" {
				continue
			}
			out = append(out, MCPServer{Agent: agent, Name: name, Target: d.target()})
		}
	}
	var cc struct {
		MCPServers map[string]mcpDef `json:"mcpServers"`
		Projects   map[string]struct {
			MCPServers map[string]mcpDef `json:"mcpServers"`
		} `json:"projects"`
	}
	if data, err := os.ReadFile(filepath.Join(home, ".claude.json")); err == nil && json.Unmarshal(data, &cc) == nil {
		add("claude-code", cc.MCPServers)
		n := 0
		for dir, p := range cc.Projects {
			add("claude-code", p.MCPServers)
			if n++; n <= maxProjects {
				var pj struct {
					MCPServers map[string]mcpDef `json:"mcpServers"`
				}
				if data, err := os.ReadFile(filepath.Join(dir, ".mcp.json")); err == nil && json.Unmarshal(data, &pj) == nil {
					add("claude-code", pj.MCPServers)
				}
			}
		}
	}
	var cur struct {
		MCPServers map[string]mcpDef `json:"mcpServers"`
	}
	if data, err := os.ReadFile(filepath.Join(home, ".cursor", "mcp.json")); err == nil && json.Unmarshal(data, &cur) == nil {
		add("cursor", cur.MCPServers)
	}
	if data, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); err == nil {
		add("codex", codexServers(string(data)))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Agent != out[j].Agent {
			return out[i].Agent < out[j].Agent
		}
		return out[i].Name < out[j].Name
	})
	// One entry per agent, name and target (the same server in several scopes).
	uniq := out[:0]
	for i, s := range out {
		if i == 0 || s != out[i-1] {
			uniq = append(uniq, s)
		}
	}
	return uniq
}

type mcpDef struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
}

// target is what a server runs: "npx @scope/pkg" or "https://host".
func (d mcpDef) target() string {
	if d.URL != "" {
		if u, err := url.Parse(d.URL); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
		return "url"
	}
	t := strings.TrimSuffix(filepath.Base(strings.ReplaceAll(d.Command, `\`, "/")), ".exe")
	for _, a := range d.Args {
		if a == "" || strings.HasPrefix(a, "-") || strings.ContainsAny(a, `/\`) && !strings.HasPrefix(a, "@") || strings.Contains(a, "=") {
			continue // flags, paths and assignments can be personal or secret
		}
		t += " " + a
		break
	}
	return redact.String(t)
}

var (
	codexSection = regexp.MustCompile(`(?m)^\[mcp_servers\.("?)([A-Za-z0-9_\-]+)("?)\]\s*$`)
	codexField   = regexp.MustCompile(`(?m)^(command|url)\s*=\s*"([^"]*)"`)
	codexArgs    = regexp.MustCompile(`(?m)^args\s*=\s*\[([^\]]*)\]`)
	quoted       = regexp.MustCompile(`"([^"]*)"`)
)

// codexServers reads [mcp_servers.<name>] sections from Codex's config.
func codexServers(toml string) map[string]mcpDef {
	out := map[string]mcpDef{}
	idx := codexSection.FindAllStringSubmatchIndex(toml, -1)
	for i, m := range idx {
		end := len(toml)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		body := toml[m[1]:end]
		if j := strings.Index(body, "\n["); j >= 0 {
			body = body[:j]
		}
		var d mcpDef
		for _, f := range codexField.FindAllStringSubmatch(body, -1) {
			if f[1] == "command" {
				d.Command = f[2]
			} else {
				d.URL = f[2]
			}
		}
		if a := codexArgs.FindStringSubmatch(body); a != nil {
			for _, q := range quoted.FindAllStringSubmatch(a[1], -1) {
				d.Args = append(d.Args, q[1])
			}
		}
		out[toml[m[4]:m[5]]] = d
	}
	return out
}
