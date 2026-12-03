package audit

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Signed audit export (phase 6): the device's log as JSON lines that an
// auditor verifies offline. The first line names the device's public key;
// every entry keeps its chain link, hash and signature, so any edit,
// removal or reordering inside the export is detected. A partial export
// (from a date) cannot be linked to the start of the log; compare its last
// hash with the head the device escrowed to the hub instead.

// ExportHeader is the first line of an export.
type ExportHeader struct {
	Format    string    `json:"format"` // "owlid-audit-export/v1"
	PublicKey string    `json:"public_key"`
	Exported  time.Time `json:"exported"`
	From      time.Time `json:"from,omitempty"`
}

// ExportRow is one entry as exported.
type ExportRow struct {
	Seq      int64           `json:"seq"`
	Body     json.RawMessage `json:"body"`
	PrevHash string          `json:"prev_hash"`
	Hash     string          `json:"hash"`
	Sig      string          `json:"sig"`
}

const exportFormat = "owlid-audit-export/v1"

// Export writes the entries recorded at or after from (zero: all).
func (s *Store) Export(ctx context.Context, w io.Writer, from time.Time) (int, error) {
	var pub string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='public_key'`).Scan(&pub); err != nil {
		return 0, errors.New("the log has no public key yet (no entries)")
	}
	enc := json.NewEncoder(w)
	if err := enc.Encode(ExportHeader{Format: exportFormat, PublicKey: pub, Exported: time.Now().UTC(), From: from}); err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq, body, prev_hash, hash, sig FROM audit WHERE time >= ? ORDER BY seq`, from.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		var r ExportRow
		var body string
		if err := rows.Scan(&r.Seq, &body, &r.PrevHash, &r.Hash, &r.Sig); err != nil {
			return n, err
		}
		r.Body = json.RawMessage(body)
		if err := enc.Encode(r); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

// ExportSummary describes a verified export.
type ExportSummary struct {
	PublicKey string
	Entries   int
	FirstSeq  int64
	LastSeq   int64
	LastHash  string
	Complete  bool // starts at the beginning of the log
}

// VerifyExport checks an export offline: every entry's hash, signature and
// link to the one before it. wantKey (hex), when given, must match the
// export's key (take it from the hub's Devices page).
func VerifyExport(r io.Reader, wantKey string) (ExportSummary, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var sum ExportSummary
	if !sc.Scan() {
		return sum, errors.New("empty export")
	}
	var h ExportHeader
	if err := json.Unmarshal(sc.Bytes(), &h); err != nil || h.Format != exportFormat {
		return sum, errors.New("not an Owlid audit export")
	}
	pub, err := hex.DecodeString(h.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return sum, errors.New("bad public key in the export")
	}
	if wantKey != "" && wantKey != h.PublicKey {
		return sum, errors.New("the export was signed by another device key than the one given")
	}
	sum.PublicKey = h.PublicKey
	prev := ""
	for sc.Scan() {
		var row ExportRow
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			return sum, fmt.Errorf("line %d: unreadable", sum.Entries+2)
		}
		// The stored body is compact JSON; RawMessage keeps it byte for byte.
		switch {
		case prev != "" && row.PrevHash != prev:
			return sum, fmt.Errorf("entry %d: chain broken (an entry was removed or reordered)", row.Seq)
		case chainHash(row.PrevHash, row.Body) != row.Hash:
			return sum, fmt.Errorf("entry %d: content does not match its hash (edited)", row.Seq)
		}
		sig, err := hex.DecodeString(row.Sig)
		if err != nil || !ed25519.Verify(pub, mustHex(row.Hash), sig) {
			return sum, fmt.Errorf("entry %d: signature invalid", row.Seq)
		}
		if sum.Entries == 0 {
			sum.FirstSeq, sum.Complete = row.Seq, row.PrevHash == genesis
		}
		sum.Entries++
		sum.LastSeq, sum.LastHash, prev = row.Seq, row.Hash, row.Hash
	}
	return sum, sc.Err()
}
