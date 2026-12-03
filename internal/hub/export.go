package hub

import (
	"bufio"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
)

// Signed hub export (phase 6): the team's requests, decisions and security
// findings over a period, as JSON lines for an auditor or a SIEM import. The
// last line holds the SHA-256 of everything before it, signed with the hub's
// Ed25519 key (the key devices pin at login), so the file cannot be edited
// unnoticed. Verify offline: owlid audit verify-export FILE.

// HubExportFormat names the first line's format.
const HubExportFormat = "owlid-hub-export/v1"

// SignBytes signs arbitrary bytes with the hub key.
func (s *Signer) SignBytes(b []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(s.priv, b))
}

func (s *Server) consoleExport(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if u.Role != "admin" && !slices.Contains(u.Groups, "security") {
		fail(w, http.StatusForbidden, "exports are for admins and the security group")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	days = min(max(days, 1), 366)
	ctx := r.Context()
	to := s.store.now().UTC()
	from := to.AddDate(0, 0, -days)
	reqs, err := s.store.queryRequests(ctx, `created>=?`, from.Unix())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	findings, _ := s.store.Findings(ctx, "")
	h := sha256.New()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="owlid-export-%s.jsonl"`, to.Format("2006-01-02")))
	out := io.MultiWriter(w, h)
	enc := json.NewEncoder(out)
	_ = enc.Encode(map[string]any{"format": HubExportFormat, "hub": s.cfg.URL, "public_key": s.signer.Public(),
		"from": from, "to": to, "exported_by": u.Name})
	for _, q := range reqs {
		_ = enc.Encode(map[string]any{"type": "request", "id": q.ID, "device_id": q.DeviceID, "owner_id": q.OwnerID, "tier": q.Tier,
			"approvers": q.Approvers, "status": q.Status, "decided_by": q.DecidedBy, "via": q.Via, "decided_at": q.DecidedAt,
			"created": q.Created, "signature": q.Signature, "data": q.Data, "lead": q.Lead, "answers": q.Answers, "cosigners": len(q.Cosigners)})
	}
	for _, f := range findings {
		if f.Created.Before(from) {
			continue
		}
		_ = enc.Encode(map[string]any{"type": "finding", "finding": f})
	}
	sum := h.Sum(nil)
	_ = json.NewEncoder(w).Encode(map[string]string{"type": "end", "sha256": hex.EncodeToString(sum), "signature": s.signer.SignBytes(sum)})
	s.log.Info("hub export", "by", u.Name, "days", days, "requests", len(reqs))
}

// HubExportSummary describes a verified hub export.
type HubExportSummary struct {
	Hub, PublicKey     string
	Requests, Findings int
}

// VerifyHubExport checks a hub export: the last line's signature over the
// SHA-256 of every line before it. wantKey (base64), when given, must match.
func VerifyHubExport(r io.Reader, wantKey string) (HubExportSummary, error) {
	var sum HubExportSummary
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	h := sha256.New()
	var end struct{ Type, Sha256, Signature string }
	first := true
	for sc.Scan() {
		line := sc.Bytes()
		var rec struct {
			Type      string `json:"type"`
			Format    string `json:"format"`
			Hub       string `json:"hub"`
			PublicKey string `json:"public_key"`
		}
		if json.Unmarshal(line, &rec) != nil {
			return sum, errors.New("unreadable line")
		}
		if first {
			if rec.Format != HubExportFormat {
				return sum, errors.New("not an Owlid hub export")
			}
			sum.Hub, sum.PublicKey, first = rec.Hub, rec.PublicKey, false
		}
		if rec.Type == "end" {
			_ = json.Unmarshal(line, &end)
			break
		}
		h.Write(line)
		h.Write([]byte{'\n'})
		switch rec.Type {
		case "request":
			sum.Requests++
		case "finding":
			sum.Findings++
		}
	}
	if end.Type != "end" {
		return sum, errors.New("the export is cut short (no signed end line)")
	}
	if wantKey != "" && wantKey != sum.PublicKey {
		return sum, errors.New("the export was signed by another hub key than the one given")
	}
	pub, err := base64.StdEncoding.DecodeString(sum.PublicKey)
	sig, err2 := base64.StdEncoding.DecodeString(end.Signature)
	got := h.Sum(nil)
	if err != nil || err2 != nil || len(pub) != ed25519.PublicKeySize || hex.EncodeToString(got) != end.Sha256 || !ed25519.Verify(pub, got, sig) {
		return sum, errors.New("the export was changed after the hub signed it")
	}
	return sum, nil
}
