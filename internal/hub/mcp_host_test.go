package hub

import (
	"io"
	"log/slog"
	"testing"
)

// Regression (first live connection): behind nginx the hub listens on
// loopback but receives Host: <public host>; that must be accepted, and a
// foreign host (DNS rebinding) refused.
func TestAllowedHost(t *testing.T) {
	s := &Server{cfg: &Config{URL: "https://owlid.codetrend.com"}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for host, want := range map[string]bool{
		"owlid.codetrend.com": true, "OWLID.codetrend.com:443": true, "127.0.0.1:5095": true, "localhost": true, "[::1]:5095": true,
		"evil.example": false, "owlid.codetrend.com.evil.example": false, "": false,
	} {
		if got := s.allowedHost(host); got != want {
			t.Errorf("allowedHost(%q) = %v, want %v", host, got, want)
		}
	}
}
