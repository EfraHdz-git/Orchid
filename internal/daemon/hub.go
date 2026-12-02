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
		if p, ok := d.hub.(interface {
			Park(context.Context, string) error
		}); ok {
			go func() { _ = p.Park(context.WithoutCancel(ctx), req.ID) }() // the requester is told when it is decided
		}
		dec.Outcome = event.OutcomePark
		dec.Reason = fmt.Sprintf("Owlid: %s This needs approval from %s, and it was sent to them on the Owlid hub as request %s (%s/r/%s). "+
			"Stop and tell the user; once it is approved, retry exactly the same action once.", message(h), groups, req.ID, d.hub.URL(), req.ID)
	case out.Approved:
		dec = approved(dec, out.Resolution)
	default:
		dec.Outcome = event.OutcomeDeny
		dec.DecidedBy = decidedBy(out.By)
		dec.Surface = out.Surface
		dec.Reason = "Owlid: denied by " + out.By
	}
	return dec
}

// decidedBy records the hub's lead agent as itself, never as a person.
func decidedBy(by string) event.DecidedBy {
	if strings.TrimPrefix(by, "hub:") == hub.LeadAgentName {
		return event.DecidedByLeadAgent
	}
	return event.DecidedByHuman(by)
}

// ResolveFromHub applies a verified hub decision. The hub enforces that a
// requester cannot approve their own routed request; the daemon checks it
// again, since it knows who enrolled this device.
func (d *Daemon) ResolveFromHub(dec hub.Decision) error {
	open := d.approvals.Open()
	i := slices.IndexFunc(open, func(r approval.Request) bool { return r.ID == dec.RequestID })
	if dec.Approved && i >= 0 && d.hub != nil {
		req := open[i]
		if strings.EqualFold(dec.By, d.hub.User()) && len(req.Hit.Approvers) > 0 {
			return errors.New("the device owner cannot approve their own routed request")
		}
		// A question is approved only with answers among its own options
		// (checked here against what this device asked, not what the hub says).
		if qs := req.ToolCall.Normalized.Questions; len(qs) > 0 {
			if err := event.ValidAnswers(qs, dec.Answers); err != nil {
				d.log.Error("hub answer refused", "id", dec.RequestID, "err", err)
				return err
			}
		}
		// High and critical approvals must carry the approver's passkey
		// signature, verified here against the pinned roster: a hub
		// signature alone is not enough (the hub could be compromised).
		if req.Hit.Tier == event.TierHigh || req.Hit.Tier == event.TierCritical {
			if err := d.hub.VerifyPasskey(dec, req); err != nil {
				d.log.Error("hub approval refused: passkey not verified on this device", "id", dec.RequestID, "err", err)
				return err
			}
		}
	}
	surface := event.SurfacePasskey
	switch dec.Via {
	case hub.ViaWhatsApp:
		surface = event.SurfaceWhatsApp
	case hub.ViaMCP:
		surface = event.SurfaceMCPCode
	case hub.ViaMCPApp:
		surface = event.SurfaceMCPApp
	case hub.ViaWeb:
		surface = event.SurfaceHubPage
	case hub.ViaLead:
		surface = "" // automatic: decided by the lead agent, not a person
	}
	err := d.resolve(dec.RequestID, approval.Resolution{Approved: dec.Approved, By: "hub:" + dec.By, Surface: surface, Answers: dec.Answers})
	if err == nil && i >= 0 && open[i].Parked {
		d.toastParkedDecision(open[i], dec.Approved, dec.By)
	}
	return err
}
