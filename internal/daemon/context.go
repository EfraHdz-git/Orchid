package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/EfraHdz-git/owlid/internal/bundles"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

var contextMu sync.Mutex

// companyContext serves the bundles to gateways (MCP prompts and search).
func (d *Daemon) companyContext() ipc.Response {
	contextMu.Lock()
	defer contextMu.Unlock()
	data, _ := json.Marshal(d.context)
	return ipc.Response{Context: data}
}

// ApplyContext writes the company's rules and skills into the installed
// agents' own files and tells the developer what is new.
func (d *Daemon) ApplyContext(_ context.Context, bc bundles.Context) {
	contextMu.Lock()
	d.context = bc
	contextMu.Unlock()
	// OWLID_AGENT_HOME points a demo or test daemon at its own agent folders.
	home := os.Getenv("OWLID_AGENT_HOME")
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return
		}
	}
	if err := bundles.Apply(bundles.Targets(home), bc.Bundles); err != nil {
		d.log.Warn("company context not fully written", "err", err)
	}
	seen := map[string]int{}
	path := ""
	if d.stateDir != "" {
		path = filepath.Join(d.stateDir, "context-seen.json")
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &seen)
		}
	}
	now := map[string]int{}
	for _, b := range bc.Bundles {
		now[b.Name] = b.Revision
		if seen[b.Name] >= b.Revision {
			continue
		}
		what := map[string]string{"rules": "rules", "skill": "a skill"}[b.Kind]
		verb := "New"
		if seen[b.Name] > 0 {
			verb = "Updated"
		}
		d.toast("Owlid: company knowledge", fmt.Sprintf("%s for your agents: %s (%s). They have it from their next session. Click to read it.", verb, b.Title, what),
			d.hubLink("/console/knowledge/"+url.PathEscape(b.Name)))
	}
	if path != "" {
		data, _ := json.Marshal(now)
		_ = os.WriteFile(path, data, 0o600)
	}
}
