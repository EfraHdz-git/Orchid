package hub

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

// ErrPending means a device code has not been approved yet.
var ErrPending = errors.New("authorization pending")

// Device is an enrolled machine: its daemon holds a bearer token.
type Device struct {
	ID       string    `json:"id"`
	UserID   string    `json:"user_id"`
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
}

// DeviceCodeTTL is how long `owlid login` waits for the user to confirm.
const DeviceCodeTTL = 10 * time.Minute

// userCodeAlphabet avoids look-alike characters (0/O, 1/I/L).
const userCodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func userCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	out := make([]byte, 0, 9)
	for i, c := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, userCodeAlphabet[int(c)%len(userCodeAlphabet)])
	}
	return string(out)
}

// NormalizeUserCode accepts what people type: lower case, no dash, spaces.
func NormalizeUserCode(s string) string {
	s = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(s))
	if len(s) != 8 {
		return s
	}
	return s[:4] + "-" + s[4:]
}

// NewDeviceCode starts a device authorization (RFC 8628 style): the daemon
// keeps deviceCode secret and polls; the person types userCode in a browser.
func (s *Store) NewDeviceCode(ctx context.Context, name string) (deviceCode, user string, err error) {
	deviceCode, hash := Secret()
	user = userCode()
	_, err = s.db.ExecContext(ctx, `INSERT INTO device_codes (user_code,code_hash,name,expires) VALUES (?,?,?,?)`,
		user, hash, name, s.now().Add(DeviceCodeTTL).Unix())
	return deviceCode, user, err
}

// DeviceCodeName returns the machine name a pending code was issued for.
func (s *Store) DeviceCodeName(ctx context.Context, user string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM device_codes WHERE user_code=? AND status='pending' AND expires>?`,
		NormalizeUserCode(user), s.now().Unix()).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// AnswerDeviceCode approves or denies a pending code on behalf of userID.
func (s *Store) AnswerDeviceCode(ctx context.Context, user, userID string, approve bool) error {
	status := map[bool]string{true: "approved", false: "denied"}[approve]
	res, err := s.db.ExecContext(ctx, `UPDATE device_codes SET status=?, user_id=? WHERE user_code=? AND status='pending' AND expires>?`,
		status, userID, NormalizeUserCode(user), s.now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimDeviceCode exchanges an approved device code for a device and its
// bearer token, exactly once.
func (s *Store) ClaimDeviceCode(ctx context.Context, deviceCode string) (*Device, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback() }()
	var name, userID, status string
	err = tx.QueryRowContext(ctx, `SELECT name,user_id,status FROM device_codes WHERE code_hash=? AND expires>?`,
		HashSecret(deviceCode), s.now().Unix()).Scan(&name, &userID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	switch status {
	case "pending":
		return nil, "", ErrPending
	case "denied":
		_, _ = tx.ExecContext(ctx, `DELETE FROM device_codes WHERE code_hash=?`, HashSecret(deviceCode))
		_ = tx.Commit()
		return nil, "", ErrNotFound
	}
	tok, hash := Secret()
	d := &Device{ID: newID(), UserID: userID, Name: name, Created: s.now()}
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id,user_id,name,token_hash,created) VALUES (?,?,?,?,?)`,
		d.ID, d.UserID, d.Name, hash, d.Created.Unix()); err != nil {
		return nil, "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_codes WHERE code_hash=?`, HashSecret(deviceCode)); err != nil {
		return nil, "", err
	}
	return d, tok, tx.Commit()
}

