package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

// eventNotice is the MCP event for news meant for one person (ChatGPT and
// other assistants that subscribe), next to approval.requested.
const eventNotice = "owlid.notice"

// publishNotice delivers a notice to every owlid.notice subscription of u.
func (s *Server) publishNotice(ctx context.Context, u *User, kind, title, text string) {
	subs, err := s.store.subscriptionsFor(ctx, u.ID)
	if err != nil {
		return
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for _, sub := range subs {
		if sub.Name != eventNotice {
			continue
		}
		eventID := "evt_notice_" + hex.EncodeToString(b) + "_" + sub.ID[4:12]
		body, _ := json.Marshal(map[string]any{"eventId": eventID, "name": eventNotice,
			"timestamp": time.Now().UTC().Format(time.RFC3339), "cursor": nil,
			"data": map[string]any{"kind": kind, "title": title, "text": truncate(text, 2000), "link": s.cfg.URL + "/console/"}})
		go s.deliver(context.WithoutCancel(ctx), sub, body, eventID)
	}
}
