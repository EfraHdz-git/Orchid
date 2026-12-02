package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLatestRequest(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.jsonl")
	lines := []string{
		`{"type":"user","message":{"content":"first ask"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}]}}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"deploy the api with token ghp_abcdefghijklmnopqrstuvwxyz1234"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"output"}]}}`,
		`{"type":"user","message":{"content":"<system-reminder>injected</system-reminder>"}}`,
		`not json`,
	}
	_ = os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	got := Latest(p)
	if !strings.HasPrefix(got, "deploy the api") || strings.Contains(got, "ghp_abc") {
		t.Fatalf("latest person's request, redacted: %q", got)
	}
	if Latest(filepath.Join(dir, "missing.jsonl")) != "" || Latest(filepath.Join(dir, "notes.txt")) != "" {
		t.Fatal("missing or non-transcript files give nothing")
	}
	long := Clean(strings.Repeat("word ", 200))
	if len(long) != MaxLen || !strings.HasSuffix(long, "...") {
		t.Fatalf("cut to %d: %d", MaxLen, len(long))
	}
}

// Only the tail of a large transcript is read; a request past it is found.
func TestLatestReadsTheTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.jsonl")
	f, _ := os.Create(p)
	pad := `{"type":"assistant","message":{"content":"` + strings.Repeat("x", 1000) + `"}}` + "\n"
	for range (tail / len(pad)) + 50 {
		_, _ = f.WriteString(pad)
	}
	_, _ = f.WriteString(`{"type":"user","message":{"content":"run the migration"}}` + "\n")
	_, _ = f.WriteString(pad)
	_ = f.Close()
	if got := Latest(p); got != "run the migration" {
		t.Fatalf("got %q", got)
	}
}

// Codex keeps sessions as rollouts: response_item lines holding messages;
// injected context (environment_context) is not the person's request.
func TestLatestCodexRollout(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout-x.jsonl")
	lines := []string{
		`{"type":"session_meta","payload":{"id":"x"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context><cwd>/r</cwd></environment_context>"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"fix the flaky login test"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"on it"}]}}`,
	}
	_ = os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	if got := Latest(p); got != "fix the flaky login test" {
		t.Fatalf("got %q", got)
	}
}