// DeviceByToken authenticates a daemon and records that it was seen.
func (s *Store) DeviceByToken(ctx context.Context, token string) (*Device, error) {
	var d Device
	var created, seen int64
	err := s.db.QueryRowContext(ctx, `SELECT id,user_id,name,created,last_seen FROM devices WHERE token_hash=?`, HashSecret(token)).
		Scan(&d.ID, &d.UserID, &d.Name, &created, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Created, d.LastSeen = time.Unix(created, 0), s.now()
	_, _ = s.db.ExecContext(ctx, `UPDATE devices SET last_seen=? WHERE id=?`, d.LastSeen.Unix(), d.ID)
	return &d, nil
}

// Devices lists enrolled devices; an empty userID lists all.
func (s *Store) Devices(ctx context.Context, userID string) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,name,created,last_seen FROM devices WHERE ?='' OR user_id=? ORDER BY created`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Device
	for rows.Next() {
		var d Device
		var created, seen int64
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &created, &seen); err != nil {
			return nil, err
		}
		d.Created, d.LastSeen = time.Unix(created, 0), time.Unix(seen, 0)
		out = append(out, d)
	}
	return out, rows.Err()
}

// RevokeDevice deletes a device; its token stops working immediately.
func (s *Store) RevokeDevice(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Request statuses.
const (
	StatusOpen     = "open"
	StatusApproved = "approved"
	StatusDenied   = "denied"
	StatusClosed   = "closed"  // answered on another surface (desk, local UI)
	StatusExpired  = "expired" // nobody answered in time
)

// RequestTTL is how long an unanswered request stays open (it matches the
// daemon's one-time grant lifetime).
const RequestTTL = 24 * time.Hour

// Request is an escalation as the hub stores it. Data is the redacted,
// class B request the daemon sent (approval.Request JSON).
type Request struct {
	ID        string            `json:"id"`
	DeviceID  string            `json:"device_id"`
	OwnerID   string            `json:"owner_id"`
	Data      json.RawMessage   `json:"data"`
	Approvers []string          `json:"approvers"`
	Tier      string            `json:"tier"`
	Status    string            `json:"status"`
	DecidedBy string            `json:"decided_by,omitempty"`
	Via       string            `json:"via,omitempty"`
	DecidedAt time.Time         `json:"decided_at"`
	Signature string            `json:"signature,omitempty"`
	Evidence  json.RawMessage   `json:"-"` // the approver's WebAuthn assertion, for audit and phase 3c
	Created   time.Time         `json:"created"`
	Reminders int               `json:"reminders,omitempty"` // reminders sent so far
	Lead      json.RawMessage   `json:"lead,omitempty"`      // the lead agent's verdict, when it triaged
	Answers   map[string]string `json:"answers,omitempty"`   // a question's answers, when answered
	Cosigners []Cosign          `json:"-"`                   // earlier approvers of a two-person request
}

// CreateRequest stores an escalation. Re-sending the same id from the same
// device is a no-op; another device can never claim that id.
func (s *Store) CreateRequest(ctx context.Context, r *Request) error {
	approvers, _ := json.Marshal(r.Approvers)
	res, err := s.db.ExecContext(ctx, `INSERT INTO requests (id,device_id,owner_id,data,approvers,tier,created) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(id) DO NOTHING`, r.ID, r.DeviceID, r.OwnerID, string(r.Data), string(approvers), r.Tier, s.now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if existing, err := s.Request(ctx, r.ID); err != nil || existing.DeviceID != r.DeviceID {
			return errors.New("request id already used")
		}
	}
	return nil
}

const requestCols = `id,device_id,owner_id,data,approvers,tier,status,decided_by,via,decided_at,evidence,signature,created,reminders,lead,answers,cosigners`

func scanRequest(scan func(...any) error) (*Request, error) {
	var r Request
	var data, approvers, evidence, leadRaw, answers, cosigners string
	var decided, created int64
	if err := scan(&r.ID, &r.DeviceID, &r.OwnerID, &data, &approvers, &r.Tier, &r.Status, &r.DecidedBy, &r.Via, &decided, &evidence, &r.Signature, &created, &r.Reminders, &leadRaw, &answers, &cosigners); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.Data = json.RawMessage(data)
	if cosigners != "" {
		_ = json.Unmarshal([]byte(cosigners), &r.Cosigners)
	}
	if answers != "" {
		_ = json.Unmarshal([]byte(answers), &r.Answers)
	}
	if leadRaw != "" {
		r.Lead = json.RawMessage(leadRaw)
	}
	if evidence != "" {
		r.Evidence = json.RawMessage(evidence)
	}
	_ = json.Unmarshal([]byte(approvers), &r.Approvers)
	r.Created = time.Unix(created, 0)
	if decided > 0 {
		r.DecidedAt = time.Unix(decided, 0)
	}
	return &r, nil
}

// Request loads one escalation, expiring it if it outlived RequestTTL.
func (s *Store) Request(ctx context.Context, id string) (*Request, error) {
	s.expire(ctx)
	return scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM requests WHERE id=?`, id).Scan)
}

func (s *Store) expire(ctx context.Context) {
	_, _ = s.db.ExecContext(ctx, `UPDATE requests SET status='expired' WHERE status='open' AND created<=?`, s.now().Add(-RequestTTL).Unix())
}

