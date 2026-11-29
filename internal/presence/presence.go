// Package presence estimates whether the developer is at the machine, from
// the time since the last keyboard or mouse input. The daemon runs in the
// user's session, which is what makes this readable on Windows.
package presence

import (
	"errors"
	"time"
)

// ErrUnavailable means this platform or session cannot report idle time.
var ErrUnavailable = errors.New("idle time is not available on this system")

// Detector reports how long the user has been idle.
type Detector interface {
	Idle() (time.Duration, error)
}

// System returns the detector for the current platform.
func System() Detector { return systemDetector{} }

// Func adapts a function to a Detector (used in tests).
type Func func() (time.Duration, error)

// Idle implements Detector.
func (f Func) Idle() (time.Duration, error) { return f() }
