package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/notify"
)

type deviceKey struct{}

// deviceAuth authenticates a daemon by its bearer token.
func (s *Server) deviceAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			fail(w, http.StatusUnauthorized, "device token required")
			return
		}
		d, err := s.store.DeviceByToken(r.Context(), tok)
		if err != nil {
			fail(w, http.StatusUnauthorized, "this device is not enrolled (or was revoked): run `owlid login` again")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), deviceKey{}, d)))
	})
}

func deviceOf(r *http.Request) *Device { return r.Context().Value(deviceKey{}).(*Device) }

// deviceCode starts `owlid login`.
func (s *Server) deviceCode(w http.ResponseWriter, r *http.Request) {
	if !s.limit.allow("dc:"+clientIP(r), 10) {
		fail(w, http.StatusTooManyRequests, "too many attempts; wait a minute")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if decode(r, &body) != nil || strings.TrimSpace(body.Name) == "" || len(body.Name) > 100 {
		fail(w, http.StatusBadRequest, "name (the machine name) is required")
		return
	}
	code, user, err := s.store.NewDeviceCode(r.Context(), strings.TrimSpace(body.Name))
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{
		"device_code": code, "user_code": user, "interval": 3, "expires_in": int(DeviceCodeTTL.Seconds()),
		"verification_uri": s.cfg.URL + "/device", "verification_uri_complete": s.cfg.URL + "/device?code=" + user,
	})
}

// deviceToken is polled by `owlid login` until the person confirms.
func (s *Server) deviceToken(w http.ResponseWriter, r *http.Request) {
	if !s.limit.allow("dt:"+clientIP(r), 60) {
		fail(w, http.StatusTooManyRequests, "slow down")
		return
	}
	var body struct {
		DeviceCode string `json:"device_code"`
	}
	if decode(r, &body) != nil {
		fail(w, http.StatusBadRequest, "device_code is required")
		return
	}
	d, tok, err := s.store.ClaimDeviceCode(r.Context(), body.DeviceCode)
	switch {
	case errors.Is(err, ErrPending):
		fail(w, http.StatusPreconditionRequired, "authorization_pending")
		return
	case err != nil:
		fail(w, http.StatusBadRequest, "expired_or_denied")
		return
	}
	u, _ := s.store.User(r.Context(), d.UserID)
	s.log.Info("device enrolled", "device", d.ID, "name", d.Name, "user", u.Name)
	writeJSON(w, map[string]string{"device_id": d.ID, "token": tok, "user": u.Name, "hub_key": s.signer.Public()})
}

// deviceRequest receives an escalation (class B data, redacted by the daemon).
func (s *Server) deviceRequest(w http.ResponseWriter, r *http.Request) {
	d := deviceOf(r)
	if !s.limit.allow("req:"+d.ID, 120) {
		fail(w, http.StatusTooManyRequests, "too many requests from this device")
		return
	}
	var body approval.Request
	if decode(r, &body) != nil || body.ID == "" || len(body.ID) > 64 {
		fail(w, http.StatusBadRequest, "a request with an id is required")
		return
	}
	data, _ := json.Marshal(body)
	req := &Request{ID: body.ID, DeviceID: d.ID, OwnerID: d.UserID, Data: data, Approvers: body.Hit.Approvers, Tier: string(body.Hit.Tier)}
	if err := s.store.CreateRequest(r.Context(), req); err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	s.log.Info("request received", "id", req.ID, "device", d.Name, "tier", req.Tier, "approvers", strings.Join(req.Approvers, ","))
	go s.notify(context.WithoutCancel(r.Context()), req)
	writeJSON(w, map[string]string{"url": s.cfg.URL + "/r/" + req.ID})
}

// deviceClose withdraws a request answered on the device itself.
func (s *Server) deviceClose(w http.ResponseWriter, r *http.Request) {
	if err := s.store.CloseRequest(r.Context(), r.PathValue("id"), deviceOf(r).ID); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// deviceEvents long-polls for decisions on this device's requests.
func (s *Server) deviceEvents(w http.ResponseWriter, r *http.Request) {
	d := deviceOf(r)
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	wait = min(max(wait, 0), 50)
	deadline := time.After(time.Duration(wait) * time.Second)
	for {
		woke := s.waitFor(d.ID) // registered before reading, so no decision is missed
		pending, err := s.store.Undelivered(r.Context(), d.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		if len(pending) > 0 || wait == 0 {
			out := make([]Decision, 0, len(pending))
			for _, q := range pending {
				out = append(out, Decision{RequestID: q.ID, DeviceID: q.DeviceID, Approved: q.Status == StatusApproved,
					By: q.DecidedBy, At: q.DecidedAt.UTC(), Signature: q.Signature})
			}
			writeJSON(w, map[string]any{"decisions": out})
			return
		}
		select {
		case <-woke:
		case <-deadline:
			writeJSON(w, map[string]any{"decisions": []Decision{}})
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) deviceAck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if decode(r, &body) != nil || len(body.IDs) > 500 {
		fail(w, http.StatusBadRequest, "ids is required")
		return
	}
	if err := s.store.Ack(r.Context(), deviceOf(r).ID, body.IDs); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// notifyApprovers tells everyone who may decide the request, on WhatsApp,
// with a link to the passkey approval page. The message carries only the
// redacted one-line summary.
func (s *Server) notifyApprovers(ctx context.Context, req *Request) {
	if s.cfg.WhatsApp == nil {
		return
	}
	users, err := s.store.Users(ctx)
	if err != nil {
		return
	}
	var ar approval.Request
	_ = json.Unmarshal(req.Data, &ar)
	device := req.DeviceID
	if ds, err := s.store.Devices(ctx, req.OwnerID); err == nil {
		for _, d := range ds {
			if d.ID == req.DeviceID {
				device = d.Name
			}
		}
	}
	summary := notify.DescribeLine(ar, device) + ". Review and decide: " + s.cfg.URL + "/r/" + req.ID
	for _, u := range users {
		if u.Phone == "" || MayDecide(u, req) != nil {
			continue
		}
		cfg := *s.cfg.WhatsApp
		cfg.To = []string{u.Phone}
		if err := notify.NewWhatsApp(cfg, device).Message(ctx, "Owlid approval needed ("+req.Tier+")", summary); err != nil {
			s.log.Error("whatsapp notify failed", "user", u.Name, "err", err)
		}
	}
}
