package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/EfraHdz-git/owlid/internal/policy"
)

// Company profiles (phase 6): admins replace a role's built-in profile with
// their own policy YAML and publish it with a passkey, like knowledge. The
// hub fixes the exact bytes; devices accept them only when an admin of
// their pinned roster signed them, check that they merge with the built-in
// pack (critical rules can never be relaxed), and use them as the locked
// profile for that role. A compromised hub cannot loosen anyone's policy.

const profilesSchema = `CREATE TABLE IF NOT EXISTS team_profiles (role TEXT PRIMARY KEY, yaml TEXT NOT NULL, revision INTEGER NOT NULL,
  signed TEXT NOT NULL, signer TEXT NOT NULL, assertion TEXT NOT NULL, updated INTEGER NOT NULL);`

// SignedProfileForm is what an admin signs and devices load.
type SignedProfileForm struct {
	V        string `json:"v"` // "owlid-profile/v1"
	Hub      string `json:"hub"`
	Role     string `json:"role"`
	YAML     string `json:"yaml"`
	Revision int    `json:"revision"`
}

// ProfileChallenge is the WebAuthn challenge an admin signs for a profile.
func ProfileChallenge(signed []byte) []byte {
	h := sha256.New()
	h.Write([]byte("owlid-profile/v1\n"))
	h.Write(signed)
	return h.Sum(nil)
}

// TeamProfile is a published company profile.
type TeamProfile struct {
	Role      string     `json:"role"`
	YAML      string     `json:"yaml"`
	Revision  int        `json:"revision"`
	Signed    []byte     `json:"signed"`
	Signer    string     `json:"signer"`
	Assertion *Assertion `json:"assertion"`
}

func (s *Store) teamProfile(ctx context.Context, role string) (*TeamProfile, error) {
	var p TeamProfile
	var signed, assertion string
	err := s.db.QueryRowContext(ctx, `SELECT role, yaml, revision, signed, signer, assertion FROM team_profiles WHERE role=?`, role).
		Scan(&p.Role, &p.YAML, &p.Revision, &signed, &p.Signer, &assertion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Signed = []byte(signed)
	_ = json.Unmarshal([]byte(assertion), &p.Assertion)
	return &p, nil
}

// ValidateProfile checks a profile YAML as a locked layer over the built-in
// pack (devices run the same check).
func ValidateProfile(role, yaml string) error {
	f, err := policy.Parse([]byte(yaml), "team:"+role)
	if err != nil {
		return err
	}
	f.Locked = true
	_, err = policy.Merge(policy.Builtin(), f)
	return err
}

func (s *Server) consoleProfiles(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	type view struct {
		Role     string `json:"role"`
		YAML     string `json:"yaml"`
		Team     bool   `json:"team"` // the company's own, not the built-in
		Revision int    `json:"revision,omitempty"`
		Signer   string `json:"signer,omitempty"`
	}
	var out []view
	for _, role := range Roles {
		v := view{Role: role}
		if p, err := s.store.teamProfile(r.Context(), role); err == nil && p != nil {
			v.YAML, v.Team, v.Revision, v.Signer = p.YAML, true, p.Revision, p.Signer
		} else if src, err := policy.ProfileSource(role); err == nil {
			v.YAML = string(src)
		}
		out = append(out, v)
	}
	writeJSON(w, out)
}

func (s *Server) consoleProfileBegin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	role := r.PathValue("role")
	var in struct {
		YAML string `json:"yaml"`
	}
	if !slices.Contains(Roles, role) || decode(r, &in) != nil || len(in.YAML) > 64<<10 {
		fail(w, http.StatusBadRequest, "a role and its policy YAML (up to 64 KB) are required")
		return
	}
	if err := ValidateProfile(role, in.YAML); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	rev := 0
	if p, err := s.store.teamProfile(r.Context(), role); err == nil && p != nil {
		if p.YAML == in.YAML {
			writeJSON(w, map[string]bool{"unchanged": true})
			return
		}
		rev = p.Revision
	}
	data, _ := json.Marshal(SignedProfileForm{V: "owlid-profile/v1", Hub: s.cfg.URL, Role: role, YAML: in.YAML, Revision: rev + 1})
	options, session, err := s.wa.BeginLogin(u, webauthn.WithChallenge(ProfileChallenge(data)), webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		fail(w, http.StatusBadRequest, "you have no passkey registered: "+err.Error())
		return
	}
	id := s.cer.put(&ceremony{session: *session, purpose: "profile:" + role, userID: u.ID, nonce: data})
	writeJSON(w, map[string]any{"ceremony": id, "options": options, "revision": rev + 1})
}

func (s *Server) consoleProfileFinish(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	role := r.PathValue("role")
	cer, ok := s.cer.take(r.URL.Query().Get("ceremony"), "profile:"+role)
	if !ok || cer.userID != u.ID {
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
	var f SignedProfileForm
	_ = json.Unmarshal(cer.nonce, &f)
	if cur, _ := s.store.teamProfile(r.Context(), role); (cur == nil && f.Revision != 1) || (cur != nil && f.Revision != cur.Revision+1) {
		fail(w, http.StatusConflict, "the profile changed while you were signing; try again")
		return
	}
	assertion, _ := json.Marshal(a)
	if _, err := s.store.db.ExecContext(r.Context(), `INSERT INTO team_profiles (role,yaml,revision,signed,signer,assertion,updated) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(role) DO UPDATE SET yaml=excluded.yaml, revision=excluded.revision, signed=excluded.signed, signer=excluded.signer,
		assertion=excluded.assertion, updated=excluded.updated`, role, f.YAML, f.Revision, string(cer.nonce), u.Name, string(assertion), s.store.now().Unix()); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("profile published", "role", role, "revision", f.Revision, "signed_by", u.Name)
	writeJSON(w, map[string]any{"role": role, "revision": f.Revision})
}

// deviceProfile is GET /device/v1/profile: the company profile for the
// device owner's role, or 204 when the role uses the built-in one.
func (s *Server) deviceProfile(w http.ResponseWriter, r *http.Request) {
	d := deviceOf(r)
	u, err := s.store.User(r.Context(), d.UserID)
	if err != nil {
		fail(w, http.StatusNotFound, "unknown device owner")
		return
	}
	p, err := s.store.teamProfile(r.Context(), u.Role)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, p)
}
