package hub

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/notify"
)

// Company notification settings: which channels tell approvers that a
// request is waiting. Admins pick any combination in the console. Deciding
// is unaffected: passkeys, WhatsApp buttons and the MCP tools keep working
// whichever channels announce the request.

const settingsSchema = `CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);`

// Notifications is the company choice of channels.
type Notifications struct {
	WhatsApp  bool      `json:"whatsapp"`
	Claude    bool      `json:"claude"` // each person's Claude routine (push to their phone)
	Events    bool      `json:"events"` // MCP Events: ChatGPT and other assistants that subscribe
	Webhook   Webhook   `json:"webhook"`
	Reminders Reminders `json:"reminders"`
	Fallback  Fallback  `json:"fallback"`
}

// Webhook is one company endpoint that receives every request, signed with
// Standard Webhooks (webhook-id, webhook-timestamp, webhook-signature).
type Webhook struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	MinRisk string `json:"min_risk"`
	Secret  string `json:"secret,omitempty"` // whsec_...; shown to the admin once
}

func defaultNotifications() Notifications {
	return Notifications{WhatsApp: true, Claude: true, Events: true, Webhook: Webhook{MinRisk: "low"},
		Reminders: Reminders{Enabled: true, EveryMinutes: 60, Max: 3}, Fallback: Fallback{Enabled: true, AfterMinutes: 15}}
}

