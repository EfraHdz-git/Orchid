package tray

import (
	"errors"
	"time"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

// Daemon is what the tray needs from the local daemon.
type Daemon interface {
	Status() (*ipc.Status, error)
	SetMode(config.Mode) error
	Resume() error
	UIURL() (string, error)
}

// Options are the tray's hooks into the system.
type Options struct {
	Open  func(url string) error // opens a page in the browser
	Start func() error           // starts the daemon (detached)
	Every time.Duration          // how often the status is refreshed (default 3s)
	Home  string                 // the Owlid home this tray watches: one tray per home
}

// ErrRunning means another tray is already showing for this user.
var ErrRunning = errors.New("the Owlid tray is already running")
