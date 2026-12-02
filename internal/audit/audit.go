// Package audit is Owlid's local, tamper-evident decision log.
//
// Each entry's hash covers the previous entry's hash and the entry body, and
// is signed with the device's Ed25519 key. Editing, deleting or reordering an
// entry breaks the chain, and Verify reports where.
package audit

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver

	"github.com/EfraHdz-git/owlid/internal/event"
)

// Entry is one recorded decision. The ToolCall never contains class A data.
type Entry struct {
	Time     time.Time      `json:"time"`
	ToolCall event.ToolCall `json:"tool_call"`
	Decision event.Decision `json:"decision"`
}

// Row is an entry as stored, with its chain fields.
type Row struct {
	Seq      int64
	Body     string
	PrevHash string
	Hash     string
	Sig      string
}

const genesis = "0000000000000000000000000000000000000000000000000000000000000000"

const schema = `
CREATE TABLE IF NOT EXISTS audit (
  seq       INTEGER PRIMARY KEY AUTOINCREMENT,
  time      TEXT NOT NULL,
  body      TEXT NOT NULL,
  prev_hash TEXT NOT NULL,
  hash      TEXT NOT NULL,
  sig       TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`

// Store appends to and reads from an audit database.
type Store struct {
	db   *sql.DB
	key  ed25519.PrivateKey
	mu   sync.Mutex
	last string
}

// Open opens (creating if needed) the database at path. key may be nil for
// read-only use (Verify, Tail).
func Open(path string, key ed25519.PrivateKey) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, key: key, last: genesis}
	if err := s.init(key); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) init(key ed25519.PrivateKey) error {
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	if key != nil {
		pub := hex.EncodeToString(key.Public().(ed25519.PublicKey))
		var stored string
		err := s.db.QueryRow(`SELECT value FROM meta WHERE key='public_key'`).Scan(&stored)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := s.db.Exec(`INSERT INTO meta(key, value) VALUES('public_key', ?)`, pub); err != nil {
				return err
			}
		case err != nil:
			return err
		case stored != pub:
			return errors.New("audit database was signed by a different device key")
		}
	}
	err := s.db.QueryRow(`SELECT hash FROM audit ORDER BY seq DESC LIMIT 1`).Scan(&s.last)
	if errors.Is(err, sql.ErrNoRows) {
		s.last = genesis
		return nil
	}
	return err
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Append records a decision and returns its sequence number.
func (s *Store) Append(ctx context.Context, e Entry) (int64, error) {
	if s.key == nil {
		return 0, errors.New("audit store opened without a signing key")
	}
	e.ToolCall = e.ToolCall.Shareable() // class A data never enters the log
	body, err := json.Marshal(e)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	hash := chainHash(s.last, body)
	sig := hex.EncodeToString(ed25519.Sign(s.key, mustHex(hash)))
	res, err := s.db.ExecContext(ctx, `INSERT INTO audit(time, body, prev_hash, hash, sig) VALUES(?,?,?,?,?)`,
		e.Time.UTC().Format(time.RFC3339Nano), string(body), s.last, hash, sig)
	if err != nil {
		return 0, err
	}
	s.last = hash
	return res.LastInsertId()
}

// Verify checks every entry's chain link, hash and signature, returning the
// number of entries checked.
func (s *Store) Verify(ctx context.Context) (int, error) {
	var pubHex string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='public_key'`).Scan(&pubHex); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit`).Scan(&n); err != nil {
			return 0, err
		}
		if n > 0 {
			return 0, fmt.Errorf("the log has %d entries but its public key was removed", n)
		}
		return 0, nil // genuinely empty log
	}
	pub, err := hex.DecodeString(pubHex)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return 0, errors.New("stored public key is malformed")
	}
	rows, err := s.Rows(ctx, 0)
	if err != nil {
		return 0, err
	}
	prev := genesis
	for i, r := range rows {
		switch {
		case r.PrevHash != prev:
			return i, fmt.Errorf("entry %d: chain broken (an earlier entry was removed or reordered)", r.Seq)
		case chainHash(prev, []byte(r.Body)) != r.Hash:
			return i, fmt.Errorf("entry %d: content does not match its hash (edited)", r.Seq)
		}
		sig, err := hex.DecodeString(r.Sig)
		if err != nil || !ed25519.Verify(pub, mustHex(r.Hash), sig) {
			return i, fmt.Errorf("entry %d: signature invalid", r.Seq)
		}
		prev = r.Hash
	}
	return len(rows), nil
}

// Rows returns stored rows in order. limit > 0 returns only the last limit rows.
func (s *Store) Rows(ctx context.Context, limit int) ([]Row, error) {
	q := `SELECT seq, body, prev_hash, hash, sig FROM audit ORDER BY seq`
	if limit > 0 {
		q = fmt.Sprintf(`SELECT * FROM (SELECT seq, body, prev_hash, hash, sig FROM audit ORDER BY seq DESC LIMIT %d) ORDER BY seq`, limit)
	}
	rs, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	var out []Row
	for rs.Next() {
		var r Row
		if err := rs.Scan(&r.Seq, &r.Body, &r.PrevHash, &r.Hash, &r.Sig); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rs.Err()
}

func chainHash(prev string, body []byte) string {
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write([]byte{'\n'})
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

func mustHex(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}

// LoadOrCreateKey reads the device key at path, generating and saving a new
// one (owner-only permissions) if none exists.
func LoadOrCreateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		seed, err := hex.DecodeString(strings.TrimSpace(string(data)))
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("device key %s is malformed", path)
		}
		return ed25519.NewKeyFromSeed(seed), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, werr := f.WriteString(hex.EncodeToString(priv.Seed()) + "\n")
	if cerr := f.Close(); werr == nil {
		werr = cerr // a failed close can mean the key never reached disk
	}
	if werr != nil {
		_ = os.Remove(path)
		return nil, werr
	}
	return priv, nil
}

// Since returns the entries recorded at or after from, oldest first.
func (s *Store) Since(ctx context.Context, from time.Time) ([]Entry, error) {
	rs, err := s.db.QueryContext(ctx, `SELECT body FROM audit WHERE time >= ? ORDER BY seq`, from.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	var out []Entry
	for rs.Next() {
		var body string
		if err := rs.Scan(&body); err != nil {
			return nil, err
		}
		var e Entry
		if json.Unmarshal([]byte(body), &e) == nil {
			out = append(out, e)
		}
	}
	return out, rs.Err()
}
