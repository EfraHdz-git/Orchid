//go:build windows

package presence

import (
	"testing"
	"time"
)

// GetLastInputInfo must answer in any interactive or CI session; the value
// itself depends on the machine, so only plausibility is checked.
func TestWindowsIdle(t *testing.T) {
	d, err := System().Idle()
	if err != nil {
		t.Skipf("no input session available: %v", err)
	}
	if d < 0 || d > 50*24*time.Hour {
		t.Fatalf("implausible idle time %v", d)
	}
}