func (s *Store) queryRequests(ctx context.Context, where string, args ...any) ([]*Request, error) {
	return s.queryRequestsOrdered(ctx, where, "ORDER BY created", args...)
}

// queryRequestsOrdered is queryRequests with its own ORDER BY / LIMIT tail.
func (s *Store) queryRequestsOrdered(ctx context.Context, where, tail string, args ...any) ([]*Request, error) {
	s.expire(ctx)
	rows, err := s.db.QueryContext(ctx, `SELECT `+requestCols+` FROM requests WHERE `+where+` `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*Request
	for rows.Next() {
		r, err := scanRequest(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Inbox lists open requests u may decide: their own when nobody else is
// named (solo), or ones routed to a group u belongs to, never their own.
func (s *Store) Inbox(ctx context.Context, u *User) ([]*Request, error) {
	all, err := s.queryRequests(ctx, `status='open'`)
	if err != nil {
		return nil, err
	}
	var out []*Request
	for _, r := range all {
		if MayDecide(u, r) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// Recent lists the latest requests involving u (owned or decided).
func (s *Store) Recent(ctx context.Context, u *User, limit int) ([]*Request, error) {
	return s.queryRequestsOrdered(ctx, `status!='open' AND (owner_id=? OR decided_by=?) AND created>?`, `ORDER BY created DESC LIMIT ?`,
		u.ID, u.Name, s.now().Add(-7*24*time.Hour).Unix(), limit)
}

// ErrSelfApproval means the requester tried to approve their own routed request.
var ErrSelfApproval = errors.New("a requester cannot approve their own request")

// MayDecide applies the separation of duties.
func MayDecide(u *User, r *Request) error {
	switch {
	case len(r.Approvers) == 0 && r.OwnerID == u.ID:
		// The hub's own check, whatever the device sent: a role whose profile
		// routes this tier elsewhere cannot decide it alone (an old daemon or
		// a weakened local profile would otherwise let a junior approve their
		// own critical action).
		if groups := tierApprovers(u.Role, r.Tier); len(groups) > 0 {
			return errors.New("as " + u.Role + " you cannot decide your own " + r.Tier + "-risk request; it needs " + strings.Join(groups, " or "))
		}
		return nil
	case len(r.Approvers) == 0:
		return errors.New("this request is for its owner only")
	case r.OwnerID == u.ID:
		return ErrSelfApproval
	case !u.CanApprove(r.Approvers):
		return errors.New("requires approval from " + strings.Join(r.Approvers, " or "))
	}
	return nil
}

// Decide records a human decision on an open request, exactly once.
func (s *Store) Decide(ctx context.Context, id string, approved bool, by, via string, at time.Time, evidence []byte, signature string) error {
	status := map[bool]string{true: StatusApproved, false: StatusDenied}[approved]
	if approved {
		if r, err := s.Request(ctx, id); err == nil {
			if len(questionsOf(r)) > 0 && len(r.Answers) == 0 {
				return ErrNeedsAnswers
			}
			if len(r.Cosigners)+1 < quorumOf(r) {
				return ErrNeedsQuorum
			}
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE requests SET status=?, decided_by=?, via=?, decided_at=?, evidence=?, signature=? WHERE id=? AND status='open'`,
		status, by, via, at.Unix(), string(evidence), signature, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("the request is no longer open")
	}
	return nil
}

// CloseRequest marks a request answered elsewhere (by its own device).
func (s *Store) CloseRequest(ctx context.Context, id, deviceID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE requests SET status='closed', delivered=1 WHERE id=? AND device_id=? AND status='open'`, id, deviceID)
	return err
}

// Undelivered lists decisions not yet acknowledged by the device.
func (s *Store) Undelivered(ctx context.Context, deviceID string) ([]*Request, error) {
	return s.queryRequests(ctx, `device_id=? AND delivered=0 AND status IN ('approved','denied')`, deviceID)
}

// Ack marks decisions delivered.
func (s *Store) Ack(ctx context.Context, deviceID string, ids []string) error {
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `UPDATE requests SET delivered=1 WHERE id=? AND device_id=?`, id, deviceID); err != nil {
			return err
		}
	}
	return nil
}

// tierApprovers is who a role's profile routes escalations of a tier to
// (policy route_tiers), or nil.
func tierApprovers(role, tier string) []string {
	prof, err := policy.Profile(role)
	if err != nil {
		return nil
	}
	return prof.RouteTiers[event.Tier(tier)]
}
