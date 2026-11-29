package hub

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// People management for the console (admins only). Changing people or
// roles marks the team roster "changes pending": devices keep trusting the
// last roster an admin signed until an admin signs the new one.

// consoleInviteTTL is how long a console-issued passkey invite works.
const consoleInviteTTL = 72 * time.Hour

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// SetRole changes a person's role.
func (s *Store) SetRole(ctx context.Context, userID, role string) error {
	if !slices.Contains(Roles, role) {
		return errors.New("unknown role")
	}
	_, err := s.db.ExecContext(ctx, `UPDATE users SET role=? WHERE id=?`, role, userID)
	return err
}

func maskPhone(p string) string {
	if len(p) <= 4 {
		return p
	}
	return strings.Repeat("•", len(p)-4) + p[len(p)-4:]
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (*User, bool) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return nil, false
	}
	if u.Role != "admin" {
		fail(w, http.StatusForbidden, "only an admin can manage people")
		return nil, false
	}
	return u, true
}

func (s *Server) consolePeople(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	us, err := s.store.Users(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	type person struct {
		Name     string    `json:"name"`
		Display  string    `json:"display"`
		Role     string    `json:"role"`
		Groups   []string  `json:"groups"`
		Phone    string    `json:"phone"`
		Passkeys int       `json:"passkeys"`
		Created  time.Time `json:"created"`
	}
	out := []person{}
	for _, u := range us {
		out = append(out, person{u.Name, u.Display, u.Role, u.Groups, maskPhone(u.Phone), len(u.WebAuthnCredentials()), u.Created})
	}
	writeJSON(w, out)
}

func (s *Server) consoleAddPerson(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Name, Display, Role, Phone string
		Groups                     []string
	}
	if decode(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	in.Phone = strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(in.Phone), " ", ""), "+")
	switch {
	case !validName.MatchString(in.Name):
		fail(w, http.StatusBadRequest, "name: 2 to 32 lowercase letters, digits, dot, dash or underscore")
		return
	case !slices.Contains(Roles, in.Role):
		fail(w, http.StatusBadRequest, "role must be one of "+strings.Join(Roles, ", "))
		return
	case in.Phone != "" && !regexp.MustCompile(`^\d{8,15}$`).MatchString(in.Phone):
		fail(w, http.StatusBadRequest, "phone: digits with country code, e.g. 5215512345678")
		return
	}
	if _, err := s.store.UserByName(r.Context(), in.Name); err == nil {
		fail(w, http.StatusConflict, "that name is taken")
		return
	}
	u, tok, err := s.store.AddUser(r.Context(), in.Name, strings.TrimSpace(in.Display), in.Role, in.Phone, in.Groups, consoleInviteTTL)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.log.Info("person added", "user", u.Name, "role", u.Role, "by", admin.Name)
	writeJSON(w, map[string]string{"name": u.Name, "invite": s.cfg.URL + "/invite/" + tok})
}

func (s *Server) consoleSetRole(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct{ Role string }
	if decode(r, &in) != nil || !slices.Contains(Roles, in.Role) {
		fail(w, http.StatusBadRequest, "role must be one of "+strings.Join(Roles, ", "))
		return
	}
	u, err := s.store.UserByName(r.Context(), r.PathValue("name"))
	if err != nil {
		fail(w, http.StatusNotFound, "no such person")
		return
	}
	if u.ID == admin.ID {
		fail(w, http.StatusBadRequest, "ask another admin to change your own role")
		return
	}
	if u.Role == "admin" && in.Role != "admin" {
		us, _ := s.store.Users(r.Context())
		admins := 0
		for _, x := range us {
			if x.Role == "admin" {
				admins++
			}
		}
		if admins <= 1 {
			fail(w, http.StatusBadRequest, "the team needs at least one admin")
			return
		}
	}
	if err := s.store.SetRole(r.Context(), u.ID, in.Role); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("role changed", "user", u.Name, "from", u.Role, "to", in.Role, "by", admin.Name)
	writeJSON(w, map[string]string{"name": u.Name, "role": in.Role})
}

func (s *Server) consoleInvite(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	u, err := s.store.UserByName(r.Context(), r.PathValue("name"))
	if err != nil {
		fail(w, http.StatusNotFound, "no such person")
		return
	}
	tok, err := s.store.Invite(r.Context(), u.ID, consoleInviteTTL)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("invite issued", "user", u.Name, "by", admin.Name)
	writeJSON(w, map[string]string{"invite": s.cfg.URL + "/invite/" + tok})
}
