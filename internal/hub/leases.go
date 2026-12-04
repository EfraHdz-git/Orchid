package hub

import (
	"errors"
	"net/http"
	"slices"
	"time"
)

// Credential leases (phase 7): a device never keeps a company tool's
// credential. The catalog says a server needs one; the daemon asks for a
// lease when an agent session uses the server, and the lease expires after
// leaseTTL, after which the daemon forgets the credential and asks again.
// Every lease is recorded (device, person, server, agent session). A
// stopped machine, an offboarded person or a role that lost the tool gets
// no new lease, so access ends within leaseTTL without reaching into the
// device. The upstream secret itself stays long-lived (rotating it is the
// provider's job); what is short-lived is the device's hold on it.

const leaseSchema = `CREATE TABLE IF NOT EXISTS credential_leases (device_id TEXT NOT NULL, user_id TEXT NOT NULL, server TEXT NOT NULL,
  session TEXT NOT NULL DEFAULT '', issued INTEGER NOT NULL, expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS credential_leases_issued ON credential_leases (issued);`

// leaseTTL is how long a device may hold a company credential.
const leaseTTL = 15 * time.Minute

// Lease is a company credential lent to a device.
type Lease struct {
	Headers map[string]string `json:"headers"`
	Expires time.Time         `json:"expires"`
}

// LeaseRow is one issued lease, for the console.
type LeaseRow struct {
	Device  string    `json:"device"`
	Person  string    `json:"person"`
	Server  string    `json:"server"`
	Session string    `json:"session"`
	Issued  time.Time `json:"issued"`
	Expires time.Time `json:"expires"`
}

// deviceLease lends a server's credential to the device for leaseTTL.
func (s *Server) deviceLease(w http.ResponseWriter, r *http.Request) {
	d := deviceOf(r)
	ctx := r.Context()
	var in struct{ Server, Session string }
	if decode(r, &in) != nil || in.Server == "" || len(in.Session) > 200 {
		fail(w, http.StatusBadRequest, "server required")
		return
	}
	if c := s.store.controls(ctx, d.ID); c.StopAll != nil || c.Device != nil {
		fail(w, http.StatusForbidden, "agents on this machine are stopped: no credentials are lent")
		return
	}
	owner, err := s.store.User(ctx, d.UserID)
	if err != nil {
		fail(w, http.StatusForbidden, "device owner not found")
		return
	}
	c, sealed, err := s.store.CatalogServerByName(ctx, in.Server)
	if err != nil || c.Status != CatalogActive || len(c.ToolsFor(owner.Role)) == 0 {
		fail(w, http.StatusForbidden, "you do not have this server")
		return
	}
	headers, err := s.authHeaders(ctx, c, sealed, owner)
	switch {
	case errors.Is(err, errNeedsCredential):
		fail(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "credential unavailable")
		return
	}
	now := s.store.now()
	l := Lease{Headers: headers, Expires: now.Add(leaseTTL)}
	_, _ = s.store.db.ExecContext(ctx, `INSERT INTO credential_leases (device_id,user_id,server,session,issued,expires) VALUES (?,?,?,?,?,?)`,
		d.ID, owner.ID, c.Name, in.Session, now.Unix(), l.Expires.Unix())
	writeJSON(w, l)
}

// consoleLeases lists the latest leases (admins and the security group).
func (s *Server) consoleLeases(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if u.Role != "admin" && !slices.Contains(u.Groups, "security") {
		fail(w, http.StatusForbidden, "credential leases are for admins and the security group")
		return
	}
	ctx := r.Context()
	people, devices := s.nameMaps(ctx) // before the query: one database connection
	rows, err := s.store.db.QueryContext(ctx, `SELECT device_id, user_id, server, session, issued, expires FROM credential_leases ORDER BY issued DESC LIMIT 100`)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = rows.Close() }()
	out := []LeaseRow{}
	for rows.Next() {
		var l LeaseRow
		var dev, user string
		var issued, expires int64
		if rows.Scan(&dev, &user, &l.Server, &l.Session, &issued, &expires) != nil {
			continue
		}
		l.Device, l.Person = devices[dev], people[user]
		l.Issued, l.Expires = time.Unix(issued, 0), time.Unix(expires, 0)
		out = append(out, l)
	}
	writeJSON(w, out)
}
