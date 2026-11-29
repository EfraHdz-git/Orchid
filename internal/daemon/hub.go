package daemon

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

// routeToHub sends an escalation that names approver groups to the hub and
// waits up to the hold time for one of them to decide with their passkey.
// The agent's native prompt is never used here: it would let the requester
// approve their own request.
func (d *Daemon) routeToHub(ctx context.Context, tc *event.ToolCall, h policy.Hit, dec event.Decision) event.Decision {
	dec.Surface = ""
	dec.Approvers = h.Approvers
	req, out, err := d.approvals.EscalateVia(ctx, tc, h, d.hold, d.hub)
	groups := strings.Join(h.Approvers, " or ")
	switch {
	case err != nil:
		d.log.Error("hub unreachable; routed request denied", "id", req.ID, "err", err)
		dec = needsApprover(dec, h)
		dec.Reason += " (The Owlid hub could not be reached.)"
	case out.Parked:
		dec.Outcome = event.OutcomePark
		dec.Reason = fmt.Sprintf("Owlid: %s This needs approval from %s, and it was sent to them on the Owlid hub as request %s (%s/r/%s). "+
			"Stop and tell the user; once it is approved, retry exactly the same action once.", message(h), groups, req.ID, d.hub.URL(), req.ID)
	case out.Approved:
		dec.Outcome = event.OutcomeAllow
		dec.DecidedBy = event.DecidedByHuman(out.By)
		dec.Surface = out.Surface
		dec.Reason = "Owlid: approved by " + out.By
	default:
		dec.Outcome = event.OutcomeDeny
		dec.DecidedBy = event.DecidedByHuman(out.By)
		dec.Surface = out.Surface
		dec.Reason = "Owlid: denied by " + out.By
	}
	return dec
}

// ResolveFromHub applies a verified hub decision. The hub enforces that a
// requester cannot approve their own routed request; the daemon checks it
// again, since it knows who enrolled this device.
func (d *Daemon) ResolveFromHub(dec hub.Decision) error {
	if dec.Approved && d.hub != nil && strings.EqualFold(dec.By, d.hub.User()) {
		i := slices.IndexFunc(d.approvals.Open(), func(r approval.Request) bool { return r.ID == dec.RequestID })
		if i >= 0 && len(d.approvals.Open()[i].Hit.Approvers) > 0 {
			return errors.New("the device owner cannot approve their own routed request")
		}
	}
	surface := event.SurfacePasskey
	if dec.Via == hub.ViaWhatsApp {
		surface = event.SurfaceWhatsApp
	}
	return d.Resolve(dec.RequestID, dec.Approved, "hub:"+dec.By, surface)
}
