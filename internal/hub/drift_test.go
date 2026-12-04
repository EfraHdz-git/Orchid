package hub

import (
	"strings"
	"testing"
)

func TestLeadDrift(t *testing.T) {
	before := LeadStats{Triaged: 100, Allowed: 30, Denied: 5, Deferred: 63, Errors: 2, Decided: 50, Overruled: 5, Models: []string{"sonnet"}, Prompts: []string{"lead/aaaa"}}
	same := LeadStats{Triaged: 40, Allowed: 13, Denied: 2, Deferred: 24, Errors: 1, Decided: 20, Overruled: 2, Models: []string{"sonnet"}, Prompts: []string{"lead/aaaa"}}
	if why := leadDrift(same, before); why != "" {
		t.Fatalf("steady behavior: %s", why)
	}
	loose := LeadStats{Triaged: 40, Allowed: 30, Deferred: 10, Decided: 10, Overruled: 5, Models: []string{"haiku"}, Prompts: []string{"lead/bbbb"}}
	why := leadDrift(loose, before)
	for _, want := range []string{"it allows 75%", "overruled 50%", "instructions changed (lead/bbbb)", "model changed (haiku)"} {
		if !strings.Contains(why, want) {
			t.Errorf("missing %q in %q", want, why)
		}
	}
	if leadDrift(LeadStats{Triaged: 5, Allowed: 5}, before) != "" {
		t.Fatal("too little to compare")
	}
}
