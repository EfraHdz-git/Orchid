//go:build !windows

package presence

import (
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type systemDetector struct{}

// Idle reads HIDIdleTime from ioreg on macOS and xprintidle on Linux/X11.
// Other systems (and Wayland without xprintidle) report ErrUnavailable.
func (systemDetector) Idle() (time.Duration, error) {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("ioreg", "-c", "IOHIDSystem").Output()
		if err != nil {
			return 0, ErrUnavailable
		}
		return parseIoreg(string(out))
	default:
		out, err := exec.Command("xprintidle").Output()
		if err != nil {
			return 0, ErrUnavailable
		}
		return parseMillis(string(out))
	}
}

var hidIdle = regexp.MustCompile(`"HIDIdleTime"\s*=\s*(\d+)`)

// parseIoreg extracts HIDIdleTime (nanoseconds) from ioreg output.
func parseIoreg(out string) (time.Duration, error) {
	m := hidIdle.FindStringSubmatch(out)
	if m == nil {
		return 0, ErrUnavailable
	}
	ns, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, ErrUnavailable
	}
	return time.Duration(ns), nil
}

// parseMillis parses xprintidle's output (milliseconds).
func parseMillis(out string) (time.Duration, error) {
	ms, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return 0, ErrUnavailable
	}
	return time.Duration(ms) * time.Millisecond, nil
}
