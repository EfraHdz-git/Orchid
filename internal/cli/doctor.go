package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
	"github.com/EfraHdz-git/owlid/internal/posture"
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
	checks := doctorChecks(cwd, filepath.Join(home, ".claude", "settings.json"), installedAgentHooks(home))
	worst := levelOK
	for _, c := range checks {
		label := [...]string{"ok  ", "warn", "FAIL"}[c.level]
		fmt.Fprintf(stdout, "%s  %-14s %s\n", label, c.name, c.detail)
		worst = max(worst, c.level)
	}
	fmt.Fprintln(stdout, [...]string{"healthy", "degraded", "unhealthy"}[worst])
	return int(worst)
}

func doctorChecks(cwd, claudeSettings string, agentHooks map[string]string) []check {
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
	out = append(out, agentHookChecks(agentHooks, runtime.GOOS)...)
	if home, err := os.UserHomeDir(); err == nil {
		cwd, _ := os.Getwd()
		out = append(out, mcpChecks(home, cwd, dir)...)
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
	l, d := posture.ClaudeHook(settings)
	return checkLevel(l), "claude hook", d
}

// checkCodexHook verifies the Codex hook (see posture.CodexHook).
func checkCodexHook(hooksFile, goos string) (checkLevel, string, string) {
	l, d := posture.CodexHook(hooksFile, goos)
	return checkLevel(l), "codex hook", d
}
