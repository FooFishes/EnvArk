// Package crypto implements the three-layer envelope encryption used for every
// stored secret and certificate: the root key wraps per-project master keys,
// and each project master key wraps one data key per stored version.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// KeySize is the size of every key in the hierarchy (AES-256).
const KeySize = 32

const nonceSize = 12

// ErrDecrypt is returned when a ciphertext cannot be opened with the given key
// and associated data.
var ErrDecrypt = errors.New("crypto: message authentication failed")

// Key is a 256-bit symmetric key.
type Key [KeySize]byte

// NewKey returns a random key.
func NewKey() Key {
	var k Key
	if _, err := rand.Read(k[:]); err != nil {
		panic(fmt.Sprintf("crypto: read random: %v", err))
	}
	return k
}

// KeyFromBytes copies b into a Key. b must be exactly KeySize bytes.
func KeyFromBytes(b []byte) (Key, error) {
	var k Key
	if len(b) != KeySize {
		return k, fmt.Errorf("crypto: key must be %d bytes, got %d", KeySize, len(b))
	}
	copy(k[:], b)
	return k, nil
}

// ParseKey decodes a base64 (standard or URL alphabet, padding optional) key.
func ParseKey(s string) (Key, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return KeyFromBytes(b)
		}
	}
	return Key{}, errors.New("crypto: key is not valid base64")
}

// String never reveals key material.
func (k Key) String() string { return "crypto.Key(redacted)" }

// Base64 encodes the key for display in a recovery kit or configuration.
func (k Key) Base64() string { return base64.StdEncoding.EncodeToString(k[:]) }

// Equal compares two keys in constant time.
func (k Key) Equal(o Key) bool { return subtle.ConstantTimeCompare(k[:], o[:]) == 1 }

// Seal encrypts plaintext with AES-256-GCM. The associated data binds the
// ciphertext to its context (for example a secret ID and version) so that a
// ciphertext cannot be swapped into another row. Output: nonce || ciphertext.
func Seal(k Key, plaintext, aad []byte) []byte {
	aead := newGCM(k)
	nonce := make([]byte, nonceSize, nonceSize+len(plaintext)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		panic(fmt.Sprintf("crypto: read random: %v", err))
	}
	return aead.Seal(nonce, nonce, plaintext, aad)
}

// Open decrypts a value produced by Seal with the same key and associated data.
func Open(k Key, sealed, aad []byte) ([]byte, error) {
	if len(sealed) < nonceSize {
		return nil, ErrDecrypt
	}
	aead := newGCM(k)
	out, err := aead.Open(nil, sealed[:nonceSize], sealed[nonceSize:], aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return out, nil
}

// Wrap encrypts a child key under a parent key.
func Wrap(parent, child Key, aad []byte) []byte { return Seal(parent, child[:], aad) }

// Unwrap decrypts a child key wrapped by Wrap.
func Unwrap(parent Key, wrapped, aad []byte) (Key, error) {
	b, err := Open(parent, wrapped, aad)
	if err != nil {
		return Key{}, err
	}
	defer clear(b)
	return KeyFromBytes(b)
}

// Fingerprint returns a short, stable, non-secret identifier for a key,
// formatted as "SHA256:xxxx xxxx xxxx xxxx".
func Fingerprint(k Key) string {
	sum := sha256.Sum256(append([]byte("envark/fingerprint/v1:"), k[:]...))
	const hexdigits = "0123456789abcdef"
	var b strings.Builder
	b.WriteString("SHA256:")
	for i := range 8 {
		if i > 0 && i%2 == 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(hexdigits[sum[i]>>4])
		b.WriteByte(hexdigits[sum[i]&0x0f])
	}
	return b.String()
}

func newGCM(k Key) cipher.AEAD {
	block, err := aes.NewCipher(k[:])
	if err != nil {
		panic(fmt.Sprintf("crypto: new cipher: %v", err))
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(fmt.Sprintf("crypto: new gcm: %v", err))
	}
	return aead
}
