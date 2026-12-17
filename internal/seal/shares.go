package seal

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"

	"github.com/openbao/openbao/sdk/v2/helper/shamir"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

// Share limits: at least two shares, any two or more of them rebuilding the key.
const (
	MinShares = 2
	MaxShares = 10
)

var (
	// ErrInvalidShare means a share is not one of ours.
	ErrInvalidShare = errors.New("seal: invalid share")
	// ErrShareSetMismatch means shares handed out at different times were
	// put together: they never rebuild a key.
	ErrShareSetMismatch = errors.New("seal: shares of different sets")
	// ErrTooFewShares means fewer shares than their set needs.
	ErrTooFewShares = errors.New("seal: too few shares")
)

var shareEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// setSize is the length of the set identifier every share starts with.
const setSize = 4

// shareLen is the length of a share: the set identifier, the threshold and
// the Shamir share of the key.
const shareLen = setSize + 1 + crypto.KeySize + shamir.ShareOverhead

// Share is one share of a root key. Every share carries the set it was
// handed out with and how many shares of that set rebuild the key, so a
// complete set unseals whatever the instance's current threshold is.
type Share struct {
	Set       [setSize]byte
	Threshold int
	data      []byte
}

// ID tells shares of a set apart: two shares with the same ID are the same share.
func (s Share) ID() byte { return s.data[len(s.data)-1] }

// Clear wipes the share from memory.
func (s Share) Clear() { clear(s.data) }

// Split cuts root into n shares, any threshold of which rebuild it. Each is
// rendered as groups of four characters, like the recovery code.
func Split(root crypto.Key, n, threshold int) ([]string, error) {
	if n < MinShares || n > MaxShares || threshold < 2 || threshold > n {
		return nil, fmt.Errorf("seal: %d of %d shares", threshold, n)
	}
	parts, err := shamir.Split(root[:], n, threshold)
	if err != nil {
		return nil, err
	}
	var set [setSize]byte
	if _, err := rand.Read(set[:]); err != nil {
		return nil, err
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		b := make([]byte, 0, shareLen)
		b = append(b, set[:]...)
		b = append(b, byte(threshold))
		b = append(b, p...)
		out[i] = group(shareEncoding.EncodeToString(b))
	}
	return out, nil
}

// ParseShare reads a share as Split renders it; case, spaces and dashes do
// not matter.
func ParseShare(s string) (Share, error) {
	clean := strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\n", "", "\r", "", "\t", "").Replace(s))
	b, err := shareEncoding.DecodeString(clean)
	if err != nil || len(b) != shareLen {
		return Share{}, ErrInvalidShare
	}
	sh := Share{Threshold: int(b[setSize]), data: b[setSize+1:]}
	copy(sh.Set[:], b[:setSize])
	if sh.Threshold < 2 || sh.Threshold > MaxShares {
		return Share{}, ErrInvalidShare
	}
	return sh, nil
}

// Combine rebuilds a root key from enough shares of one set. Shares of
// different sets give ErrShareSetMismatch, too few ErrTooFewShares; shares
// of some other key give a wrong key, which the instance's check value then
// refuses.
func Combine(shares []Share) (crypto.Key, error) {
	if len(shares) == 0 {
		return crypto.Key{}, ErrTooFewShares
	}
	parts := make([][]byte, 0, len(shares))
	for _, s := range shares {
		if s.Set != shares[0].Set || s.Threshold != shares[0].Threshold {
			return crypto.Key{}, ErrShareSetMismatch
		}
		parts = append(parts, s.data)
	}
	if len(parts) < shares[0].Threshold {
		return crypto.Key{}, ErrTooFewShares
	}
	b, err := shamir.Combine(parts)
	if err != nil {
		return crypto.Key{}, ErrInvalidShare
	}
	return crypto.KeyFromBytes(b)
}

func group(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(s[i:min(i+4, len(s))])
	}
	return b.String()
}
