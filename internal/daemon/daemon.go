// Package daemon is Owlid's per-user decision service.
//
// Phase 1 pipeline: rules, then the agent's native prompt for escalations.
// Remote humans, parking and one-time grants plug in after the rules step.
package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"sync"
	"time"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/policy"
	"github.com/EfraHdz-git/owlid/internal/version"
)

// Daemon decides tool calls and records every decision.
type Daemon struct {
	audit    *audit.Store
	policies *policyCache
	log      *slog.Logger
	now      func() time.Time
	machine  string
	user     string
}

// New returns a daemon that records to store.
func New(store *audit.Store, log *slog.Logger) *Daemon {
	host, _ := os.Hostname()
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return &Daemon{
		audit:    store,
		policies: &policyCache{entries: map[string]*cached{}, log: log},
		log:      log,
		now:      time.Now,
		machine:  host,
		user:     name,
	}
}

// Handle answers one IPC request.
func (d *Daemon) Handle(ctx context.Context, req ipc.Request) ipc.Response {
	switch req.Type {
	case ipc.TypePing:
		return ipc.Response{Version: version.Get().Version}
	case ipc.TypeDecide:
		if req.ToolCall == nil {
			return ipc.Response{Error: "decide needs a tool_call"}
		}
		dec := d.Decide(ctx, req.ToolCall)
		return ipc.Response{Decision: &dec}
	default:
		return ipc.Response{Error: fmt.Sprintf("unknown request type %q", req.Type)}
	}
}

// Decide runs the decision pipeline for one tool call.
func (d *Daemon) Decide(ctx context.Context, tc *event.ToolCall) event.Decision {
	start := d.now()
	if tc.MachineID == "" {
		tc.MachineID = d.machine
	}
	if tc.User == "" {
		tc.User = d.user
	}
	p := d.policies.get(tc.Cwd)
	v := policy.NewEvaluator(p).Evaluate(tc)
	dec := toDecision(tc.ID, v)
	dec.LatencyMS = d.now().Sub(start).Milliseconds()

	if _, err := d.audit.Append(ctx, audit.Entry{Time: start, ToolCall: *tc, Decision: dec}); err != nil {
		// Never block the agent on bookkeeping, but make the gap visible.
		d.log.Error("audit append failed", "err", err, "tool_call", tc.ID)
	}
	return dec
}

// toDecision maps a policy verdict to what the agent is told. In phase 1 an
// escalation goes to the agent's native prompt; phase 1's remote approval
// step will route it to a human elsewhere when the developer is away.
func toDecision(id string, v policy.Verdict) event.Decision {
	dec := event.Decision{ToolCallID: id, RuleID: v.RuleID, Tier: v.Tier, DecidedBy: event.DecidedByRules}
	switch v.Decision {
	case policy.Allow:
		dec.Outcome = event.OutcomeAllow
		dec.Reason = "Owlid: allowed by " + ruleName(v.Hit)
	case policy.Escalate:
		dec.Outcome = event.OutcomeAsk
		dec.Surface = event.SurfaceNative
		dec.Reason = fmt.Sprintf("Owlid: %s (%s, tier %s)", message(v.Hit), ruleName(v.Hit), v.Tier)
	default:
		dec.Outcome = event.OutcomeDeny
		dec.Reason = fmt.Sprintf("Owlid blocked this: %s (%s)", message(v.Hit), ruleName(v.Hit))
	}
	return dec
}

func ruleName(h policy.Hit) string {
	if h.RuleID == "" {
		return "policy default"
	}
	return "rule " + h.RuleID
}

func message(h policy.Hit) string {
	if h.Message == "" {
		return "needs a human decision"
	}
	return h.Message
}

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
