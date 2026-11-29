package audit

import (
	"context"
	"crypto/ed25519"
)

// Head is an audit entry without its content: enough for a remote party
// (the hub) to verify the chain and the signatures, while the commands
// themselves never leave the machine. Hash commits to the content.
type Head struct {
	Seq      int64  `json:"seq"`
	Time     string `json:"time"`
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
	Sig      string `json:"sig"`
}

// HeadsAfter returns up to limit heads with seq > after, oldest first.
func (s *Store) HeadsAfter(ctx context.Context, after int64, limit int) ([]Head, error) {
	rs, err := s.db.QueryContext(ctx, `SELECT seq, time, prev_hash, hash, sig FROM audit WHERE seq > ? ORDER BY seq LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	var out []Head
	for rs.Next() {
		var h Head
		if err := rs.Scan(&h.Seq, &h.Time, &h.PrevHash, &h.Hash, &h.Sig); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rs.Err()
}

// PublicKey is the device key that signs entries (nil for a read-only store).
func (s *Store) PublicKey() ed25519.PublicKey {
	if s.key == nil {
		return nil
	}
	return s.key.Public().(ed25519.PublicKey)
}
