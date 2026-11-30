package hub

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/EfraHdz-git/owlid/internal/notify"
)

// Shared delivery for messages to people (not approval requests): the
// requester alert, catalog news. They follow the company's channel choice.

// tellPerson sends text to one person on their assistants (owlid.notice), Claude routine and WhatsApp,
// as the company's notification settings allow. what names the message in logs.
func (s *Server) tellPerson(ctx context.Context, ns Notifications, u *User, title, text, what string) {
	if ns.Events {
		s.publishNotice(ctx, u, what, title, text)
	}
	if ns.Claude {
		switch err := s.fireRoutine(ctx, u, text); {
		case err == nil:
			s.log.Info("person told", "what", what, "user", u.Name, "via", "claude")
		case !errors.Is(err, errNoRoutine):
			s.log.Error("claude alert failed", "what", what, "user", u.Name, "err", err)
		}
	}
	if ns.WhatsApp && u.Phone != "" && s.cfg.WhatsApp != nil {
		cfg := *s.cfg.WhatsApp
		cfg.To = []string{u.Phone}
		if err := notify.NewWhatsApp(cfg, "Owlid").Message(ctx, title, text); err != nil {
			s.log.Error("whatsapp alert failed", "what", what, "user", u.Name, "err", err)
		} else {
			s.log.Info("person told", "what", what, "user", u.Name, "via", "whatsapp")
		}
	}
}

// companyEvent posts a typed event to the company webhook, if it is on.
func (s *Server) companyEvent(ctx context.Context, ns Notifications, typ, id string, at time.Time, data map[string]any) {
	wh := ns.Webhook
	if !wh.Enabled || wh.URL == "" || wh.Secret == "" {
		return
	}
	body, _ := json.Marshal(map[string]any{"type": typ, "timestamp": at.UTC().Format(time.RFC3339), "data": data})
	go s.deliver(ctx, &subscription{URL: wh.URL, Secret: wh.Secret}, body, id)
}
