package hub

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/EfraHdz-git/owlid/internal/approval"
)

// MCP Events (io.modelcontextprotocol/events, as ChatGPT implements it):
// webhook delivery of "approval.requested" to the AI assistant of each
// person who may decide. Served on the same authenticated /mcp endpoint:
// a thin layer answers events/* and adds "events": {} to the initialize
// capabilities; everything else goes to the MCP SDK.

const (
	eventApprovalRequested = "approval.requested"
	subscriptionTTL        = 7 * 24 * time.Hour
	eventsSchema           = `CREATE TABLE IF NOT EXISTS event_subs (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, name TEXT NOT NULL,
  arguments TEXT NOT NULL, url TEXT NOT NULL, secret TEXT NOT NULL, old_secret TEXT NOT NULL DEFAULT '', expires INTEGER NOT NULL);`
)

type subscription struct {
	ID, UserID, Name, URL, Secret, OldSecret string
	Args                                     map[string]any
	Expires                                  time.Time
}

func (s subscription) secrets() []string {
	if s.OldSecret != "" {
		return []string{s.Secret, s.OldSecret}
	}
	return []string{s.Secret}
}

var tierRank = map[string]int{"low": 0, "medium": 1, "high": 2, "critical": 3}

// subscriptionID is deterministic over (principal, URL, name, canonical arguments).
func subscriptionID(userID, url, name string, args map[string]any) string {
	canon, _ := json.Marshal(args) // map keys are sorted: canonical
	h := sha256.Sum256([]byte(userID + "\x00" + url + "\x00" + name + "\x00" + string(canon)))
	return "sub_" + hex.EncodeToString(h[:12])
}

func (st *Store) saveSubscription(ctx context.Context, sub *subscription) error {
	args, _ := json.Marshal(sub.Args)
	_, err := st.db.ExecContext(ctx, `INSERT INTO event_subs (id,user_id,name,arguments,url,secret,old_secret,expires) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET secret=excluded.secret, old_secret=excluded.old_secret, expires=excluded.expires`,
		sub.ID, sub.UserID, sub.Name, string(args), sub.URL, sub.Secret, sub.OldSecret, sub.Expires.Unix())
	return err
}

