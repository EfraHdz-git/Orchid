package posture

import (
	"fmt"
	"os"
	"path/filepath"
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
