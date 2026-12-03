package cli

import (
	"os"
	"path/filepath"
	"sort"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/posture"
)

// installedAgentHooks maps each supported agent whose config directory
// exists to its hook file. Claude Code is always checked separately.
func installedAgentHooks(home string) map[string]string {
	out := map[string]string{}
	for _, a := range []event.Agent{event.AgentCodex, event.AgentCursor, event.AgentAntigravity} {
		f, ok := agentSettings(string(a), home)
		if !ok {
			continue
		}
		if _, err := os.Stat(filepath.Dir(f)); err == nil {
			out[string(a)] = f
		}
	}
	return out
}

func agentHookChecks(hooks map[string]string, goos string) []check {
	agents := make([]string, 0, len(hooks))
	for a := range hooks {
		agents = append(agents, a)
	}
	sort.Strings(agents)
	var out []check
	for _, a := range agents {
		var c check
		if a == string(event.AgentCodex) {
			c.level, c.name, c.detail = checkCodexHook(hooks[a], goos)
		} else {
			c.level, c.name, c.detail = checkJSONHook(a, hooks[a])
		}
		out = append(out, c)
	}
	return out
}

// checkJSONHook verifies Cursor's and Antigravity's hooks (see posture.JSONHook).
func checkJSONHook(agent, file string) (checkLevel, string, string) {
	l, d := posture.JSONHook(agent, file)
	return checkLevel(l), agent + " hook", d
}
