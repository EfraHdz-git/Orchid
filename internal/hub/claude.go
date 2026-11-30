package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Real-time Claude alerts: each approver can register a Claude routine
// (claude.ai/code/routines, API trigger, push notification on finish).
// When a request reaches them, the hub fires it with the request id; the
// routine uses the Owlid connector to explain the request and Claude pushes
// a one-line summary to the person's phone. The routine never decides:
// approving still needs the WhatsApp code or the passkey.

// DefaultClaudeAPI is the Anthropic API base (hub.yaml claude_api overrides it, for tests).
const DefaultClaudeAPI = "https://api.anthropic.com"

// claudeMigrations add the routine columns (errors mean they exist).
var claudeMigrations = []string{
	`ALTER TABLE users ADD COLUMN claude_routine TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE users ADD COLUMN claude_token TEXT NOT NULL DEFAULT ''`,
}

// SetClaudeRoutine stores (or clears, with empty values) a person's routine.
func (s *Store) SetClaudeRoutine(ctx context.Context, userID, routineID, token string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET claude_routine=?, claude_token=? WHERE id=?`, routineID, token, userID)
	return err
}

func (s *Store) claudeRoutine(ctx context.Context, userID string) (routineID, token string) {
	_ = s.db.QueryRowContext(ctx, `SELECT claude_routine, claude_token FROM users WHERE id=?`, userID).Scan(&routineID, &token)
	return routineID, token
}

// fireClaude fires an approver's routine for a request, if they have one.
func (s *Server) fireClaude(ctx context.Context, u *User, req *Request, who, action string) {
	text := reminderNote(req) + fmt.Sprintf("Owlid request %s: %s wants: %s. Review: %s/r/%s", req.ID, who, action, s.cfg.URL, req.ID)
	switch err := s.fireRoutine(ctx, u, text); {
	case err == nil:
		s.log.Info("claude routine fired", "user", u.Name, "request", req.ID)
	case !errors.Is(err, errNoRoutine):
		s.log.Error("claude routine fire failed", "user", u.Name, "err", err)
	}
}

var errNoRoutine = errors.New("no Claude routine connected")

// fireRoutine sends text to a person's routine.
func (s *Server) fireRoutine(ctx context.Context, u *User, text string) error {
	routine, token := s.store.claudeRoutine(ctx, u.ID)
	if routine == "" || token == "" {
		return errNoRoutine
	}
	base := s.cfg.ClaudeAPI
	if base == "" {
		base = DefaultClaudeAPI
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/v1/claude_code/routines/"+routine+"/fire", bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+token)
	// As in the routine page's example request (the endpoint is experimental).
	r.Header.Set("anthropic-version", "2023-06-01")
	r.Header.Set("anthropic-beta", "experimental-cc-routine-2026-04-01")
	r.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(r)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		s.log.Warn("claude routine refused", "user", u.Name, "status", res.StatusCode, "body", string(msg))
		switch res.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return errors.New("claude rejected the token: check the routine id and token, or create a new token on the routine page")
		case http.StatusNotFound:
			return errors.New("claude does not know that routine id: copy it again from the routine page")
		}
		return fmt.Errorf("claude did not accept the alert (HTTP %d); try again later", res.StatusCode)
	}
	return nil
}
