package daemon

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/policy"
	"github.com/EfraHdz-git/owlid/internal/presence"
)

// backCheckEvery is how often a remote wait checks whether the user returned.
var backCheckEvery = 2 * time.Second

// SetPresence enables presence detection for auto mode.
func (d *Daemon) SetPresence(p presence.Detector, awayAfter time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.presence = p
	if awayAfter > 0 {
		d.awayAfter = awayAfter
	}
}

type effectiveMode struct {
	mode     config.Mode // desk or away: what the pipeline acts on
	presence event.Presence
	idle     time.Duration
	known    bool // idle time could be read
}

// effective resolves auto mode from idle time. Manual desk/away overrides
// presence; unknown presence counts as desk (the agent's own prompt).
func (d *Daemon) effective() effectiveMode {
	d.mu.Lock()
	setting, det, awayAfter := d.mode, d.presence, d.awayAfter
	d.mu.Unlock()

	e := effectiveMode{mode: config.ModeDesk, presence: event.PresenceUnknown}
	if det != nil {
		if idle, err := det.Idle(); err == nil {
			e.idle, e.known = idle, true
			e.presence = event.PresencePresent
			if idle >= awayAfter {
				e.presence = event.PresenceAway
			}
		}
	}
	switch setting {
	case config.ModeAway:
		e.mode = config.ModeAway
	case config.ModeAuto:
		if e.presence == event.PresenceAway {
			e.mode = config.ModeAway
		}
	}
	return e
}

// escalateRemote sends the request to a remote human and waits. If the
// user comes back to the machine (auto mode) before anyone answers, the
// remote request is withdrawn and back is true: the decision moves to the
// desk instead of making the user answer on their phone while sitting here.
func (d *Daemon) escalateRemote(ctx context.Context, tc *event.ToolCall, h policy.Hit) (approval.Request, approval.Outcome, bool, error) {
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var back atomic.Bool
	if d.currentMode() == config.ModeAuto {
		go func() {
			ticker := time.NewTicker(backCheckEvery)
			defer ticker.Stop()
			for {
				select {
				case <-waitCtx.Done():
					return
				case <-ticker.C:
					if d.effective().mode == config.ModeDesk {
						back.Store(true)
						cancel()
						return
					}
				}
			}
		}()
	}
	req, out, err := d.approvals.Escalate(waitCtx, tc, h, d.hold)
	if err == nil && out.Parked && back.Load() && ctx.Err() == nil {
		d.approvals.Withdraw(req.ID)
		return req, out, true, nil
	}
	return req, out, false, err
}
