package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	cookieName  = "__Host-owlid"
	sessionTTL  = 12 * time.Hour
	ceremonyTTL = 5 * time.Minute
)

// ceremony is one in-flight WebAuthn exchange (begin -> finish).
type ceremony struct {
	session webauthn.SessionData
	purpose string // "register:<invite>", "login", "decide:<request>:<action>"
	userID  string
	nonce   []byte
	expires time.Time
}

type ceremonies struct {
	mu sync.Mutex
	m  map[string]*ceremony
}

func newCeremonies() *ceremonies { return &ceremonies{m: map[string]*ceremony{}} }

func (c *ceremonies) put(cer *ceremony) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	cer.expires = time.Now().Add(ceremonyTTL)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.m {
		if time.Now().After(v.expires) {
			delete(c.m, k)
		}
	}
	c.m[id] = cer
	return id
}

// take returns and removes a ceremony: each one finishes at most once.
func (c *ceremonies) take(id, purpose string) (*ceremony, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cer, ok := c.m[id]
	delete(c.m, id)
	if !ok || time.Now().After(cer.expires) || cer.purpose != purpose {
		return nil, false
	}
	return cer, true
}

// currentUser resolves the session cookie.
func (s *Server) currentUser(r *http.Request) (*User, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, ErrNotFound
	}
	return s.store.SessionUser(r.Context(), c.Value)
}

func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	u, err := s.currentUser(r)
	if err != nil {
		fail(w, http.StatusUnauthorized, "sign in with your passkey")
		return nil, false
	}
	return u, true
}

func (s *Server) startSession(ctx context.Context, w http.ResponseWriter, u *User) error {
	tok, err := s.store.NewSession(ctx, u.ID, sessionTTL)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", HttpOnly: true, Secure: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds())})
	return nil
}

func (s *Server) registerBegin(w http.ResponseWriter, r *http.Request) {
	if !s.limit.allow("reg:"+clientIP(r), 20) {
		fail(w, http.StatusTooManyRequests, "too many attempts; wait a minute")
		return
	}
	var body struct {
		Invite string `json:"invite"`
	}
	if decode(r, &body) != nil {
		fail(w, http.StatusBadRequest, "invite is required")
		return
	}
	u, err := s.store.InviteUser(r.Context(), body.Invite)
	if err != nil {
		fail(w, http.StatusNotFound, "this invite link is invalid or has expired; ask an admin for a new one")
		return
	}
	creation, session, err := s.wa.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}),
		webauthn.WithExclusions(webauthn.Credentials(u.WebAuthnCredentials()).CredentialDescriptors()))
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := s.cer.put(&ceremony{session: *session, purpose: "register:" + body.Invite, userID: u.ID})
	writeJSON(w, map[string]any{"ceremony": id, "options": creation, "user": u.Display})
}

func (s *Server) registerFinish(w http.ResponseWriter, r *http.Request) {
	invite := r.URL.Query().Get("invite")
	cer, ok := s.cer.take(r.URL.Query().Get("ceremony"), "register:"+invite)
	if !ok {
		fail(w, http.StatusBadRequest, "this registration expired; reload the page and try again")
		return
	}
	u, err := s.store.User(r.Context(), cer.userID)
	if err != nil {
		fail(w, http.StatusNotFound, "unknown person")
		return
	}
	cred, err := s.wa.FinishRegistration(u, cer.session, r)
	if err != nil {
		fail(w, http.StatusBadRequest, "the passkey could not be verified: "+err.Error())
		return
	}
	if err := s.store.SaveCredential(r.Context(), u.ID, cred); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.store.ConsumeInvite(r.Context(), invite)
	if err := s.startSession(r.Context(), w, u); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("passkey registered", "user", u.Name)
	writeJSON(w, map[string]string{"user": u.Display})
}

func (s *Server) loginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.limit.allow("login:"+clientIP(r), 30) {
		fail(w, http.StatusTooManyRequests, "too many attempts; wait a minute")
		return
	}
	assertion, session, err := s.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := s.cer.put(&ceremony{session: *session, purpose: "login"})
	writeJSON(w, map[string]any{"ceremony": id, "options": assertion})
}

func (s *Server) loginFinish(w http.ResponseWriter, r *http.Request) {
	cer, ok := s.cer.take(r.URL.Query().Get("ceremony"), "login")
	if !ok {
		fail(w, http.StatusBadRequest, "this sign-in expired; try again")
		return
	}
	var found *User
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		u, err := s.store.UserByHandle(r.Context(), userHandle)
		found = u
		return u, err
	}
	_, cred, err := s.wa.FinishPasskeyLogin(handler, cer.session, r)
	if err != nil || found == nil {
		fail(w, http.StatusUnauthorized, "that passkey is not registered here")
		return
	}
	_ = s.store.SaveCredential(r.Context(), found.ID, cred) // sign count
	if err := s.startSession(r.Context(), w, found); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"user": found.Display})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		_ = s.store.EndSession(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, map[string]any{"name": u.Name, "display": u.Display, "role": u.Role, "groups": u.Groups})
}

// verifyDecision checks a fresh passkey assertion for a decision; it must
// come from the signed-in person's own credential.
func (s *Server) verifyDecision(r *http.Request, u *User, cer *ceremony) error {
	cred, err := s.wa.FinishLogin(u, cer.session, r)
	if err != nil {
		return errors.New("the passkey could not be verified: " + strings.TrimSpace(err.Error()))
	}
	return s.store.SaveCredential(r.Context(), u.ID, cred)
}
