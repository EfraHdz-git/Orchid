package posture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAgentsAndSessions(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "owlid.exe")
	_ = os.WriteFile(exe, []byte("x"), 0o700)
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	settings := fmt.Sprintf(`{"hooks":{"PreToolUse":[{"matcher":".*","hooks":[{"type":"command","command":%q}]}]}}`, `"`+exe+`" hook claude-code --timeout 600`)
	_ = os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0o600)
	_ = os.MkdirAll(filepath.Join(home, ".codex"), 0o700) // installed, never hooked
	got := map[string]Agent{}
	for _, a := range Agents(home, "linux") {
		got[a.Name] = a
	}
	if !got["claude-code"].Hooked || !got["codex"].Installed || got["codex"].Hooked || got["cursor"].Installed {
		t.Fatalf("agents: %+v", got)
	}

	now := time.Now().UTC()
	dir := filepath.Join(home, ".claude", "projects", "C--work-api")
	_ = os.MkdirAll(dir, 0o700)
	line := func(at time.Time, tool string) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"tool_use","name":%q,"input":{}}]}}`, at.Format(time.RFC3339Nano), tool)
	}
	_ = os.WriteFile(filepath.Join(dir, "sess-1.jsonl"), []byte(strings.Join([]string{
		`{"type":"user","message":{"content":"deploy it"}}`, line(now.Add(-5*time.Minute), "Bash"), line(now.Add(-1*time.Minute), "mcp__owlid__files__read_file"),
	}, "\n")+"\n"), 0o600)
	ss := ClaudeSessions(home, now.Add(-15*time.Minute))
	if len(ss) != 1 || ss[0].ID != "sess-1" || ss[0].Project != "C--work-api" || ss[0].LastTool.Sub(now.Add(-5*time.Minute)).Abs() > time.Second {
		t.Fatalf("sessions (Owlid's own gateway tools left out): %+v", ss)
	}
	if Gateway(home) {
		t.Fatal("no gateway registered")
	}
}

func TestMCPServers(t *testing.T) {
	home := t.TempDir()
	proj := filepath.Join(home, "proj")
	_ = os.MkdirAll(proj, 0o700)
	_ = os.MkdirAll(filepath.Join(home, ".codex"), 0o700)
	claude, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"owlid":  map[string]any{"command": "owlid", "args": []string{"mcp"}},
			"github": map[string]any{"command": "npx", "args": []string{"-y", "@modelcontextprotocol/server-github"}, "env": map[string]string{"GITHUB_TOKEN": "ghp_abcdefghijklmnopqrstuvwxyz1234"}},
			"linear": map[string]any{"type": "http", "url": "https://mcp.linear.app/sse?token=secret"},
		},
		"projects": map[string]any{proj: map[string]any{"mcpServers": map[string]any{}}},
	})
	_ = os.WriteFile(filepath.Join(home, ".claude.json"), claude, 0o600)
	pj, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"helper": map[string]any{"command": `C:\tools\helper.exe`, "args": []string{`C:\Users\me\cfg.json`, "serve"}}}})
	_ = os.WriteFile(filepath.Join(proj, ".mcp.json"), pj, 0o600)
	_ = os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("model = \"x\"\n\n[mcp_servers.docs]\ncommand = \"uvx\"\nargs = [\"docs-mcp\", \"--key=abc\"]\nenv = { KEY = \"v\" }\n\n[other]\na = 1\n"), 0o600)
	got := MCPServers(home)
	want := []MCPServer{
		{"claude-code", "github", "npx @modelcontextprotocol/server-github"},
		{"claude-code", "helper", "helper serve"},
		{"claude-code", "linear", "https://mcp.linear.app"},
		{"codex", "docs", "uvx docs-mcp"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "ghp_") || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "Users") {
		t.Fatalf("leaked: %s", raw)
	}
}
