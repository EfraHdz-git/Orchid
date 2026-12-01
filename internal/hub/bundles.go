package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"
)

// Context bundles (slice 4d): company knowledge for agents. Rules
// (conventions, guardrails) and skills (reusable instructions), owned by
// admins like the tool catalog; anyone may suggest one. Devices write them
// into each agent's own files (see internal/bundles).

const bundlesSchema = `CREATE TABLE IF NOT EXISTS bundles (name TEXT PRIMARY KEY, data TEXT NOT NULL, updated INTEGER NOT NULL);`

// Bundle kinds and classifications.
const (
	KindRules = "rules"
	KindSkill = "skill"
)

var classifications = []string{"public", "internal", "confidential"}

// Bundle is one piece of company context.
type Bundle struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"` // one line: when an agent should use it (skills)
	Kind        string `json:"kind"`
	Content     string `json:"content"` // Markdown
	// MinRole is the lowest role that receives it (junior: everyone).
	MinRole        string `json:"min_role"`
	Classification string `json:"classification"`
	// Agents limits which agents receive it (empty: all); for confidential
	// context kept away from some model providers.
	Agents      []string  `json:"agents,omitempty"`
	Status      string    `json:"status"`
	Revision    int       `json:"revision"`
	SubmittedBy string    `json:"submitted_by"`
	Reason      string    `json:"reason,omitempty"`
	DecidedBy   string    `json:"decided_by,omitempty"`
	Note        string    `json:"note,omitempty"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`
	// Signed is the admin-signed form of the published revision.
	Signed    json.RawMessage `json:"signed,omitempty"`
	Signer    string          `json:"signer,omitempty"`
	Assertion *Assertion      `json:"assertion,omitempty"`
}

// For reports whether a role receives the bundle.
func (b *Bundle) For(role string) bool {
	min := slices.Index(Roles, b.MinRole)
	return b.Status == CatalogActive && (min <= 0 || slices.Index(Roles, role) >= min)
}

// SaveBundle stores a bundle and bumps the context version.
func (s *Store) SaveBundle(ctx context.Context, b *Bundle) error {
	b.Updated = s.now().UTC().Truncate(time.Second)
	data, _ := json.Marshal(b)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO bundles (name,data,updated) VALUES (?,?,?)
		ON CONFLICT(name) DO UPDATE SET data=excluded.data, updated=excluded.updated`, b.Name, string(data), b.Updated.Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key,value) VALUES ('context_version','1')
		ON CONFLICT(key) DO UPDATE SET value=CAST(value AS INTEGER)+1`); err != nil {
		return err
	}
	return tx.Commit()
}

// ContextVersion increases with every bundle change; devices poll it.
func (s *Store) ContextVersion(ctx context.Context) int {
	var v string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='context_version'`).Scan(&v)
	n, _ := strconv.Atoi(v)
	return n
}

// BundleByName loads one bundle.
func (s *Store) BundleByName(ctx context.Context, name string) (*Bundle, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM bundles WHERE name=?`, name).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var b Bundle
	return &b, json.Unmarshal([]byte(data), &b)
}

// Bundles lists every bundle, newest first.
func (s *Store) Bundles(ctx context.Context) ([]*Bundle, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM bundles ORDER BY updated DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*Bundle
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var b Bundle
		if json.Unmarshal([]byte(data), &b) == nil {
			out = append(out, &b)
		}
	}
	return out, rows.Err()
}
