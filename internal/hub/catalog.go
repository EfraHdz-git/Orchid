package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"sort"
	"strconv"
	"time"
)

// The company MCP catalog (slice 4c). Admins own it: they add servers,
// review the tools each one offers, and decide which roles get which tools.
// Anyone may submit a server; it stays pending until an admin approves it.
// Devices pull the part of the catalog their owner may use, with
// credentials, and the gateway exposes it to every agent.

const catalogSchema = `
CREATE TABLE IF NOT EXISTS catalog (name TEXT PRIMARY KEY, data TEXT NOT NULL, secret TEXT NOT NULL DEFAULT '', updated INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS catalog_creds (user_id TEXT NOT NULL, server TEXT NOT NULL, secret TEXT NOT NULL, updated INTEGER NOT NULL,
  PRIMARY KEY (user_id, server));`

// Catalog statuses.
const (
	CatalogPending  = "pending"
	CatalogActive   = "active"
	CatalogRejected = "rejected"
	CatalogRemoved  = "removed"
)

// Auth modes for a catalog server.
const (
	AuthNone     = "none"
	AuthShared   = "shared"   // one company secret, held by the hub
	AuthPersonal = "personal" // each person's own token, held by the hub
)

// CatalogServer is one company MCP server.
type CatalogServer struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	URL         string   `json:"url,omitempty"`
	Command     string   `json:"command,omitempty"`
	Args        []string `json:"args,omitempty"`
	Auth        string   `json:"auth"`
	AuthHeader  string   `json:"auth_header,omitempty"` // default Authorization
	AuthPrefix  string   `json:"auth_prefix,omitempty"` // default "Bearer "
	// Access maps a role to the tool globs it gets; a role also gets what
	// lower roles get (junior < senior < staff < admin).
	Access map[string][]string `json:"access"`
	// Tools are the approved definitions; empty for command servers the hub
	// cannot start (devices then pin them on first use).
	Tools []CatalogTool `json:"tools"`
	// Discovered is what the server offered at the last discovery; approval
	// copies the chosen definitions from here, so what was reviewed is what
	// is approved.
	Discovered  []CatalogTool `json:"discovered,omitempty"`
	Status      string        `json:"status"`
	SubmittedBy string        `json:"submitted_by"`
	Reason      string        `json:"reason,omitempty"` // why the submitter wants it
	DecidedBy   string        `json:"decided_by,omitempty"`
	Note        string        `json:"note,omitempty"` // the admin's note on approve or reject
	// Examples show people how to use the server: a prompt and what it returns.
	Examples  []CatalogExample `json:"examples,omitempty"`
	Created   time.Time        `json:"created"`
	Updated   time.Time        `json:"updated"`
	HasSecret bool             `json:"has_secret"`
}

// CatalogTool is an approved tool definition.
type CatalogTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hash        string `json:"hash"`
	Suspicious  string `json:"suspicious,omitempty"`
	Input       any    `json:"input,omitempty"` // the input schema, for the docs page
}

// CatalogExample is one documented use: a prompt and what it returns.
type CatalogExample struct {
	Prompt string `json:"prompt"`
	Result string `json:"result,omitempty"`
}

// ToolsFor returns the tool globs a role may use on s.
func (c *CatalogServer) ToolsFor(role string) []string {
	rank := slices.Index(Roles, role)
	var out []string
	for r, globs := range c.Access {
		if i := slices.Index(Roles, r); i >= 0 && i <= rank {
			out = append(out, globs...)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// Allows reports whether a role may use tool on s.
func (c *CatalogServer) Allows(role, tool string) bool {
	for _, g := range c.ToolsFor(role) {
		if ok, _ := path.Match(g, tool); ok {
			return true
		}
	}
	return false
}

// SaveCatalog stores a server (the secret column is kept unless secret is
// non-nil) and bumps the catalog version.
func (s *Store) SaveCatalog(ctx context.Context, c *CatalogServer, secret *string) error {
	c.Updated = s.now().UTC().Truncate(time.Second)
	data, _ := json.Marshal(c)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if secret != nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog (name,data,secret,updated) VALUES (?,?,?,?)
			ON CONFLICT(name) DO UPDATE SET data=excluded.data, secret=excluded.secret, updated=excluded.updated`, c.Name, string(data), *secret, c.Updated.Unix())
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog (name,data,updated) VALUES (?,?,?)
			ON CONFLICT(name) DO UPDATE SET data=excluded.data, updated=excluded.updated`, c.Name, string(data), c.Updated.Unix())
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key,value) VALUES ('catalog_version','1')
		ON CONFLICT(key) DO UPDATE SET value=CAST(value AS INTEGER)+1`); err != nil {
		return err
	}
	return tx.Commit()
}

// CatalogVersion increases with every change; devices poll it.
func (s *Store) CatalogVersion(ctx context.Context) int {
	var v string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='catalog_version'`).Scan(&v)
	n, _ := strconv.Atoi(v)
	return n
}

// CatalogServerByName loads one server and its sealed shared secret.
func (s *Store) CatalogServerByName(ctx context.Context, name string) (*CatalogServer, string, error) {
	var data, secret string
	err := s.db.QueryRowContext(ctx, `SELECT data, secret FROM catalog WHERE name=?`, name).Scan(&data, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	var c CatalogServer
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return nil, "", err
	}
	c.HasSecret = secret != ""
	return &c, secret, nil
}

// Catalog lists every server, newest first.
func (s *Store) Catalog(ctx context.Context) ([]*CatalogServer, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data, secret FROM catalog ORDER BY updated DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*CatalogServer
	for rows.Next() {
		var data, secret string
		if rows.Scan(&data, &secret) != nil {
			continue
		}
		var c CatalogServer
		if json.Unmarshal([]byte(data), &c) == nil {
			c.HasSecret = secret != ""
			out = append(out, &c)
		}
	}
	return out, rows.Err()
}

// SetCredential stores (or, with sealed "", removes) a person's own token
// for a catalog server.
func (s *Store) SetCredential(ctx context.Context, userID, server, sealed string) error {
	if sealed == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM catalog_creds WHERE user_id=? AND server=?`, userID, server)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO catalog_creds (user_id,server,secret,updated) VALUES (?,?,?,?)
		ON CONFLICT(user_id,server) DO UPDATE SET secret=excluded.secret, updated=excluded.updated`, userID, server, sealed, s.now().Unix())
	return err
}

// Credential returns a person's sealed token for a server ("" if none).
func (s *Store) Credential(ctx context.Context, userID, server string) string {
	var sealed string
	_ = s.db.QueryRowContext(ctx, `SELECT secret FROM catalog_creds WHERE user_id=? AND server=?`, userID, server).Scan(&sealed)
	return sealed
}
