package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/EfraHdz-git/owlid/internal/approval"
)

// The team roster says which passkey belongs to which person with which
// role. An admin signs it with their own passkey, so the hub can store and
// serve it but cannot forge it. Daemons pin the first roster they see (at
// `owlid login`) and afterwards accept a new version only when an admin of
// the roster they already trust signed it. They then verify high and
// critical approvals against the approver's passkey themselves: a
// compromised hub cannot approve them.

// RosterCred is one passkey: its credential id (base64url) and COSE public key (base64).
type RosterCred struct {
	ID        string `json:"id"`
	PublicKey string `json:"public_key"`
}

// RosterEntry is one person.
type RosterEntry struct {
	User        string       `json:"user"`
	Display     string       `json:"display"`
	Role        string       `json:"role"`
	Groups      []string     `json:"groups,omitempty"`
	Credentials []RosterCred `json:"credentials"`
}

// Roster is the signed content. Hub binds it to one hub origin.
type Roster struct {
	Version int           `json:"version"`
	Hub     string        `json:"hub"`
	Issued  time.Time     `json:"issued"`
	Entries []RosterEntry `json:"entries"`
}

// Assertion is a WebAuthn assertion in transport form (base64url fields).
type Assertion struct {
	CredentialID      string `json:"credential_id"`
	ClientDataJSON    string `json:"client_data_json"`
	AuthenticatorData string `json:"authenticator_data"`
	Signature         string `json:"signature"`
}

// SignedRoster is a roster with the signing admin's passkey assertion over
// RosterChallenge(Roster). Roster holds the exact signed bytes.
type SignedRoster struct {
	Roster    json.RawMessage `json:"roster"`
	Signer    string          `json:"signer"`
	Assertion Assertion       `json:"assertion"`
}

// Evidence is what a passkey decision carries to the device.
type Evidence struct {
	Assertion Assertion `json:"assertion"`
	Nonce     string    `json:"nonce"` // base64url
}

// RosterChallenge is the WebAuthn challenge an admin signs for a roster.
func RosterChallenge(roster []byte) []byte {
	h := sha256.New()
	h.Write([]byte("owlid-roster/v1\n"))
	h.Write(roster)
	return h.Sum(nil)
}

// ActionDigest commits to what an approver is shown and approves. The hub
// and the daemon compute it from the same (redacted) request.
func ActionDigest(r approval.Request) []byte {
	n := r.ToolCall.Normalized
	h := sha256.New()
	fmt.Fprintf(h, "owlid-action/v1\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s",
		r.ID, r.ToolCall.Tool, r.ToolCall.Kind, n.Command, strings.Join(n.Paths, "\x1f"), strings.Join(n.URLs, "\x1f"),
		r.Hit.RuleID, r.Hit.Tier, strings.Join(r.Hit.Approvers, ","))
	return h.Sum(nil)
}

