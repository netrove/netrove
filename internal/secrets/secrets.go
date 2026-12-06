// Package secrets encrypts device credentials at rest with AES-256-GCM
// under a master key that lives outside the database.
//
// The master key is read from NETROVE_MASTER_KEY (base64) or from the file
// master.key in the data directory, which is created on first start. A
// database backup is useless without the key, so the key must be backed up
// separately.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// KeyLen is the master key length in bytes.
const KeyLen = 32

// Box seals and opens secrets with the master key.
type Box struct {
	aead cipher.AEAD
	id   string
}

// New returns a Box for a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != KeyLen {
		return nil, fmt.Errorf("master key must be %d bytes, got %d", KeyLen, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte("netrove-key-id:"), key...))
	return &Box{aead: aead, id: hex.EncodeToString(sum[:4])}, nil
}

// KeyID is a short fingerprint of the key, stored with each ciphertext so a
// wrong key is reported as such instead of as corrupted data.
func (b *Box) KeyID() string { return b.id }

// ErrWrongKey means a ciphertext was sealed with a different master key.
var ErrWrongKey = errors.New("this secret was encrypted with a different master key; restore the master.key that belongs to this database")

// Seal encrypts plaintext. aad binds the ciphertext to its context (such as
// "credential:core-tacacs:password") so it cannot be swapped into another row.
func (b *Box) Seal(plaintext, aad string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
	return "v1:" + b.id + ":" + base64.RawStdEncoding.EncodeToString(ct), nil
}

// Open decrypts a value produced by Seal with the same aad.
func (b *Box) Open(sealed, aad string) (string, error) {
	parts := strings.SplitN(sealed, ":", 3)
	if len(parts) != 3 || parts[0] != "v1" {
		return "", errors.New("unrecognized secret format")
	}
	if parts[1] != b.id {
		return "", ErrWrongKey
	}
	raw, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(raw) < b.aead.NonceSize() {
		return "", errors.New("corrupted secret")
	}
	pt, err := b.aead.Open(nil, raw[:b.aead.NonceSize()], raw[b.aead.NonceSize():], []byte(aad))
	if err != nil {
		return "", errors.New("secret failed authentication; it was altered or moved")
	}
	return string(pt), nil
}

// LoadOrCreateKey returns the master key from envValue (base64) when set,
// otherwise from dir/master.key, creating that file on first use. created
// reports whether a new key file was written.
func LoadOrCreateKey(envValue, dir string) (key []byte, created bool, err error) {
	if envValue != "" {
		key, err = base64.StdEncoding.DecodeString(strings.TrimSpace(envValue))
		if err != nil || len(key) != KeyLen {
			return nil, false, fmt.Errorf("NETROVE_MASTER_KEY must be %d random bytes in base64 (e.g. from 'openssl rand -base64 32')", KeyLen)
		}
		return key, false, nil
	}
	path := filepath.Join(dir, "master.key")
	b, err := os.ReadFile(path) //nolint:gosec // path is inside the configured data directory
	if err == nil {
		key, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(key) != KeyLen {
			return nil, false, fmt.Errorf("%s is not a valid master key", path)
		}
		return key, false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	key = make([]byte, KeyLen)
	if _, err := rand.Read(key); err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // see above
	if err != nil {
		return nil, false, err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err != nil {
		_ = f.Close()
		return nil, false, err
	}
	return key, true, f.Close()
}
