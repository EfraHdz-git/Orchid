package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/notify"
)

// Closing the loop for the requester. An approval within the daemon's hold
// time reaches the waiting agent directly. After the hold the agent was told
// to stop ("parked") and has moved on, so when the request is decided later
// the developer who asked is told on their own channels: approved means
// "tell your agent to continue" (a one-time grant waits on their machine).

const eventRequestDecided = "request.decided"

var requesterMigrations = []string{`ALTER TABLE requests ADD COLUMN parked INTEGER NOT NULL DEFAULT 0`}

// ParkRequest records that the device stopped waiting for an open request.
func (s *Store) ParkRequest(ctx context.Context, id, deviceID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE requests SET parked=1 WHERE id=? AND device_id=? AND status='open'`, id, deviceID)
	return err
}

// Parked reports whether the device stopped waiting for a request.
func (s *Store) Parked(ctx context.Context, id string) bool {
	var p int
	_ = s.db.QueryRowContext(ctx, `SELECT parked FROM requests WHERE id=?`, id).Scan(&p)
	return p == 1
}

func (s *Server) devicePark(w http.ResponseWriter, r *http.Request) {
	if err := s.store.ParkRequest(r.Context(), r.PathValue("id"), deviceOf(r).ID); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// decided runs after every decision: wake the device, and tell the
// requester when their agent had already stopped waiting.
func (s *Server) decided(ctx context.Context, req *Request) {
	s.wake(req.DeviceID)
	if s.store.Parked(ctx, req.ID) {
		go s.tellRequester(context.WithoutCancel(ctx), req.ID)
	}
}

func (s *Server) tellRequester(ctx context.Context, id string) {
	req, err := s.store.Request(ctx, id)
	if err != nil || (req.Status != StatusApproved && req.Status != StatusDenied) {
		return
	}
	owner, err := s.store.User(ctx, req.OwnerID)
	if err != nil {
		return
	}
	var ar approval.Request
	_ = json.Unmarshal(req.Data, &ar)
	device := s.deviceName(ctx, req)
	action := truncate(rawAction(ar), 200)
	text := fmt.Sprintf("Owlid: %s approved your agent's request on %s: %s. Tell your agent to continue: it may retry exactly that action once, within 24 hours.",
		req.DecidedBy, device, action)
	if req.Status == StatusDenied {
		text = fmt.Sprintf("Owlid: %s denied your agent's request on %s: %s. Do not retry it; ask them if you need another way.", req.DecidedBy, device, action)
	}
	ns := s.store.Notifications(ctx)
	if wh := ns.Webhook; wh.Enabled && wh.URL != "" && wh.Secret != "" {
		body, _ := json.Marshal(map[string]any{"type": eventRequestDecided, "timestamp": req.DecidedAt.UTC().Format(time.RFC3339),
			"data": map[string]any{"request_id": req.ID, "requester": owner.Name, "device": device, "action": action,
				"approved": req.Status == StatusApproved, "decided_by": req.DecidedBy, "via": req.Via}})
		go s.deliver(ctx, &subscription{URL: wh.URL, Secret: wh.Secret}, body, "evt_"+req.ID+"_decided")
	}
	if ns.Claude {
		switch err := s.fireRoutine(ctx, owner, text); {
		case err == nil:
			s.log.Info("requester told", "id", req.ID, "user", owner.Name, "via", "claude")
		case !errors.Is(err, errNoRoutine):
			s.log.Error("requester claude alert failed", "user", owner.Name, "err", err)
		}
	}
	if ns.WhatsApp && owner.Phone != "" && s.cfg.WhatsApp != nil {
		cfg := *s.cfg.WhatsApp
		cfg.To = []string{owner.Phone}
		title := "Owlid: request " + map[bool]string{true: "approved", false: "denied"}[req.Status == StatusApproved]
		if err := notify.NewWhatsApp(cfg, device).Message(ctx, title, text); err != nil {
			s.log.Error("requester whatsapp alert failed", "user", owner.Name, "err", err)
		} else {
			s.log.Info("requester told", "id", req.ID, "user", owner.Name, "via", "whatsapp")
		}
	}
}
