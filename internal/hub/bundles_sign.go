package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Signed bundles: publishing is a passkey ceremony. The hub fixes the exact
// bytes of the next revision; an admin's passkey signs BundleChallenge of
// them; devices verify the signature against their pinned, admin-signed
// team roster and write only those bytes. A compromised hub cannot change
// what agents are told.

// SignedBundleForm is what an admin signs (and devices write).
type SignedBundleForm struct {
	V              string   `json:"v"` // "owlid-bundle/v1"
	Hub            string   `json:"hub"`
	Name           string   `json:"name"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Kind           string   `json:"kind"`
	Content        string   `json:"content"`
	MinRole        string   `json:"min_role"`
	Classification string   `json:"classification"`
	Agents         []string `json:"agents"`
	Revision       int      `json:"revision"`
	Note           string   `json:"note"`
}

// BundleChallenge is the WebAuthn challenge an admin signs for a bundle.
func BundleChallenge(signed []byte) []byte {
	h := sha256.New()
	h.Write([]byte("owlid-bundle/v1\n"))
	h.Write(signed)
	return h.Sum(nil)
}

// nextForm validates an admin's edit and returns the form to sign.
func (s *Server) nextForm(b *Bundle, in Bundle) (*SignedBundleForm, error) {
	in.Agents = slices.DeleteFunc(in.Agents, func(a string) bool { return !slices.Contains(bundleAgents, a) })
	switch {
	case !slices.Contains(Roles, in.MinRole):
		return nil, errors.New("choose the lowest role that receives it")
	case !slices.Contains(classifications, in.Classification):
		return nil, errors.New("classification must be public, internal or confidential")
	case strings.TrimSpace(in.Content) == "" || len(in.Content) > maxBundle:
		return nil, errors.New("content is required (up to 64 KB of Markdown)")
	}
	f := &SignedBundleForm{V: "owlid-bundle/v1", Hub: s.cfg.URL, Name: b.Name, Title: strings.TrimSpace(in.Title),
		Description: strings.TrimSpace(in.Description), Kind: b.Kind, Content: in.Content, MinRole: in.MinRole,
		Classification: in.Classification, Agents: in.Agents, Revision: b.Revision + 1, Note: strings.TrimSpace(in.Note)}
	if f.Agents == nil {
		f.Agents = []string{}
	}
	if f.Title == "" {
		f.Title = b.Name
	}
	return f, nil
}

// consolePublishBegin starts the signing ceremony (admins).
func (s *Server) consolePublishBegin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	b, err := s.store.BundleByName(r.Context(), r.PathValue("name"))
	if err != nil {
		fail(w, http.StatusNotFound, "no such bundle")
		return
	}
	var in Bundle
	if decode(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	f, err := s.nextForm(b, in)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.Status == CatalogActive && b.Signed != nil && sameJSON([]any{b.Title, b.Description, b.Content, b.MinRole, b.Classification, b.Agents},
		[]any{f.Title, f.Description, f.Content, f.MinRole, f.Classification, f.Agents}) {
		writeJSON(w, map[string]bool{"unchanged": true}) // a double click: nothing to sign, nobody told
		return
	}
	data, _ := json.Marshal(f)
	options, session, err := s.wa.BeginLogin(u, webauthn.WithChallenge(BundleChallenge(data)),
		webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		fail(w, http.StatusBadRequest, "you have no passkey registered: "+err.Error())
		return
	}
	id := s.cer.put(&ceremony{session: *session, purpose: "bundle:" + b.Name, userID: u.ID, nonce: data})
	writeJSON(w, map[string]any{"ceremony": id, "options": options, "revision": f.Revision})
}

// consolePublishFinish verifies the passkey and publishes the signed form.
func (s *Server) consolePublishFinish(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	cer, ok := s.cer.take(r.URL.Query().Get("ceremony"), "bundle:"+name)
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
	b, err := s.store.BundleByName(r.Context(), name)
	if err != nil {
		fail(w, http.StatusNotFound, "no such bundle")
		return
	}
	var f SignedBundleForm
	_ = json.Unmarshal(cer.nonce, &f)
	if f.Revision != b.Revision+1 {
		fail(w, http.StatusConflict, "the bundle changed while you were signing; try again")
		return
	}
	first := b.Status != CatalogActive
	b.Title, b.Description, b.Content, b.MinRole, b.Classification, b.Agents = f.Title, f.Description, f.Content, f.MinRole, f.Classification, f.Agents
	b.Revision, b.Note, b.Status, b.DecidedBy = f.Revision, f.Note, CatalogActive, u.Name
	b.Signed, b.Signer, b.Assertion = cer.nonce, u.Name, &a
	if err := s.store.SaveBundle(r.Context(), b); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("bundle published", "bundle", b.Name, "revision", b.Revision, "signed_by", u.Name)
	go s.bundlePublished(context.WithoutCancel(r.Context()), b, first)
	writeJSON(w, b)
}
