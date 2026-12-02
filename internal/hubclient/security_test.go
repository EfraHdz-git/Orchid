package hubclient

import (
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// An agent going for secrets three times is a finding on the device, and
// it reaches the hub's security console.
func TestSecretsProbingReachesTheHub(t *testing.T) {
	r := newLeadRig(t)
	for _, cmd := range []string{"cat .env", "cat .env.local", "cat ~/.aws/credentials"} {
		if dec := r.call(cmd, ""); dec.Outcome != event.OutcomeDeny {
			t.Fatalf("%s: %+v", cmd, dec)
		}
	}
	var got string
	for range 100 {
		got = r.admin.Get("/api/console/findings", 200)
		if strings.Contains(got, "secrets_probing") {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("no secrets probing finding on the hub: %s", got)
}