func (st *Store) subscription(ctx context.Context, id string) (*subscription, error) {
	var sub subscription
	var args string
	var exp int64
	err := st.db.QueryRowContext(ctx, `SELECT id,user_id,name,arguments,url,secret,old_secret,expires FROM event_subs WHERE id=?`, id).
		Scan(&sub.ID, &sub.UserID, &sub.Name, &args, &sub.URL, &sub.Secret, &sub.OldSecret, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	_ = json.Unmarshal([]byte(args), &sub.Args)
	sub.Expires = time.Unix(exp, 0)
	return &sub, err
}

func (st *Store) subscriptionsFor(ctx context.Context, userID string) ([]*subscription, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT id FROM event_subs WHERE user_id=? AND expires>?`, userID, st.now().Unix())
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	var out []*subscription
	for _, id := range ids {
		if sub, err := st.subscription(ctx, id); err == nil {
			out = append(out, sub)
		}
	}
	return out, nil
}

func (st *Store) deleteSubscription(ctx context.Context, id string) error {
	_, err := st.db.ExecContext(ctx, `DELETE FROM event_subs WHERE id=?`, id)
	return err
}

// --- JSON-RPC layer in front of the MCP SDK ---

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func rpcReply(w http.ResponseWriter, id json.RawMessage, result any, rerr *rpcError) {
	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{"jsonrpc": "2.0", "id": id}
	if rerr != nil {
		out["error"] = rerr
	} else {
		out["result"] = result
	}
	_ = json.NewEncoder(w).Encode(out)
}

// withEvents wraps the SDK handler (inside the bearer-token check).
func (s *Server) withEvents(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var req rpcReq
		_ = json.Unmarshal(body, &req) // batches and others pass through
		if req.Method != "" {
			s.log.Info("mcp call", "method", req.Method, "client", r.UserAgent())
		}
		switch {
		case strings.HasPrefix(req.Method, "events/"):
			s.handleEvents(w, r, req)
		case req.Method == "initialize", req.Method == "server/discover": // discover = SEP-2575 stateless handshake (ChatGPT)
			s.initializeWithEvents(w, r, next)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// initializeWithEvents adds "events": {} to the server capabilities of an
// initialize or server/discover result.
func (s *Server) initializeWithEvents(w http.ResponseWriter, r *http.Request, next http.Handler) {
	rec := &captured{header: http.Header{}, code: http.StatusOK}
	next.ServeHTTP(rec, r)
	var msg map[string]any
	if json.Unmarshal(rec.body.Bytes(), &msg) == nil {
		if res, ok := msg["result"].(map[string]any); ok {
			caps, _ := res["capabilities"].(map[string]any)
			if caps == nil {
				caps = map[string]any{}
			}
			caps["events"] = map[string]any{}
			res["capabilities"] = caps
			if b, err := json.Marshal(msg); err == nil {
				rec.body.Reset()
				rec.body.Write(b)
			}
		}
	}
	for k, v := range rec.header {
		w.Header()[k] = v
	}
	w.Header().Del("Content-Length")
	w.WriteHeader(rec.code)
	_, _ = w.Write(rec.body.Bytes())
}

type captured struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (c *captured) Header() http.Header         { return c.header }
func (c *captured) Write(b []byte) (int, error) { return c.body.Write(b) }
func (c *captured) WriteHeader(code int)        { c.code = code }

func (s *Server) eventCatalog() map[string]any {
	return map[string]any{"resultType": "complete", "events": []map[string]any{{
		"name": eventApprovalRequested,
		"description": "An AI coding agent asked for an action that needs this user's approval (a request routed to them, " +
			"or their own when they are away). Use the explain tool for details; approving needs the user's passkey or WhatsApp code.",
		"delivery": []string{"webhook"},
		"inputSchema": map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
			"min_risk": map[string]any{"type": "string", "enum": []string{"low", "medium", "high", "critical"},
				"description": "only requests at or above this risk (default: all)"}}},
		"payloadSchema": map[string]any{"type": "object", "properties": map[string]any{
			"request_id": map[string]any{"type": "string"}, "requester": map[string]any{"type": "string"},
			"device": map[string]any{"type": "string"}, "action": map[string]any{"type": "string", "description": "untrusted, from the agent"},
			"risk": map[string]any{"type": "string"}, "rule": map[string]any{"type": "string"},
			"decision_link": map[string]any{"type": "string"}}},
	}, {
		"name": eventNotice,
		"description": "News from Owlid for this user: new or changed company tools for their agents, catalog decisions, " +
			"and decisions on their own agents' parked requests (approved: tell the agent to continue). Show the text to the user.",
		"delivery":    []string{"webhook"},
		"inputSchema": map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}},
		"payloadSchema": map[string]any{"type": "object", "properties": map[string]any{
			"kind": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"},
			"text": map[string]any{"type": "string"}, "link": map[string]any{"type": "string"}}},
	}}}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, req rpcReq) {
	ti := auth.TokenInfoFromContext(r.Context())
	if ti == nil || ti.UserID == "" {
		rpcReply(w, req.ID, nil, &rpcError{Code: -32001, Message: "not signed in"})
		return
	}
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
		Delivery  struct {
			Mode, URL, Secret string
		} `json:"delivery"`
		TTLMs *int64 `json:"ttlMs"`
	}
	_ = json.Unmarshal(req.Params, &p)
	bad := func(msg string) { rpcReply(w, req.ID, nil, &rpcError{Code: -32602, Message: msg}) }
	switch req.Method {
	case "events/list":
		rpcReply(w, req.ID, s.eventCatalog(), nil)
		return
	case "events/subscribe", "events/unsubscribe":
	default:
		rpcReply(w, req.ID, nil, &rpcError{Code: -32601, Message: "unknown method " + req.Method})
		return
	}
	if p.Name != eventApprovalRequested && p.Name != eventNotice {
		bad("unknown event " + p.Name)
		return
	}
	if p.Arguments == nil {
		p.Arguments = map[string]any{}
	}
	for k, v := range p.Arguments {
		if mr, ok := v.(string); p.Name != eventApprovalRequested || k != "min_risk" || !ok || tierRank[mr] == 0 && mr != "low" {
			bad("arguments: only min_risk (low|medium|high|critical) is supported")
			return
		}
	}
	if p.Delivery.Mode != "webhook" {
		bad("only webhook delivery is supported")
		return
	}
	if err := validCallback(p.Delivery.URL, s.cfg.AllowPrivateWebhooks); err != nil {
		bad(err.Error())
		return
	}
	id := subscriptionID(ti.UserID, p.Delivery.URL, p.Name, p.Arguments)
	if req.Method == "events/unsubscribe" {
		_ = s.store.deleteSubscription(r.Context(), id)
		rpcReply(w, req.ID, map[string]any{}, nil)
		return
	}
	if _, err := decodeSecret(p.Delivery.Secret); err != nil {
		bad("delivery.secret: " + err.Error())
		return
	}
	sub, err := s.store.subscription(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		sub = &subscription{ID: id, UserID: ti.UserID, Name: p.Name, URL: p.Delivery.URL, Args: p.Arguments}
		// New callback: prove the receiver controls it and holds the secret.
		if reason, err := s.verifyCallback(r.Context(), id, p.Delivery.URL, p.Delivery.Secret); err != nil {
			s.log.Warn("event callback verification failed", "user", ti.UserID, "reason", reason, "err", err)
			rpcReply(w, req.ID, nil, &rpcError{Code: -32015, Message: "callback verification failed", Data: map[string]string{"reason": reason}})
			return
		}
	} else if err != nil {
		rpcReply(w, req.ID, nil, &rpcError{Code: -32603, Message: err.Error()})
		return
	}
	if sub.Secret != "" && sub.Secret != p.Delivery.Secret {
		sub.OldSecret = sub.Secret // rotation: sign with both for a while
	}
	sub.Secret = p.Delivery.Secret
	ttl := subscriptionTTL
	if p.TTLMs != nil && *p.TTLMs > 0 && time.Duration(*p.TTLMs)*time.Millisecond < ttl {
		ttl = time.Duration(*p.TTLMs) * time.Millisecond
	}
	sub.Expires = time.Now().Add(ttl).UTC().Truncate(time.Second)
	if err := s.store.saveSubscription(r.Context(), sub); err != nil {
		rpcReply(w, req.ID, nil, &rpcError{Code: -32603, Message: err.Error()})
		return
	}
	s.log.Info("event subscription", "user", ti.UserID, "id", id, "expires", sub.Expires)
	rpcReply(w, req.ID, map[string]any{"id": id, "refreshBefore": sub.Expires.Add(-time.Hour).Format(time.RFC3339),
		"cursor": nil, "truncated": false}, nil)
}

// verifyCallback runs the challenge handshake against a new callback URL.
func (s *Server) verifyCallback(ctx context.Context, subID, url, secret string) (string, error) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	challenge := hex.EncodeToString(b)
	body, _ := json.Marshal(map[string]string{"type": "verification", "challenge": challenge})
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, resp, err := s.postSigned(ctx, url, subID, "msg_verify_"+challenge[:16], []string{secret}, body)
	if err != nil {
		return "unreachable", err
	}
	if status < 200 || status >= 300 {
		return "challenge_failed", fmt.Errorf("status %d", status)
	}
	var echo struct {
		Challenge string `json:"challenge"`
	}
	if json.Unmarshal(resp, &echo) != nil || subtle.ConstantTimeCompare([]byte(echo.Challenge), []byte(challenge)) != 1 {
		return "challenge_failed", errors.New("challenge not echoed")
	}
	return "", nil
}

// publishApproval delivers approval.requested to every subscription of u.
func (s *Server) publishApproval(ctx context.Context, u *User, req *Request, who, device string) {
	subs, err := s.store.subscriptionsFor(ctx, u.ID)
	if err != nil || len(subs) == 0 {
		return
	}
	var ar approval.Request
	_ = json.Unmarshal(req.Data, &ar)
	action := rawAction(ar)
	for _, sub := range subs {
		if sub.Name != eventApprovalRequested {
			continue
		}
		if mr, _ := sub.Args["min_risk"].(string); mr != "" && tierRank[req.Tier] < tierRank[mr] {
			continue
		}
		eventID := "evt_" + req.ID + "_" + sub.ID[4:12] + eventSuffix(req)
		body, _ := json.Marshal(map[string]any{"eventId": eventID, "name": eventApprovalRequested,
			"timestamp": req.Created.UTC().Format(time.RFC3339), "cursor": nil,
			"data": map[string]any{"request_id": req.ID, "requester": who, "device": device, "action": truncate(action, 2000),
				"risk": req.Tier, "rule": ar.Hit.RuleID, "reminder": req.Reminders, "decision_link": s.cfg.URL + "/r/" + req.ID}})
		if len(body) > maxEventBody {
			continue
		}
		go s.deliver(context.WithoutCancel(ctx), sub, body, eventID)
	}
}
