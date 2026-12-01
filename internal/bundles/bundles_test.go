package bundles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApplyKeepsUserContentAndCleansUp(t *testing.T) {
	home := t.TempDir()
	for _, d := range []string{".claude", ".codex", ".gemini"} {
		_ = os.MkdirAll(filepath.Join(home, d), 0o700)
	}
	t.Setenv("CODEX_HOME", "")
	mine := "# My notes\n\nAlways use tabs.\n"
	_ = os.WriteFile(filepath.Join(home, ".claude", "CLAUDE.md"), []byte(mine), 0o600)
	// A skill folder the user made themselves, named like ours: never touched.
	_ = os.MkdirAll(filepath.Join(home, ".claude", "skills", "owlid-mine"), 0o700)

	targets := Targets(home)
	if len(targets) != 3 {
		t.Fatalf("targets: %+v", targets)
	}
	bs := []Bundle{
		{Name: "secrets", Title: "Secrets", Kind: "rules", Content: "Secrets come from Secrets Manager.", Classification: "internal"},
		{Name: "deploy", Title: "Deploy to EC2", Description: "deploying the API", Kind: "skill", Content: "1. Build\n2. Copy", Classification: "internal"},
		{Name: "payments", Title: "Payments", Kind: "rules", Content: "Card data never in logs.", Classification: "confidential", Agents: []string{"claude-code"}},
	}
	if err := Apply(targets, bs); err != nil {
		t.Fatal(err)
	}
	claude := read(t, filepath.Join(home, ".claude", "CLAUDE.md"))
	if !strings.HasPrefix(claude, mine) || !strings.Contains(claude, "Secrets come from Secrets Manager.") || !strings.Contains(claude, "Card data never in logs.") {
		t.Fatalf("CLAUDE.md:\n%s", claude)
	}
	if strings.Contains(claude, "1. Build") {
		t.Fatal("skills go to the skills folder for Claude Code, not the rules block")
	}
	skill := read(t, filepath.Join(home, ".claude", "skills", "owlid-deploy", "SKILL.md"))
	if !strings.HasPrefix(skill, "---\nname: owlid-deploy\ndescription: deploying the API\n---") {
		t.Fatalf("SKILL.md:\n%s", skill)
	}
	codex := read(t, filepath.Join(home, ".codex", "AGENTS.md"))
	if strings.Contains(codex, "Card data") || !strings.Contains(codex, "Secrets Manager") {
		t.Fatalf("an agent outside a bundle's list must not get it:\n%s", codex)
	}
	gemini := read(t, filepath.Join(home, ".gemini", "GEMINI.md"))
	if !strings.Contains(gemini, "Skill: Deploy to EC2") || !strings.Contains(gemini, "Use when: deploying the API") {
		t.Fatalf("agents without a skills folder get skills in the block:\n%s", gemini)
	}

	// Applying again changes nothing; then everything is withdrawn.
	if err := Apply(targets, bs); err != nil || read(t, filepath.Join(home, ".claude", "CLAUDE.md")) != claude {
		t.Fatalf("re-apply must be stable: %v", err)
	}
	if err := Apply(targets, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(home, ".claude", "CLAUDE.md")); got != mine {
		t.Fatalf("withdrawing must leave the user's file as it was:\n%q", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "owlid-deploy")); !os.IsNotExist(err) {
		t.Fatal("a withdrawn skill's folder must be removed")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "owlid-mine")); err != nil {
		t.Fatal("a folder Owlid did not create must never be removed")
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "AGENTS.md")); err == nil && strings.TrimSpace(read(t, filepath.Join(home, ".codex", "AGENTS.md"))) != "" {
		t.Fatal("a file Owlid created must end up empty when nothing is left")
	}
}

func TestOnlyInstalledAgents(t *testing.T) {
	home := t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	t.Setenv("CODEX_HOME", "")
	if ts := Targets(home); len(ts) != 1 || ts[0].Agent != "claude-code" {
		t.Fatalf("only agents whose folder exists: %+v", ts)
	}
}
