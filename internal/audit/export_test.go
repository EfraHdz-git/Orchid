package audit

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestExportVerifiesOffline(t *testing.T) {
	s, _ := newStore(t)
	appendN(t, s, 5)
	var buf bytes.Buffer
	if n, err := s.Export(context.Background(), &buf, time.Time{}); err != nil || n != 5 {
		t.Fatalf("export: %d %v", n, err)
	}
	sum, err := VerifyExport(bytes.NewReader(buf.Bytes()), "")
	if err != nil || sum.Entries != 5 || !sum.Complete || sum.LastSeq != 5 {
		t.Fatalf("verify: %+v %v", sum, err)
	}
	if _, err := VerifyExport(bytes.NewReader(buf.Bytes()), strings.Repeat("ab", 32)); err == nil {
		t.Fatal("another device's key was accepted")
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	edited := strings.Join(append(append([]string{}, lines[:3]...), append([]string{strings.Replace(lines[3], "allow", "deny", 1)}, lines[4:]...)...), "\n")
	if _, err := VerifyExport(strings.NewReader(edited), ""); err == nil || !strings.Contains(err.Error(), "edited") {
		t.Fatalf("an edited entry: %v", err)
	}
	removed := strings.Join(append(append([]string{}, lines[:2]...), lines[3:]...), "\n")
	if _, err := VerifyExport(strings.NewReader(removed), ""); err == nil || !strings.Contains(err.Error(), "chain broken") {
		t.Fatalf("a removed entry: %v", err)
	}
	// A partial export verifies on its own, marked incomplete.
	partial := strings.Join(append([]string{lines[0]}, lines[3:]...), "\n")
	if sum, err := VerifyExport(strings.NewReader(partial), ""); err != nil || sum.Complete || sum.Entries != 3 {
		t.Fatalf("partial: %+v %v", sum, err)
	}
}
