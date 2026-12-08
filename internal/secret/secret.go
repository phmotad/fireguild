// Package secret seals the credentials people type into the panel (LLM API
// keys) before they reach the database, with a master key that lives only
// in the server's environment (FIREGUILD_SECRET_KEY). A database dump or a
// backup alone does not reveal them.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

// EnvKey is the variable holding the master key.
const EnvKey = "FIREGUILD_SECRET_KEY"

// EnvPrevious holds the key being replaced, for fireguild secrets rekey.
const EnvPrevious = "FIREGUILD_SECRET_KEY_PREVIOUS"

// prefix marks the format, so it can change later.
const prefix = "v1:"

// ErrNoKey is returned when sealing without a master key.
var ErrNoKey = errors.New("no master key: set " + EnvKey + " on the server (for example openssl rand -base64 32) to store API keys")

// ErrOpen is returned for a value that does not open with the key.
var ErrOpen = errors.New("cannot open the stored secret: was " + EnvKey + " changed?")

// Box seals and opens secrets with AES-256-GCM.
type Box struct {
	aead cipher.AEAD
}

// New derives the box from a master key of at least 16 characters. An
// empty key gives a box that cannot seal (Enabled reports false).
func New(master string) (*Box, error) {
	master = strings.TrimSpace(master)
	if master == "" {
		return &Box{}, nil
	}
	if len(master) < 16 {
		return nil, fmt.Errorf("%s must have at least 16 characters", EnvKey)
	}
	sum := sha256.Sum256([]byte("fireguild secret v1\x00" + master))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// FromEnv builds the box from FIREGUILD_SECRET_KEY.
func FromEnv() (*Box, error) { return New(os.Getenv(EnvKey)) }

// Enabled reports whether the box has a master key.
func (b *Box) Enabled() bool { return b != nil && b.aead != nil }

// Seal encrypts plain. The associated data binds the value to where it is
// stored (for example "llm:acme:openrouter"), so it cannot be copied to
// another row.
func (b *Box) Seal(plain, where string) (string, error) {
	if !b.Enabled() {
		return "", ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, []byte(plain), []byte(where))
	return prefix + base64.RawStdEncoding.EncodeToString(out), nil
}

// Open decrypts a sealed value stored at where.
func (b *Box) Open(sealed, where string) (string, error) {
	if !b.Enabled() {
		return "", ErrNoKey
	}
	raw, ok := strings.CutPrefix(sealed, prefix)
	if !ok {
		return "", ErrOpen
	}
	data, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil || len(data) < b.aead.NonceSize() {
		return "", ErrOpen
	}
	n := b.aead.NonceSize()
	plain, err := b.aead.Open(nil, data[:n], data[n:], []byte(where))
	if err != nil {
		return "", ErrOpen
	}
	return string(plain), nil
}

// Hint shows the last characters of a secret, for people to tell keys
// apart without seeing them.
func Hint(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 8 {
		return "…"
	}
	return "…" + s[len(s)-4:]
}
