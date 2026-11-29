package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
)

func writeSettings(t *testing.T, matcher, exe string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	body := map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": matcher,
		"hooks":   []any{map[string]any{"type": "command", "command": `"` + filepath.ToSlash(exe) + `" hook claude-code --timeout 600`}},
	}}}}
	data, _ := json.Marshal(body)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeExe creates an existing file named like the real binary.
func fakeExe(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "owlid.exe")
	if err := os.WriteFile(exe, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	return exe
}

func levelOf(checks []check, name string) (checkLevel, string) {
	for _, c := range checks {
		if c.name == name {
			return c.level, c.detail
		}
	}
	return -1, "missing"
}

func TestDoctorHealthyAndUnhealthy(t *testing.T) {
	dir := shortHome(t)
	exe := fakeExe(t)
	settings := writeSettings(t, ".*", exe)

	checks := doctorChecks(t.TempDir(), settings, nil)
	if l, d := levelOf(checks, "daemon"); l != levelFail {
		t.Fatalf("daemon down should fail: %v %s", l, d)
	}
	startDaemon(t, dir)
	checks = doctorChecks(t.TempDir(), settings, nil)
	for _, c := range checks {
		if c.level != levelOK {
			t.Errorf("expected healthy, got %+v", c)
		}
	}
}

func TestDoctorHookProblems(t *testing.T) {
	shortHome(t)
	exe := fakeExe(t)
	cases := map[string]struct {
		settings string
		level    checkLevel
		has      string
	}{
		"old matcher":  {writeSettings(t, "*", exe), levelWarn, "older Claude Code"},
		"missing exe":  {writeSettings(t, ".*", filepath.Join(t.TempDir(), "owlid-gone.exe")), levelFail, "does not exist"},
		"no hook":      {writeSettings(t, ".*", "/bin/other-tool"), levelFail, "not installed"},
		"missing file": {filepath.Join(t.TempDir(), "nope.json"), levelFail, "cannot read"},
	}
	for name, c := range cases {
		l, _, detail := checkHook(c.settings)
		if l != c.level || !strings.Contains(detail, c.has) {
			t.Errorf("%s: level=%v detail=%q", name, l, detail)
		}
	}
}

func TestDoctorReportsEveryNotifier(t *testing.T) {
	dir := shortHome(t)
	cfg := &config.Config{WhatsApp: &config.WhatsApp{PhoneNumberID: "1", Token: "t", To: []string{"5215500000000"}, Template: "x"}}
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if l, d := levelOf(doctorChecks(t.TempDir(), "", nil), "notifier"); l != levelOK || !strings.Contains(d, "whatsapp") {
		t.Fatalf("level=%v detail=%q", l, d)
	}
}

func TestDoctorFlagsBrokenPolicy(t *testing.T) {
	dir := shortHome(t)
	if err := os.WriteFile(filepath.Join(dir, "policy.yaml"), []byte("version: 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, d := levelOf(doctorChecks(t.TempDir(), "", nil), "policy"); l != levelWarn {
		t.Fatalf("level=%v detail=%s", l, d)
	}
}

func TestReplayFindsPolicyChanges(t *testing.T) {
	dir := shortHome(t)
	cwd := t.TempDir()
	key, _ := audit.LoadOrCreateKey(filepath.Join(dir, "device.key"))
	store, err := audit.Open(filepath.Join(dir, "audit.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	record := func(cmd string, outcome event.Outcome) {
		tc := event.ToolCall{Tool: "Bash", Kind: event.KindShell, Cwd: cwd, Normalized: event.Normalized{Command: cmd}}
		_, _ = store.Append(t.Context(), audit.Entry{ToolCall: tc, Decision: event.Decision{Outcome: outcome, DecidedBy: event.DecidedByRules}})
	}
	record("ls", event.OutcomeAllow)               // unchanged
	record("git push --force", event.OutcomeAllow) // was allowed, now escalates
	record("cat .env", event.OutcomeAsk)           // was asked, now denied
	_ = store.Close()

	code, out, errOut := run("replay")
	if code != ExitOK || !strings.Contains(out, "3 calls replayed, 2 would be decided differently") ||
		strings.Contains(out, "\nallow   allow") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}

	file := filepath.Join(t.TempDir(), "calls.jsonl")
	line, _ := json.Marshal(event.ToolCall{Tool: "Read", Kind: event.KindFileRead, Cwd: cwd, Normalized: event.Normalized{Paths: []string{".env"}}})
	_ = os.WriteFile(file, append(line, '\n'), 0o600)
	if code, out, _ := run("replay", "--all", file); code != ExitOK || !strings.Contains(out, "secrets.files") {
		t.Fatalf("replay file: %q", out)
	}
}

func TestDoctorCodexHook(t *testing.T) {
	exe := fakeExe(t)
	write := func(cmd string) string {
		p := filepath.Join(t.TempDir(), "hooks.json")
		body, _ := json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{
			"matcher": ".*", "hooks": []any{map[string]any{"type": "command", "command": cmd}}}}}})
		_ = os.WriteFile(p, body, 0o600)
		return p
	}
	slash := filepath.ToSlash(exe)
	cases := []struct {
		file  string
		goos  string
		level checkLevel
		has   string
	}{
		{write(slash + " hook codex --timeout 600"), "windows", levelOK, "trusted"},
		{write("& '" + slash + "' hook codex --timeout 600"), "windows", levelOK, "trusted"},
		{write(`"` + slash + `" hook codex --timeout 600`), "windows", levelFail, "PowerShell"},
		{write(`"` + slash + `" hook codex --timeout 600`), "linux", levelOK, "trusted"},
		{write("C:/gone/owlid.exe hook codex"), "windows", levelFail, "does not exist"},
		{write("other-tool check"), "windows", levelFail, "not hooked in"},
		{filepath.Join(t.TempDir(), "missing.json"), "windows", levelFail, "not hooked in"},
	}
	for i, c := range cases {
		l, _, detail := checkCodexHook(c.file, c.goos)
		if l != c.level || !strings.Contains(detail, c.has) {
			t.Errorf("case %d: level=%v detail=%q", i, l, detail)
		}
	}
}
