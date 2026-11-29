package qrcode

import (
	"strings"
	"testing"
)

func TestRows(t *testing.T) {
	rows, err := Rows("https://owlid.codetrend.com/r/01a2289075005f0c3a1fc4b510a3")
	if err != nil {
		t.Fatal(err)
	}
	n := len(rows)
	for _, r := range rows {
		if len(r) != n {
			t.Fatal("the code must be square")
		}
	}
	// Quiet zone, then the top-left finder pattern's dark border.
	if strings.Contains(rows[0], "1") || rows[quiet][quiet:quiet+7] != "1111111" {
		t.Fatalf("unexpected layout:\n%s", strings.Join(rows[:quiet+2], "\n"))
	}
	term, err := Terminal("x")
	if err != nil || strings.Count(term, "\n") != (len(mustRows(t, "x"))+1)/2 {
		t.Fatalf("terminal rendering: %v", err)
	}
}

func mustRows(t *testing.T, s string) []string {
	r, err := Rows(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
