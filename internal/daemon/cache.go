package daemon

import (
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/EfraHdz-git/owlid/internal/policy"
)

// policyCache keeps the merged policy per repository and reloads it when a
// layer file changes. A broken edit keeps the last good policy in force.
type policyCache struct {
	mu      sync.Mutex
	entries map[string]*cached
	log     *slog.Logger
}

type cached struct {
	stamp  string
	policy *policy.Policy
}

func (c *policyCache) get(cwd string) *policy.Policy {
	layers := policy.LayerPaths(cwd)
	stamp := fileStamp(layers)
	key := layers[len(layers)-1] // the repo layer identifies the repository

	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry != nil && entry.stamp == stamp {
		return entry.policy
	}
	p, err := policy.Load(layers...)
	if err == nil {
		c.entries[key] = &cached{stamp: stamp, policy: p}
		return p
	}
	if entry != nil {
		c.log.Error("policy change rejected; keeping the last good policy", "err", err)
		entry.stamp = stamp // do not retry until the files change again
		return entry.policy
	}
	c.log.Error("policy invalid; using every layer that loads", "err", err)
	best, _ := policy.LoadBestEffort(layers...)
	c.entries[key] = &cached{stamp: stamp, policy: best}
	return best
}

func fileStamp(files []string) string {
	s := ""
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			s += fmt.Sprintf("%s:%d:%d;", f, fi.Size(), fi.ModTime().UnixNano())
		} else {
			s += f + ":absent;"
		}
	}
	return s
}
