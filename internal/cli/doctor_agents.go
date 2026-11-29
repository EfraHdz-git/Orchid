package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/EfraHdz-git/owlid/internal/event"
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

// checkJSONHook verifies Cursor's and Antigravity's hooks by finding Owlid's
// command anywhere in the file. Their failure modes differ: Cursor's hook is
// failClosed (a broken hook blocks every gated action); Antigravity's failure
// behavior is undocumented, so a broken hook may leave it unsupervised.
func checkJSONHook(agent, file string) (checkLevel, string, string) {
	name := agent + " hook"
	missing := "installed, but Owlid is not hooked in: run `owlid init " + agent + "`"
	data, err := os.ReadFile(file)
	if err != nil {
		return levelFail, name, missing
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return levelFail, name, file + " is not valid JSON: " + err.Error()
	}
	for _, cmd := range hookCommands(root) {
		if !isOwlidHook(cmd, agent) {
			continue
		}
		exe := codexHookExe(cmd)
		if _, err := os.Stat(exe); err != nil {
			return levelFail, name, "installed, but " + exe + " does not exist: rerun `owlid init " + agent + "`"
		}
		detail := "installed (" + exe + "); contract-tested, not yet live-validated"
		if agent == string(event.AgentAntigravity) {
			detail += "; check it is enabled with /hooks"
		}
		return levelOK, name, detail
	}
	return levelFail, name, missing
}

// hookCommands collects every "command" string in a decoded JSON tree.
func hookCommands(v any) []string {
	var out []string
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && k == "command" {
				out = append(out, s)
			} else {
				out = append(out, hookCommands(x)...)
			}
		}
	case []any:
		for _, x := range t {
			out = append(out, hookCommands(x)...)
		}
	}
	return out
}
