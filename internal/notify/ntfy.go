// Package notify delivers escalations to humans. The ntfy notifier sends a
// push notification with signed Approve/Deny buttons; the buttons publish
// to a private reply topic that the daemon subscribes to, so no inbound
// port is ever opened on the developer's machine.
package notify

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
)

const replyPrefix = "owlid1"

// Ntfy notifies through an ntfy server (ntfy.sh or self-hosted).
type Ntfy struct {
	cfg     config.Ntfy
	client  *http.Client
	machine string
}

// NewNtfy returns an ntfy notifier.
func NewNtfy(cfg config.Ntfy, machine string) *Ntfy {
	return &Ntfy{cfg: cfg, client: &http.Client{Timeout: 15 * time.Second}, machine: machine}
}

type ntfyAction struct {
	Action string `json:"action"`
	Label  string `json:"label"`
	URL    string `json:"url"`
	Method string `json:"method"`
	Body   string `json:"body"`
	Clear  bool   `json:"clear"`
}

type ntfyMessage struct {
	Topic    string       `json:"topic"`
	Title    string       `json:"title"`
	Message  string       `json:"message"`
	Priority int          `json:"priority"`
	Actions  []ntfyAction `json:"actions,omitempty"`
}

// Notify publishes the request with Approve and Deny buttons.
func (n *Ntfy) Notify(ctx context.Context, r approval.Request) error {
	reply := strings.TrimRight(n.cfg.Server, "/") + "/" + n.cfg.ReplyTopic
	button := func(label, decision string) ntfyAction {
		return ntfyAction{Action: "http", Label: label, URL: reply, Method: "POST",
			Body: Sign(n.cfg.Secret, r.ID, decision), Clear: true}
	}
	return n.publish(ctx, ntfyMessage{
		Topic:    n.cfg.Topic,
		Title:    fmt.Sprintf("Owlid: approval needed (%s)", r.Hit.Tier),
		Message:  Describe(r, n.machine),
		Priority: priority(r.Hit.Tier),
		Actions:  []ntfyAction{button("Approve", "approve"), button("Deny", "deny")},
	})
}

// Test sends a plain notification to check the setup end to end.
func (n *Ntfy) Test(ctx context.Context) error {
	return n.publish(ctx, ntfyMessage{Topic: n.cfg.Topic, Title: "Owlid", Priority: 3,
		Message: "Notifications from Owlid on " + n.machine + " will arrive here."})
}

func (n *Ntfy) publish(ctx context.Context, m ntfyMessage) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(n.cfg.Server, "/"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	n.auth(req)
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("ntfy publish: %s", resp.Status)
	}
	return nil
}

func (n *Ntfy) auth(req *http.Request) {
	if n.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+n.cfg.Token)
	}
}

// Listen subscribes to the reply topic and hands every validly signed
// decision to resolve, reconnecting with backoff until ctx ends.
func (n *Ntfy) Listen(ctx context.Context, log *slog.Logger, resolve func(id string, approved bool)) {
	since := time.Now().Unix()
	backoff := time.Second
	for ctx.Err() == nil {
		err := n.subscribe(ctx, since, resolve)
		if ctx.Err() != nil {
			return
		}
		log.Warn("ntfy reply stream ended; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
		since = time.Now().Add(-2 * time.Minute).Unix() // overlap; replies are single use anyway
	}
}

func (n *Ntfy) subscribe(ctx context.Context, since int64, resolve func(string, bool)) error {
	url := fmt.Sprintf("%s/%s/json?since=%d", strings.TrimRight(n.cfg.Server, "/"), n.cfg.ReplyTopic, since)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	n.auth(req)
	resp, err := (&http.Client{}).Do(req) // streaming: no overall timeout
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("ntfy subscribe: %s", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		var m struct {
			Event   string `json:"event"`
			Message string `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.Event != "message" {
			continue
		}
		if id, approved, ok := Verify(n.cfg.Secret, m.Message); ok {
			resolve(id, approved)
		}
	}
	return sc.Err()
}

// Sign builds an action payload: owlid1:<id>:<decision>:<mac>.
func Sign(secret, id, decision string) string {
	return strings.Join([]string{replyPrefix, id, decision, mac(secret, id, decision)}, ":")
}

// Verify checks a payload's signature and returns the decision it carries.
func Verify(secret, payload string) (id string, approved, ok bool) {
	parts := strings.Split(strings.TrimSpace(payload), ":")
	if len(parts) != 4 || parts[0] != replyPrefix || (parts[2] != "approve" && parts[2] != "deny") {
		return "", false, false
	}
	if !hmac.Equal([]byte(parts[3]), []byte(mac(secret, parts[1], parts[2]))) {
		return "", false, false
	}
	return parts[1], parts[2] == "approve", true
}

func mac(secret, id, decision string) string {
	key, err := hex.DecodeString(secret)
	if err != nil {
		key = []byte(secret)
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte(id + ":" + decision))
	return hex.EncodeToString(h.Sum(nil))
}

func priority(t event.Tier) int {
	switch t {
	case event.TierCritical:
		return 5
	case event.TierHigh:
		return 4
	default:
		return 3
	}
}
