package event

import (
	"encoding/hex"
	"fmt"
	"testing"
	"time"
)

func TestNewIDFormatAndUniqueness(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	seen := map[string]bool{}
	for range 1000 {
		id := NewID(now)
		if len(id) != 28 {
			t.Fatalf("id %q has length %d, want 28", id, len(id))
		}
		if _, err := hex.DecodeString(id); err != nil {
			t.Fatalf("id %q is not hex", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestNewIDOrdersByTime(t *testing.T) {
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	prev := NewID(base)
	for i := 1; i < 50; i++ {
		next := NewID(base.Add(time.Duration(i) * time.Millisecond))
		if next <= prev {
			t.Fatalf("%q sorts before %q although it is later", next, prev)
		}
		prev = next
	}
	if id := NewID(base); id[:12] != fmt.Sprintf("%012x", base.UnixMilli()) {
		t.Fatalf("time prefix %q", id[:12])
	}
}

func TestValidRejectsNearMisses(t *testing.T) {
	for _, a := range []Agent{"", "Claude-Code", "claude_code", " claude-code"} {
		if a.Valid() {
			t.Errorf("Agent %q valid", a)
		}
	}
	for _, a := range []Agent{AgentClaudeCode, AgentCodex, AgentGeminiCLI, AgentCursor, AgentShim} {
		if !a.Valid() {
			t.Errorf("Agent %q invalid", a)
		}
	}
	for _, o := range []Outcome{"", "Allow", "escalate", "native"} {
		if o.Valid() {
			t.Errorf("Outcome %q valid", o)
		}
	}
	for _, p := range []Presence{"", "Present", "idle"} {
		if p.Valid() {
			t.Errorf("Presence %q valid", p)
		}
	}
	for _, k := range []Kind{"", "Shell", "file"} {
		if k.Valid() {
			t.Errorf("Kind %q valid", k)
		}
	}
	for _, tier := range []Tier{"", "Low", "critical "} {
		if tier.Valid() {
			t.Errorf("Tier %q valid", tier)
		}
	}
}

func TestMaxTierUnknownIsFailSafe(t *testing.T) {
	bogus := Tier("bogus")
	if got := MaxTier(TierLow, bogus); got != bogus {
		t.Errorf("MaxTier(low, bogus) = %q, an unknown tier must not be weakened to low", got)
	}
	if got := MaxTier(bogus, TierCritical); got != bogus {
		t.Errorf("MaxTier(bogus, critical) = %q, ties keep the first", got)
	}
	if got := MaxTier(TierLow, TierLow); got != TierLow {
		t.Errorf("MaxTier(low, low) = %q", got)
	}
	if Tier("").Rank() != TierCritical.Rank() {
		t.Error("empty tier must rank as critical")
	}
}

func TestShareableNilFields(t *testing.T) {
	var tc ToolCall
	s := tc.Shareable()
	if s.Repo != nil || s.Normalized.Paths != nil || s.Input != nil {
		t.Fatalf("got %+v", s)
	}
}
