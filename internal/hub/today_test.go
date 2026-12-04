package hub

import (
	"testing"
	"time"
)

// "Decided today" follows the viewer's day, not UTC's.
func TestStartOfDay(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 30, 0, 0, time.UTC) // 7:30 PM on Dec 4 in Mexico City
	if got, want := startOfDay(now, "360"), time.Date(2026, 12, 4, 6, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("Mexico City: %v, want %v", got, want)
	}
	if got, want := startOfDay(now, ""), time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("no offset: %v, want %v", got, want)
	}
	if got, want := startOfDay(now, "-60"), time.Date(2026, 12, 4, 23, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("Madrid: %v, want %v", got, want)
	}
}