// Notifications returns the company settings (defaults until an admin saves).
func (s *Store) Notifications(ctx context.Context) Notifications {
	n := defaultNotifications()
	var v string
	if s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='notifications'`).Scan(&v) == nil {
		_ = json.Unmarshal([]byte(v), &n)
	}
	return n
}

// SetNotifications stores the company settings.
func (s *Store) SetNotifications(ctx context.Context, n Notifications) error {
	v, _ := json.Marshal(n)
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key,value) VALUES ('notifications',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(v))
	return err
}

func newWebhookSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "whsec_" + base64.StdEncoding.EncodeToString(b)
}

// rawAction is the redacted command (or the paths) a request is about.
func rawAction(ar approval.Request) string {
	if qs := ar.ToolCall.Normalized.Questions; len(qs) > 0 {
		return notify.Redact(event.QuestionText(qs))
	}
	if a := notify.Redact(ar.ToolCall.Normalized.Command); a != "" {
		return a
	}
	return strings.Join(ar.ToolCall.Normalized.Paths, " ")
}

// sendWebhook delivers one request to the company webhook (once per
// request, not per approver).
func (s *Server) sendWebhook(ctx context.Context, wh Webhook, req *Request, owner, device string) {
	if !wh.Enabled || wh.URL == "" || wh.Secret == "" || tierRank[req.Tier] < tierRank[wh.MinRisk] {
		return
	}
	var ar approval.Request
	_ = json.Unmarshal(req.Data, &ar)
	eventID := "evt_" + req.ID + eventSuffix(req)
	body, _ := json.Marshal(map[string]any{"type": eventApprovalRequested, "timestamp": req.Created.UTC().Format(time.RFC3339),
		"data": map[string]any{"request_id": req.ID, "requester": owner, "device": device, "action": truncate(rawAction(ar), 2000),
			"risk": req.Tier, "rule": ar.Hit.RuleID, "approvers": req.Approvers, "reminder": req.Reminders, "decision_link": s.cfg.URL + "/r/" + req.ID}})
	go s.deliver(context.WithoutCancel(ctx), &subscription{URL: wh.URL, Secret: wh.Secret}, body, eventID)
}

// --- console API ---

type notificationsView struct {
	Notifications
	HasSecret bool              `json:"has_secret"`
	Available map[string]bool   `json:"available"` // what the hub is configured for
	People    []reachablePerson `json:"people"`
}

type reachablePerson struct {
	Name     string `json:"name"`
	Display  string `json:"display"`
	Role     string `json:"role"`
	WhatsApp bool   `json:"whatsapp"`
	Claude   bool   `json:"claude"`
	Events   int    `json:"events"` // live assistant subscriptions
}

func (s *Server) notificationsView(ctx context.Context) notificationsView {
	n := s.store.Notifications(ctx)
	v := notificationsView{Notifications: n, HasSecret: n.Webhook.Secret != "",
		Available: map[string]bool{"whatsapp": s.cfg.WhatsApp != nil, "whatsapp_buttons": s.cfg.Buttons != nil && s.cfg.Buttons.TemplateQuick != ""},
		People:    []reachablePerson{}}
	v.Webhook.Secret = ""
	us, _ := s.store.Users(ctx)
	for _, u := range us {
		routine, _ := s.store.claudeRoutine(ctx, u.ID)
		subs, _ := s.store.subscriptionsFor(ctx, u.ID)
		v.People = append(v.People, reachablePerson{u.Name, u.Display, u.Role, u.Phone != "", routine != "", len(subs)})
	}
	return v
}

func (s *Server) consoleNotifications(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	writeJSON(w, s.notificationsView(r.Context()))
}

func (s *Server) consoleSetNotifications(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	old := s.store.Notifications(r.Context())
	var in struct {
		Notifications
		RotateSecret bool `json:"rotate_secret"`
	}
	in.Notifications = old // fields a client does not send (e.g. fallback) keep their values
	if decode(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	n := in.Notifications
	n.Webhook.URL = strings.TrimSpace(n.Webhook.URL)
	n.Reminders = n.Reminders.normalized()
	if _, ok := tierRank[n.Webhook.MinRisk]; !ok {
		n.Webhook.MinRisk = "low"
	}
	if n.Webhook.Enabled && n.Webhook.URL == "" {
		fail(w, http.StatusBadRequest, "the webhook needs a URL")
		return
	}
	if n.Webhook.URL != "" {
		if err := validCallback(n.Webhook.URL, s.cfg.AllowPrivateWebhooks); err != nil {
			fail(w, http.StatusBadRequest, "The webhook URL must be a full https:// address.")
			return
		}
	}
	n.Webhook.Secret = old.Webhook.Secret
	if n.Webhook.URL == "" { // removing the webhook drops its secret too
		n.Webhook = Webhook{MinRisk: n.Webhook.MinRisk}
	}
	fresh := ""
	if n.Webhook.URL != "" && (n.Webhook.Secret == "" || in.RotateSecret) {
		fresh = newWebhookSecret()
		n.Webhook.Secret = fresh
	}
	if err := s.store.SetNotifications(r.Context(), n); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("notifications changed", "by", admin.Name, "whatsapp", n.WhatsApp, "claude", n.Claude, "events", n.Events,
		"webhook", n.Webhook.Enabled, "reminders", n.Reminders.Enabled, "secret_rotated", fresh != "")
	writeJSON(w, map[string]any{"settings": s.notificationsView(r.Context()), "secret": fresh})
}

// consoleTestWebhook sends a signed "test" message and reports what came back.
func (s *Server) consoleTestWebhook(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	wh := s.store.Notifications(r.Context()).Webhook
	if wh.URL == "" || wh.Secret == "" {
		fail(w, http.StatusBadRequest, "save a webhook URL first")
		return
	}
	id := "evt_test_" + time.Now().UTC().Format("20060102T150405")
	body, _ := json.Marshal(map[string]any{"type": "test", "timestamp": time.Now().UTC().Format(time.RFC3339),
		"data": map[string]string{"message": "Owlid webhook test"}})
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	status, _, err := s.postSigned(ctx, wh.URL, "", id, []string{wh.Secret}, body)
	out := map[string]any{"status": status, "ok": err == nil && status >= 200 && status < 300}
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSON(w, out)
}

// consolePersonClaude sets, tests or clears a person's Claude routine. The
// token is the person's own secret: only they can set or test it; an admin
// may also clear it.
func (s *Server) consolePersonClaude(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	u, err := s.store.UserByName(r.Context(), r.PathValue("name"))
	if err != nil {
		fail(w, http.StatusNotFound, "no such person")
		return
	}
	var in struct {
		Routine, Token string
		Clear, Test    bool
	}
	if decode(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	self := u.ID == me.ID
	switch {
	case in.Clear:
		if !self && me.Role != "admin" {
			fail(w, http.StatusForbidden, "only the person or an admin can remove it")
			return
		}
		err = s.store.SetClaudeRoutine(r.Context(), u.ID, "", "")
	case !self:
		fail(w, http.StatusForbidden, "each person connects their own Claude")
		return
	case in.Test:
		err = s.fireRoutine(r.Context(), u, "Owlid test alert: Claude alerts are working. No action needed.")
	default:
		in.Routine, in.Token = strings.TrimSpace(in.Routine), strings.TrimSpace(in.Token)
		if !strings.HasPrefix(in.Routine, "trig_") || !strings.HasPrefix(in.Token, "sk-ant-") {
			fail(w, http.StatusBadRequest, "the routine id starts with trig_ and the token with sk-ant-")
			return
		}
		err = s.store.SetClaudeRoutine(r.Context(), u.ID, in.Routine, in.Token)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.log.Info("claude routine changed", "user", u.Name, "by", me.Name, "clear", in.Clear, "test", in.Test)
	writeJSON(w, map[string]bool{"ok": true})
}
