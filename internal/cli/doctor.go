package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

type checkLevel int

const (
	levelOK checkLevel = iota
	levelWarn
	levelFail
)

type check struct {
	level  checkLevel
	name   string
	detail string
}

// runDoctor reports health. Exit codes: 0 healthy, 1 degraded, 2 unhealthy.
func runDoctor(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: owlid doctor")
		return ExitUsage
	}
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	codexHooks, _ := agentSettings(string(event.AgentCodex), home)
	if _, err := os.Stat(filepath.Dir(codexHooks)); err != nil {
		codexHooks = "" // Codex is not installed: nothing to check
	}
	checks := doctorChecks(cwd, filepath.Join(home, ".claude", "settings.json"), codexHooks)
	worst := levelOK
	for _, c := range checks {
		label := [...]string{"ok  ", "warn", "FAIL"}[c.level]
		fmt.Fprintf(stdout, "%s  %-14s %s\n", label, c.name, c.detail)
		worst = max(worst, c.level)
	}
	fmt.Fprintln(stdout, [...]string{"healthy", "degraded", "unhealthy"}[worst])
	return int(worst)
}

func doctorChecks(cwd, claudeSettings, codexHooks string) []check {
	dir, err := paths.Dir()
	if err != nil {
		return []check{{levelFail, "state dir", err.Error()}}
	}
	var out []check
	add := func(l checkLevel, name, format string, a ...any) {
		out = append(out, check{l, name, fmt.Sprintf(format, a...)})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	resp, err := ipc.Call(ctx, paths.Socket(dir), ipc.Request{Type: ipc.TypeStatus})
	cancel()
	if err != nil || resp.Status == nil {
		add(levelFail, "daemon", "not reachable: critical rules still apply in the hook, everything else falls back to the agent's prompt. Start it with `owlid daemon`")
	} else {
		add(levelOK, "daemon", "running (owlid %s, %s mode, %d open approvals)", resp.Status.Version, resp.Status.Mode, resp.Status.Open)
	}

	for _, p := range policy.LayerPaths(cwd) {
		switch f, err := policy.LoadFile(p); {
		case err != nil:
			add(levelWarn, "policy", "%v (the daemon keeps the last good policy)", err)
		case f == nil:
			add(levelOK, "policy", "%s: not present", p)
		default:
			add(levelOK, "policy", "%s: %d rules", p, len(f.Rules))
		}
	}
	if _, err := policy.Load(policy.LayerPaths(cwd)...); err != nil {
		add(levelWarn, "policy merge", "%v", err)
	}

	add(checkHook(claudeSettings))
	if codexHooks != "" {
		add(checkCodexHook(codexHooks, runtime.GOOS))
	}

	if cfg, err := config.Load(dir); err != nil {
		add(levelWarn, "config", "%v", err)
	} else if len(cfg.Notifiers()) == 0 {
		add(levelOK, "notifier", "none: escalations always use the agent's prompt (`owlid notify setup` enables away mode)")
	} else {
		add(levelOK, "notifier", "%s, hold %s", strings.Join(cfg.Notifiers(), " + "), cfg.Hold())
	}

	if _, err := os.Stat(paths.AuditDB(dir)); err != nil {
		add(levelOK, "audit", "no log yet")
	} else if store, err := audit.Open(paths.AuditDB(dir), nil); err != nil {
		add(levelFail, "audit", "%v", err)
	} else {
		n, err := store.Verify(context.Background())
		_ = store.Close()
		if err != nil {
			add(levelFail, "audit", "TAMPERED after %d valid entries: %v", n, err)
		} else {
			add(levelOK, "audit", "%d entries, chain and signatures valid", n)
		}
	}
	return out
}

func checkHook(settings string) (checkLevel, string, string) {
	data, err := os.ReadFile(settings)
	if err != nil {
		return levelFail, "claude hook", "cannot read " + settings + ": run `owlid init claude-code`"
	}
	var s struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return levelFail, "claude hook", fmt.Sprintf("%s is not valid JSON: %v", settings, err)
	}
	for _, g := range s.Hooks["PreToolUse"] {
		for _, h := range g.Hooks {
			if !strings.Contains(h.Command, "owlid") || !strings.Contains(h.Command, " hook claude-code") {
				continue
			}
			exe := strings.Trim(strings.SplitN(h.Command, `" `, 2)[0], `"`)
			if _, err := os.Stat(exe); err != nil {
				return levelFail, "claude hook", "installed, but " + exe + " does not exist: rerun `owlid init claude-code`"
			}
			if g.Matcher == "*" {
				return levelWarn, "claude hook", `matcher "*" is ignored by older Claude Code versions: rerun ` + "`owlid init claude-code`"
			}
			return levelOK, "claude hook", "installed (" + exe + ")"
		}
	}
	return levelFail, "claude hook", "not installed: run `owlid init claude-code`"
}

// checkCodexHook verifies the Codex hook. Codex fails open: a hook that is
// missing, untrusted or fails to start leaves Codex unsupervised, silently.
func checkCodexHook(hooksFile, goos string) (checkLevel, string, string) {
	const name = "codex hook"
	data, err := os.ReadFile(hooksFile)
	if err != nil {
		return levelFail, name, "Codex is installed but Owlid is not hooked in (Codex runs unsupervised): run `owlid init codex`"
	}
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return levelFail, name, fmt.Sprintf("%s is not valid JSON: %v", hooksFile, err)
	}
	for _, g := range s.Hooks["PreToolUse"] {
		for _, h := range g.Hooks {
			if !strings.Contains(h.Command, "owlid") || !strings.Contains(h.Command, " hook codex") {
				continue
			}
			if goos == "windows" && strings.HasPrefix(h.Command, `"`) {
				return levelFail, name, "the command starts with a quoted path, which PowerShell cannot run; Codex treats the hook as failed and runs every tool unsupervised: rerun `owlid init codex`"
			}
			exe := codexHookExe(h.Command)
			if _, err := os.Stat(exe); err != nil {
				return levelFail, name, "installed, but " + exe + " does not exist (Codex runs unsupervised): rerun `owlid init codex`"
			}
			return levelOK, name, "installed (" + exe + "); make sure it is trusted in Codex with /hooks"
		}
	}
	return levelFail, name, "Codex is installed but Owlid is not hooked in (Codex runs unsupervised): run `owlid init codex`"
}

// codexHookExe extracts the executable from a hook command in any of the
// forms hookCommand writes.
func codexHookExe(cmd string) string {
	cmd = strings.TrimPrefix(cmd, "& ")
	for _, q := range []string{`"`, "'"} {
		if strings.HasPrefix(cmd, q) {
			rest := cmd[1:]
			if i := strings.Index(rest, q+" "); i >= 0 {
				return strings.ReplaceAll(rest[:i], "''", "'")
			}
		}
	}
	exe, _, _ := strings.Cut(cmd, " ")
	return exe
}
