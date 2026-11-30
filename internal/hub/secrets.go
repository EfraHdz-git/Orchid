package hub

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// Secrets at rest (catalog credentials): AES-256-GCM with a key derived
// from the hub's signing seed, so there is no second key file to lose or
// leak. Each value is bound to its purpose (additional data), so a sealed
// secret cannot be moved to another server or person.

func (s *Signer) secretKey() []byte {
	key, err := hkdf.Key(sha256.New, s.priv.Seed(), nil, "owlid-hub-secrets-v1", 32)
	if err != nil {
		panic(err) // fixed, valid parameters
	}
	return key
}

// Seal encrypts plain for the given purpose ("catalog:github",
// "cred:<user>:github").
func (s *Signer) Seal(plain, purpose string) string {
	block, _ := aes.NewCipher(s.secretKey())
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), []byte(purpose)))
}

// Open decrypts a sealed value for the same purpose.
func (s *Signer) Open(sealed, purpose string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	block, _ := aes.NewCipher(s.secretKey())
	gcm, _ := cipher.NewGCM(block)
	if len(data) < gcm.NonceSize() {
		return "", errors.New("sealed value too short")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte(purpose))
	if err != nil {
		return "", errors.New("sealed value does not open (wrong purpose or key)")
	}
	return string(plain), nil
}
