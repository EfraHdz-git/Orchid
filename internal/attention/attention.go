// Package attention is Owlid's attention router: at the desk Owlid does not
// interrupt routine work, but it watches the stream of tool calls across
// sessions and raises the few signals worth a look.
//
// It works only from pre-action hooks, which every supported agent has:
//
//   - waiting: a parked request nobody has answered for WaitAfter;
//   - conflict: two sessions writing the same file within ConflictWindow;
//   - loop: a session retrying the same blocked action LoopAfter times
//     within LoopWindow (an agent stuck against a rule).
//
// Failure patterns (a test failing N times) need post-action hooks and come
// later; a native prompt left unanswered cannot be told apart from one the
// user declined, so it is not signaled.
package attention

import (
	"cmp"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
)

// Kind of signal.
type Kind string

// Signal kinds.
const (
	KindWaiting  Kind = "waiting"
	KindConflict Kind = "conflict"
	KindLoop     Kind = "loop"
)

// Signal is one thing worth the user's attention.
type Signal struct {
	ID      string    `json:"id"`
	Kind    Kind      `json:"kind"`
	Summary string    `json:"summary"`
	Since   time.Time `json:"since"`
	Updated time.Time `json:"updated"`
}

// Defaults; Router fields override them.
const (
	DefaultWaitAfter      = 5 * time.Minute
	DefaultConflictWindow = 30 * time.Minute
	DefaultLoopWindow     = 10 * time.Minute
	DefaultLoopAfter      = 3
	// Signals the stream stops renewing disappear after this long.
	signalTTL = 30 * time.Minute
)

type write struct {
	session string
	agent   event.Agent
	at      time.Time
}

type blocked struct {
	times []time.Time
}

// Router is safe for concurrent use.
type Router struct {
	WaitAfter      time.Duration
	ConflictWindow time.Duration
	LoopWindow     time.Duration
	LoopAfter      int
	Now            func() time.Time

	mu       sync.Mutex
	writes   map[string]write    // file -> last writer
	blocked  map[string]*blocked // session+action -> recent blocks
	signals  map[string]Signal
	observed int
}

// New returns a router with the default thresholds.
func New() *Router {
	return &Router{
		WaitAfter: DefaultWaitAfter, ConflictWindow: DefaultConflictWindow,
		LoopWindow: DefaultLoopWindow, LoopAfter: DefaultLoopAfter, Now: time.Now,
		writes: map[string]write{}, blocked: map[string]*blocked{}, signals: map[string]Signal{},
	}
}

// Observe records one decided tool call. It returns the signals this call
// raised for the first time, so the caller can log or forward them.
func (r *Router) Observe(tc *event.ToolCall, dec event.Decision) []Signal {
	now := r.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.observed++; r.observed%256 == 0 {
		r.purgeLocked(now)
	}
	var raised []Signal
	if tc.Kind == event.KindFileWrite && dec.Outcome == event.OutcomeAllow && tc.SessionID != "" {
		for _, p := range tc.Normalized.Paths {
			key := normPath(tc.Cwd, p)
			prev, ok := r.writes[key]
			r.writes[key] = write{session: tc.SessionID, agent: tc.Agent, at: now}
			if ok && prev.session != tc.SessionID && now.Sub(prev.at) <= r.ConflictWindow {
				sum := fmt.Sprintf("Two sessions are editing %s: %s (%s) and %s (%s), %s apart.",
					p, prev.agent, short(prev.session), tc.Agent, short(tc.SessionID), now.Sub(prev.at).Round(time.Second))
				raised = r.raiseLocked(raised, "conflict:"+key, KindConflict, sum, now)
			}
		}
	}
	if dec.Outcome == event.OutcomeDeny || dec.Outcome == event.OutcomePark {
		key := approval.GrantKey(tc)
		b := r.blocked[key]
		if b == nil {
			b = &blocked{}
			r.blocked[key] = b
		}
		b.times = append(slices.DeleteFunc(b.times, func(t time.Time) bool { return now.Sub(t) > r.LoopWindow }), now)
		if len(b.times) >= r.LoopAfter {
			sum := fmt.Sprintf("%s session %s has tried a blocked action %d times in %s: %s. It may be stuck; check on it.",
				tc.Agent, short(tc.SessionID), len(b.times), r.LoopWindow, target(tc))
			raised = r.raiseLocked(raised, "loop:"+key, KindLoop, sum, now)
		}
	}
	return raised
}

// raiseLocked adds or renews a signal and reports it if it is new.
func (r *Router) raiseLocked(raised []Signal, id string, k Kind, summary string, now time.Time) []Signal {
	s, ok := r.signals[id]
	if !ok {
		s = Signal{ID: id, Kind: k, Since: now}
	}
	s.Summary, s.Updated = summary, now
	r.signals[id] = s
	if !ok {
		raised = append(raised, s)
	}
	return raised
}

// Signals lists the current signals, oldest first. open is the approval
// manager's open requests, from which waiting signals are derived.
func (r *Router) Signals(open []approval.Request) []Signal {
	now := r.Now()
	r.mu.Lock()
	r.purgeLocked(now)
	out := make([]Signal, 0, len(r.signals))
	for _, s := range r.signals {
		out = append(out, s)
	}
	r.mu.Unlock()
	for _, req := range open {
		if !req.Parked || now.Sub(req.Created) < r.WaitAfter {
			continue
		}
		tc := req.ToolCall
		out = append(out, Signal{
			ID: "waiting:" + req.ID, Kind: KindWaiting, Since: req.Created, Updated: now,
			Summary: fmt.Sprintf("Request %s from %s has waited %s for approval: %s.",
				req.ID, tc.Agent, now.Sub(req.Created).Round(time.Minute), target(&tc)),
		})
	}
	slices.SortFunc(out, func(a, b Signal) int { return cmp.Or(a.Since.Compare(b.Since), strings.Compare(a.ID, b.ID)) })
	return out
}

// Dismiss hides a signal until the stream raises it again.
func (r *Router) Dismiss(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.signals[id]
	delete(r.signals, id)
	return ok
}

func (r *Router) purgeLocked(now time.Time) {
	for k, w := range r.writes {
		if now.Sub(w.at) > r.ConflictWindow {
			delete(r.writes, k)
		}
	}
	for k, b := range r.blocked {
		if len(b.times) == 0 || now.Sub(b.times[len(b.times)-1]) > r.LoopWindow {
			delete(r.blocked, k)
		}
	}
	for k, s := range r.signals {
		if now.Sub(s.Updated) > signalTTL {
			delete(r.signals, k)
		}
	}
}

func normPath(cwd, p string) string {
	rooted := filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`)
	if !rooted && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" { // case-insensitive file systems
		p = strings.ToLower(p)
	}
	return p
}

func short(session string) string {
	if session == "" {
		return "(no session)"
	}
	if len(session) > 14 {
		return session[:14]
	}
	return session
}

func target(tc *event.ToolCall) string {
	t := tc.Normalized.Command
	if t == "" && len(tc.Normalized.Paths) > 0 {
		t = strings.Join(tc.Normalized.Paths, " ")
	}
	if t == "" {
		t = tc.Tool
	}
	if len(t) > 80 {
		t = t[:77] + "..."
	}
	return t
}
