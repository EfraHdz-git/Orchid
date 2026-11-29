//go:build !windows

package presence

import (
	"errors"
	"testing"
	"time"
)

func TestParseIoreg(t *testing.T) {
	out := `  | |   "HIDIdleTime" = 123000000000
  | |   "HIDMouseKeysOn" = No`
	if d, err := parseIoreg(out); err != nil || d != 123*time.Second {
		t.Fatalf("d=%v err=%v", d, err)
	}
	if _, err := parseIoreg("nothing here"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
}

func TestParseMillis(t *testing.T) {
	if d, err := parseMillis("4500\n"); err != nil || d != 4500*time.Millisecond {
		t.Fatalf("d=%v err=%v", d, err)
	}
	if _, err := parseMillis("x"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
}