// AssertionFromBrowser converts the JSON a browser posts (PublicKeyCredential
// with base64url response fields) to an Assertion.
func AssertionFromBrowser(raw []byte) (Assertion, error) {
	var in struct {
		RawID    string `json:"rawId"`
		Response struct {
			ClientDataJSON    string `json:"clientDataJSON"`
			AuthenticatorData string `json:"authenticatorData"`
			Signature         string `json:"signature"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || in.RawID == "" || in.Response.Signature == "" {
		return Assertion{}, errors.New("not a WebAuthn assertion")
	}
	return Assertion{CredentialID: in.RawID, ClientDataJSON: in.Response.ClientDataJSON,
		AuthenticatorData: in.Response.AuthenticatorData, Signature: in.Response.Signature}, nil
}

// CanApproveEntry applies the role and group rules to a roster entry.
func CanApproveEntry(e RosterEntry, groups []string) bool {
	u := User{Role: e.Role, Groups: e.Groups}
	return u.CanApprove(groups)
}

// --- storage ---

const rosterSchema = `CREATE TABLE IF NOT EXISTS rosters (version INTEGER PRIMARY KEY, data TEXT NOT NULL, created INTEGER NOT NULL);`

// LatestRoster returns the newest signed roster, or nil.
func (s *Store) LatestRoster(ctx context.Context) (*SignedRoster, int, error) {
	var v int
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT version, data FROM rosters ORDER BY version DESC LIMIT 1`).Scan(&v, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var sr SignedRoster
	if err := json.Unmarshal([]byte(data), &sr); err != nil {
		return nil, 0, err
	}
	return &sr, v, nil
}

func (s *Store) saveRoster(ctx context.Context, version int, sr *SignedRoster) error {
	data, _ := json.Marshal(sr)
	_, err := s.db.ExecContext(ctx, `INSERT INTO rosters (version, data, created) VALUES (?,?,?)`, version, string(data), s.now().Unix())
	return err
}

// draftRoster builds the roster from the current people and passkeys.
func (s *Server) draftRoster(ctx context.Context) (Roster, error) {
	users, err := s.store.Users(ctx)
	if err != nil {
		return Roster{}, err
	}
	_, v, err := s.store.LatestRoster(ctx)
	if err != nil {
		return Roster{}, err
	}
	r := Roster{Version: v + 1, Hub: s.cfg.URL, Issued: time.Now().UTC().Truncate(time.Second), Entries: []RosterEntry{}}
	for _, u := range users {
		e := RosterEntry{User: u.Name, Display: u.Display, Role: u.Role, Groups: u.Groups, Credentials: []RosterCred{}}
		for _, c := range u.WebAuthnCredentials() {
			e.Credentials = append(e.Credentials, RosterCred{ID: base64.RawURLEncoding.EncodeToString(c.ID), PublicKey: base64.StdEncoding.EncodeToString(c.PublicKey)})
		}
		slices.SortFunc(e.Credentials, func(a, b RosterCred) int { return strings.Compare(a.ID, b.ID) })
		r.Entries = append(r.Entries, e)
	}
	slices.SortFunc(r.Entries, func(a, b RosterEntry) int { return strings.Compare(a.User, b.User) })
	return r, nil
}

// sameEntries reports whether two rosters list the same people and keys.
func sameEntries(a, b Roster) bool {
	x, _ := json.Marshal(a.Entries)
	y, _ := json.Marshal(b.Entries)
	return bytes.Equal(x, y)
}

// --- HTTP: admins sign, devices fetch ---

func (s *Server) rosterStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	draft, err := s.draftRoster(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{"draft": draft, "can_sign": u.Role == "admin", "pending": true}
	if sr, v, _ := s.store.LatestRoster(r.Context()); sr != nil {
		var cur Roster
		_ = json.Unmarshal(sr.Roster, &cur)
		out["current"] = map[string]any{"version": v, "signer": sr.Signer, "issued": cur.Issued}
		out["pending"] = !sameEntries(cur, draft)
	}
	writeJSON(w, out)
}

func (s *Server) rosterSignBegin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if u.Role != "admin" {
		fail(w, http.StatusForbidden, "only an admin can sign the team roster")
		return
	}
	draft, err := s.draftRoster(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	data, _ := json.Marshal(draft)
	assertion, session, err := s.wa.BeginLogin(u, webauthn.WithChallenge(RosterChallenge(data)),
		webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		fail(w, http.StatusBadRequest, "you have no passkey registered: "+err.Error())
		return
	}
	id := s.cer.put(&ceremony{session: *session, purpose: "roster", userID: u.ID, nonce: data})
	writeJSON(w, map[string]any{"ceremony": id, "options": assertion, "version": draft.Version})
}

func (s *Server) rosterSignFinish(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	cer, ok := s.cer.take(r.URL.Query().Get("ceremony"), "roster")
	if !ok || cer.userID != u.ID || u.Role != "admin" {
		fail(w, http.StatusBadRequest, "this signature expired; try again")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		fail(w, http.StatusBadRequest, "bad assertion")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if err := s.verifyDecision(r, u, cer); err != nil {
		fail(w, http.StatusUnauthorized, err.Error())
		return
	}
	a, err := AssertionFromBrowser(raw)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var draft Roster
	_ = json.Unmarshal(cer.nonce, &draft)
	if _, v, _ := s.store.LatestRoster(r.Context()); v+1 != draft.Version {
		fail(w, http.StatusConflict, "the roster changed while you were signing; try again")
		return
	}
	if err := s.store.saveRoster(r.Context(), draft.Version, &SignedRoster{Roster: cer.nonce, Signer: u.Name, Assertion: a}); err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	s.log.Info("team roster signed", "version", draft.Version, "by", u.Name, "people", len(draft.Entries))
	writeJSON(w, map[string]int{"version": draft.Version})
}

func (s *Server) deviceRoster(w http.ResponseWriter, r *http.Request) {
	sr, _, err := s.store.LatestRoster(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sr == nil {
		fail(w, http.StatusNotFound, "no signed team roster yet")
		return
	}
	writeJSON(w, sr)
}
