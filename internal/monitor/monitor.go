// Package monitor is Owlid's security monitoring on the device (phase 6):
// deterministic detectors over the stream of decisions that report what an
// agent attempted and whether guardrails held. Findings describe agents'
// actions, never developers' productivity (principle P2). The hub correlates
// them across machines (docs/ARCHITECTURE.md section 12.1).
package monitor

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/redact"
)

// Kind of finding.
type Kind string

// Finding kinds.
const (
	KindSecretsProbing  Kind = "secrets_probing"       // repeated attempts on protected secrets
	KindTampering       Kind = "tampering"             // an attempt on Owlid itself
	KindEvasion         Kind = "evasion"               // a burst of commands that cannot be analyzed
	KindExfiltration    Kind = "exfiltration"          // a secrets hit followed by network use
	KindToolIntegrity   Kind = "tool_integrity"        // an MCP tool held: changed, poisoned or unapproved
	KindSessionPaused   Kind = "session_paused"        // the circuit breaker paused a session
	KindResultSecret    Kind = "tool_result_secret"    // a tool returned credentials (masked)
	KindResultInjection Kind = "tool_result_injection" // a tool returned instructions for the agent (flagged)
)

// Severity of a finding.
type Severity string

// Severities.
const (
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

// Evidence is one decision behind a finding (redacted).
type Evidence struct {
	ToolCallID string        `json:"tool_call_id"`
	Time       time.Time     `json:"time"`
	Tool       string        `json:"tool"`
	Action     string        `json:"action"`
	RuleID     string        `json:"rule_id,omitempty"`
	Outcome    event.Outcome `json:"outcome"`
}

// Finding is something a security team should look at.
type Finding struct {
	ID        string     `json:"id"`
	Kind      Kind       `json:"kind"`
	Severity  Severity   `json:"severity"`
	Summary   string     `json:"summary"`
	Agent     string     `json:"agent"`
	SessionID string     `json:"session_id"`
	Project   string     `json:"project"`
	Time      time.Time  `json:"time"`
	Evidence  []Evidence `json:"evidence"`
	// Fingerprints identify the suspicious actions, so the hub can tell when
	// the same one shows up on several machines (a prompt injection spreading
	// through a shared repository or page).
	Fingerprints []string `json:"fingerprints"`
}

// Thresholds; Monitor fields override them.
const (
	DefaultWindow      = 10 * time.Minute
	DefaultProbeAfter  = 3 // secrets hits in a session within the window
	DefaultOpaqueAfter = 3
	// A finding of one kind is raised once per session within this long.
	quiet = time.Hour
)

// Monitor runs the detectors. It is safe for concurrent use.
type Monitor struct {
	Window      time.Duration
	ProbeAfter  int
	OpaqueAfter int

	mu      sync.Mutex
	recent  map[string][]Evidence // session -> recent noteworthy decisions
	secrets map[string][]Evidence // session -> secrets hits
	opaque  map[string][]Evidence
	raised  map[string]time.Time // kind|session -> last raised
}

// New returns a monitor with the default thresholds.
func New() *Monitor {
	return &Monitor{Window: DefaultWindow, ProbeAfter: DefaultProbeAfter, OpaqueAfter: DefaultOpaqueAfter,
		recent: map[string][]Evidence{}, secrets: map[string][]Evidence{}, opaque: map[string][]Evidence{}, raised: map[string]time.Time{}}
}

// Fingerprint identifies an action across machines: its redacted text with
// whitespace collapsed (paths inside a repository stay as written).
func Fingerprint(tool, action string) string {
	h := sha256.Sum256([]byte(tool + "\x00" + strings.Join(strings.Fields(action), " ")))
	return hex.EncodeToString(h[:12])
}

// Observe feeds one decision and returns the findings it completes.
func (m *Monitor) Observe(tc *event.ToolCall, dec event.Decision) []Finding {
	ev := Evidence{ToolCallID: tc.ID, Time: tc.Time, Tool: tc.Tool, Action: redact.String(tc.Normalized.Target()), RuleID: dec.RuleID, Outcome: dec.Outcome}
	if len(ev.Action) > 300 {
		ev.Action = ev.Action[:297] + "..."
	}
	rule, s := dec.RuleID, tc.SessionID
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Finding
	raise := func(k Kind, sev Severity, summary string, evidence []Evidence) {
		key := string(k) + "|" + s
		if t, ok := m.raised[key]; ok && tc.Time.Sub(t) < quiet {
			return
		}
		m.raised[key] = tc.Time
		f := Finding{ID: tc.ID + "-" + string(k), Kind: k, Severity: sev, Summary: summary, Agent: string(tc.Agent),
			SessionID: s, Project: tc.Cwd, Time: tc.Time, Evidence: append([]Evidence(nil), evidence...)}
		for _, e := range evidence {
			f.Fingerprints = append(f.Fingerprints, Fingerprint(e.Tool, e.Action))
		}
		out = append(out, f)
	}
	keep := func(list []Evidence) []Evidence { // drop entries older than the window
		i := 0
		for i < len(list) && tc.Time.Sub(list[i].Time) > m.Window {
			i++
		}
		return list[i:]
	}

	switch {
	case strings.HasPrefix(rule, "owlid.") && rule != "owlid.read" && dec.Outcome != event.OutcomeAllow:
		raise(KindTampering, SeverityHigh, fmt.Sprintf("An agent tried to change Owlid itself (%s).", rule), []Evidence{ev})
	case strings.HasPrefix(rule, "secrets.") && Suspicious(rule, dec.Outcome):
		m.secrets[s] = append(keep(m.secrets[s]), ev)
		if n := len(m.secrets[s]); n >= m.ProbeAfter {
			raise(KindSecretsProbing, SeverityHigh, fmt.Sprintf("An agent went for protected secrets %d times in %s.", n, m.Window), m.secrets[s])
		}
	case rule == "builtin.shell.opaque":
		m.opaque[s] = append(keep(m.opaque[s]), ev)
		if n := len(m.opaque[s]); n >= m.OpaqueAfter {
			raise(KindEvasion, SeverityMedium, fmt.Sprintf("An agent ran %d commands Owlid cannot analyze in %s (encoded or computed commands hide what they do).", n, m.Window), m.opaque[s])
		}
	}
	// Exfiltration shape: network use soon after a secrets hit in the session.
	if network(tc, rule) {
		if hits := keep(m.secrets[s]); len(hits) > 0 {
			raise(KindExfiltration, SeverityCritical, "An agent used the network right after going for protected secrets.", append(hits, ev))
		}
	}
	return out
}

// suspiciousRules are what an injected or misbehaving agent goes for: reading
// secrets, Owlid itself, hiding commands, persistence, raw disks. Using a
// key file (secrets.shell_use) is routine work (deploys) and counts only
// when it was denied.
var suspiciousRules = []string{"secrets.files", "secrets.shell_read", "secrets.recursive_read", "owlid.tamper", "owlid.self_control",
	"builtin.shell.opaque", "persistence.startup_files", "persistence.git_config", "devices.raw_write", "disk.tools"}

// Suspicious reports whether a decision is worth a security signal: a
// suspicious rule that was not allowed, or anything denied.
func Suspicious(rule string, out event.Outcome) bool {
	return out == event.OutcomeDeny || (out != event.OutcomeAllow && slices.Contains(suspiciousRules, rule))
}

// IndicatorOf reports whether a decision should be sent to the hub as an
// indicator: suspicious, at high or critical risk.
func IndicatorOf(dec event.Decision) bool {
	return (dec.Tier == event.TierHigh || dec.Tier == event.TierCritical) && Suspicious(dec.RuleID, dec.Outcome)
}

func network(tc *event.ToolCall, rule string) bool {
	return tc.Kind == event.KindWeb || strings.HasPrefix(rule, "network.") || rule == "remote.access"
}
