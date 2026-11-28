package event

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func sampleCall() ToolCall {
	return ToolCall{
		ID:        "01JDEMO",
		Time:      time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC),
		Agent:     AgentClaudeCode,
		SessionID: "s1",
		MachineID: "m1",
		User:      "dev",
		Cwd:       "/repo",
		Repo:      &Repo{Root: "/repo", Branch: "main"},
		Tool:      "Bash",
		Kind:      KindShell,
		Normalized: Normalized{
			Command: "git push --force",
			Paths:   []string{"/repo"},
		},
		Presence: PresenceAway,
		Input:    json.RawMessage(`{"command":"git push --force"}`),
	}
}

func TestTierRankAndMax(t *testing.T) {
	ordered := []Tier{TierLow, TierMedium, TierHigh, TierCritical}
	for i := 1; i < len(ordered); i++ {
		if ordered[i-1].Rank() >= ordered[i].Rank() {
			t.Fatalf("%s should rank below %s", ordered[i-1], ordered[i])
		}
	}
	if Tier("bogus").Rank() != TierCritical.Rank() {
		t.Error("unknown tier must rank as critical (fail safe)")
	}
	if got := MaxTier(TierHigh, TierLow); got != TierHigh {
		t.Errorf("MaxTier = %s", got)
	}
	if got := MaxTier(TierMedium, TierCritical); got != TierCritical {
		t.Errorf("MaxTier = %s", got)
	}
}

func TestValid(t *testing.T) {
	if !AgentCodex.Valid() || Agent("x").Valid() {
		t.Error("Agent.Valid")
	}
	if !KindMCP.Valid() || Kind("x").Valid() {
		t.Error("Kind.Valid")
	}
	if !OutcomePark.Valid() || Outcome("x").Valid() {
		t.Error("Outcome.Valid")
	}
	if !PresenceAway.Valid() || Presence("x").Valid() {
		t.Error("Presence.Valid")
	}
	if !TierHigh.Valid() || Tier("x").Valid() {
		t.Error("Tier.Valid")
	}
}

func TestToolCallJSONRoundTrip(t *testing.T) {
	in := sampleCall()
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out ToolCall
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip mismatch:\n in=%+v\nout=%+v", in, out)
	}
}

func TestShareableStripsClassAWithoutMutating(t *testing.T) {
	in := sampleCall()
	s := in.Shareable()
	if s.Input != nil {
		t.Error("Shareable kept Input")
	}
	if in.Input == nil {
		t.Error("Shareable mutated the original Input")
	}
	s.Repo.Branch = "changed"
	s.Normalized.Paths[0] = "changed"
	if in.Repo.Branch != "main" || in.Normalized.Paths[0] != "/repo" {
		t.Error("Shareable shares memory with the original")
	}
}

func TestDecidedByHuman(t *testing.T) {
	if got := DecidedByHuman("alice"); got != "human:alice" {
		t.Errorf("got %q", got)
	}
}
