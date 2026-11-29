package daemon

import (
	"errors"
	"sync"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

// Exported views for in-process surfaces (the local web UI). They mirror
// what the IPC protocol offers to the CLI.

// Status reports mode, presence, notifier and open approvals.
func (d *Daemon) Status() *ipc.Status { return d.status() }

// OpenApprovals lists waiting and parked requests, oldest first.
func (d *Daemon) OpenApprovals() []approval.Request { return d.approvals.Open() }

// SetMode switches between auto, desk and away.
func (d *Daemon) SetMode(m config.Mode) error {
	if r := d.setMode(m); r.Error != "" {
		return errors.New(r.Error)
	}
	return nil
}

// DismissSignal hides an attention signal until it is raised again.
func (d *Daemon) DismissSignal(id string) bool { return d.attention.Dismiss(id) }

// User is the OS user the daemon runs as.
func (d *Daemon) User() string { return d.user }

var uiMu sync.Mutex

// SetUIURL records the local UI address (including its session token) so
// `owlid ui` can open it. The token lives only in this process's memory.
func (d *Daemon) SetUIURL(url string) {
	uiMu.Lock()
	defer uiMu.Unlock()
	d.uiURL = url
}

func (d *Daemon) uiAddress() string {
	uiMu.Lock()
	defer uiMu.Unlock()
	return d.uiURL
}
