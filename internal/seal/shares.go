package seal

import (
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

// ErrInvalidShare means a share is not one of ours.
var ErrInvalidShare = errors.New("seal: invalid share")

var shareEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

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
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = group(shareEncoding.EncodeToString(p))
	}
	return out, nil
}

// ParseShare reads a share as Split renders it; case, spaces and dashes do
// not matter.
func ParseShare(s string) ([]byte, error) {
	clean := strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\n", "", "\r", "", "\t", "").Replace(s))
	b, err := shareEncoding.DecodeString(clean)
	if err != nil || len(b) != crypto.KeySize+shamir.ShareOverhead {
		return nil, ErrInvalidShare
	}
	return b, nil
}

// ShareID tells shares apart: two shares with the same ID are the same share.
func ShareID(share []byte) byte { return share[len(share)-1] }

// Combine rebuilds a root key from enough shares. Wrong shares give a wrong
// key, which the instance's check value then refuses.
func Combine(shares [][]byte) (crypto.Key, error) {
	b, err := shamir.Combine(shares)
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
