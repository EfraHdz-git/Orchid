package hub

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Decision is what the hub tells a daemon. The daemon verifies Signature
// with the hub key it pinned at `owlid login`, so a network attacker or a
// stolen device token cannot inject approvals. (A compromised hub could;
// phase 3c has the daemon verify the approver's passkey signature itself.)
type Decision struct {
	RequestID string    `json:"request_id"`
	DeviceID  string    `json:"device_id"`
	Approved  bool      `json:"approved"`
	By        string    `json:"by"` // hub login name of the approver
	At        time.Time `json:"at"`
	Signature string    `json:"signature"`
}

// Statement is the exact byte string a decision signature covers.
func (d Decision) Statement() []byte {
	return fmt.Appendf(nil, "owlid-decision/v1\n%s\n%s\n%t\n%s\n%d", d.RequestID, d.DeviceID, d.Approved, d.By, d.At.Unix())
}

// Verify checks a decision against the pinned hub public key.
func (d Decision) Verify(pub ed25519.PublicKey) error {
	sig, err := base64.StdEncoding.DecodeString(d.Signature)
	if err != nil || !ed25519.Verify(pub, d.Statement(), sig) {
		return errors.New("bad hub signature on decision")
	}
	return nil
}

// ApprovalChallenge binds a passkey assertion to one request, one action and
// the exact data the approver was shown, so an assertion for one request
// can never approve another.
func ApprovalChallenge(requestID, action string, data []byte, nonce []byte) []byte {
	dh := sha256.Sum256(data)
	h := sha256.New()
	fmt.Fprintf(h, "owlid-approval/v1\n%s\n%s\n%x\n", requestID, action, dh)
	h.Write(nonce)
	return h.Sum(nil)
}

// Signer holds the hub's Ed25519 key.
type Signer struct {
	priv ed25519.PrivateKey
}

// LoadOrCreateSigner reads the key from path, creating it on first run.
func LoadOrCreateSigner(path string) (*Signer, error) {
	if data, err := os.ReadFile(path); err == nil {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
		if err != nil || len(raw) != ed25519.SeedSize {
			return nil, fmt.Errorf("%s: not an Ed25519 seed", path)
		}
		return &Signer{priv: ed25519.NewKeyFromSeed(raw)}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		return nil, err
	}
	return &Signer{priv: priv}, nil
}

// Public returns the base64 public key daemons pin.
func (s *Signer) Public() string {
	return base64.StdEncoding.EncodeToString(s.priv.Public().(ed25519.PublicKey))
}

// Sign fills d.Signature.
func (s *Signer) Sign(d *Decision) {
	d.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(s.priv, d.Statement()))
}
