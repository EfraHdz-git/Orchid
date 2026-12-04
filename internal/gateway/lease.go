package gateway

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Leased credentials (phase 7): for a leased company server the daemon
// holds no credential until a call needs one. It borrows it from the hub
// for the agent session making the call, keeps it until the lease expires
// (minutes), then forgets it; the next call borrows again. A stopped
// machine or a person who lost the tool gets no new lease.

type sessionKey struct{}

// WithSession tags ctx with the agent session a company call is made for,
// so the lease records it.
func WithSession(ctx context.Context, session string) context.Context {
	return context.WithValue(ctx, sessionKey{}, session)
}

func sessionOf(ctx context.Context) string {
	if s, _ := ctx.Value(sessionKey{}).(string); s != "" {
		return s
	}
	return "daemon" // connecting and refreshing the tool list
}

type lease struct {
	mu      sync.Mutex
	headers map[string]string
	expires time.Time
	timer   *time.Timer
}

// leaseMargin renews a lease this long before it expires, so a call never
// starts with a credential about to lapse.
const leaseMargin = 30 * time.Second

func (c *Company) leaseFor(ctx context.Context, up *companyUp) (map[string]string, error) {
	l := &up.lease
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.headers != nil && time.Until(l.expires) > leaseMargin {
		return l.headers, nil
	}
	l.headers = nil
	if c.Lease == nil {
		return nil, errors.New("this server's credential comes from the hub, which is not connected")
	}
	h, exp, err := c.Lease(ctx, up.def.Name, sessionOf(ctx))
	if err != nil {
		return nil, err
	}
	l.headers, l.expires = h, exp
	if l.timer != nil {
		l.timer.Stop()
	}
	l.timer = time.AfterFunc(time.Until(exp), func() { // forget it when it expires, used or not
		l.mu.Lock()
		if !l.expires.After(time.Now()) {
			l.headers = nil
		}
		l.mu.Unlock()
	})
	return h, nil
}

// held reports whether the daemon holds a credential for the server now.
func (up *companyUp) heldCredential() bool {
	up.lease.mu.Lock()
	defer up.lease.mu.Unlock()
	return up.lease.headers != nil
}

type leaseTransport struct {
	c    *Company
	up   *companyUp
	next http.RoundTripper
}

func (t leaseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	h, err := t.c.leaseFor(r.Context(), t.up)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return t.next.RoundTrip(r)
}

// HoldsCredential reports whether the daemon holds a leased credential for
// server right now (for tests and status).
func (c *Company) HoldsCredential(server string) bool {
	c.mu.Lock()
	up := c.ups[server]
	c.mu.Unlock()
	return up != nil && up.heldCredential()
}
