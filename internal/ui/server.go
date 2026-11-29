// Package ui serves Owlid's local web UI: overview, approvals, activity,
// sessions and a policy tester. It binds to loopback only, rejects foreign
// Host and Origin headers (DNS rebinding, cross-site requests) and requires a
// random session token that exists only in the daemon's memory and reaches
// the browser through `owlid ui` in a URL fragment.
//
// Limit, stated plainly: a process running as the same user with arbitrary
// code execution could reach the daemon as the user can. Local surfaces are
// as strong as the gate on agents' code execution, which is Owlid's job; an
// approval credential the agent never holds (passkeys) arrives with the hub.
package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

// DefaultPort is the loopback port when config.yaml does not set ui_port.
const DefaultPort = 7781

//go:embed web
var webFS embed.FS

// Backend is what the UI needs from the daemon.
type Backend interface {
	Status() *ipc.Status
	OpenApprovals() []approval.Request
	Resolve(id string, approved bool, by string, surface event.Surface) error
	SetMode(config.Mode) error
	DismissSignal(id string) bool
	User() string
}

// Server is the local web UI.
type Server struct {
	backend  Backend
	store    *audit.Store
	stateDir string
	token    string
	port     int
	log      *slog.Logger
}

// New prepares a server on 127.0.0.1:port with a fresh session token.
func New(b Backend, store *audit.Store, stateDir string, port int, log *slog.Logger) (*Server, error) {
	tok := make([]byte, 24)
	if _, err := rand.Read(tok); err != nil {
		return nil, err
	}
	return &Server{backend: b, store: store, stateDir: stateDir, token: hex.EncodeToString(tok), port: port, log: log}, nil
}

// URL is the address `owlid ui` opens; the token travels in the fragment,
// which browsers never send to servers or put in logs.
func (s *Server) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/#token=%s", s.port, s.token)
}

// Serve listens until ctx ends.
func (s *Server) Serve(ctx context.Context) error {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Handler is the full HTTP handler (exported for tests).
func (s *Server) Handler() http.Handler {
	static, _ := fs.Sub(webFS, "web")
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(static)))
	api := http.NewServeMux()
	api.HandleFunc("GET /api/status", s.status)
	api.HandleFunc("GET /api/approvals", s.approvals)
	api.HandleFunc("POST /api/approvals/{id}/{action}", s.resolve)
	api.HandleFunc("POST /api/mode", s.mode)
	api.HandleFunc("POST /api/attention/dismiss", s.dismiss)
	api.HandleFunc("GET /api/approvals/{id}/walkup", s.walkup)
	api.HandleFunc("GET /api/audit", s.auditRows)
	api.HandleFunc("GET /api/audit/verify", s.verify)
	api.HandleFunc("GET /api/sessions", s.sessions)
	api.HandleFunc("POST /api/policy/test", s.policyTest)
	mux.Handle("/api/", s.guard(api))
	return s.sameHost(securityHeaders(mux))
}

// sameHost rejects requests whose Host is not this loopback address
// (DNS rebinding) and whose Origin, when present, is foreign.
func (s *Server) sameHost(next http.Handler) http.Handler {
	allowed := map[string]bool{fmt.Sprintf("127.0.0.1:%d", s.port): true, fmt.Sprintf("localhost:%d", s.port): true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Host] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && !allowed[strings.TrimPrefix(o, "http://")] {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// guard requires the session token on every API call.
func (s *Server) guard(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			fail(w, http.StatusUnauthorized, "This page's session has expired or is missing. Open the UI again from a terminal with: owlid ui")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
