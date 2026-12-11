package devicelogin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/FooFishes/EnvArk/internal/auth"
)

// deviceCodePrefix marks device codes, which only envark ever sees.
const deviceCodePrefix = "evd_"

// userCodeAlphabet has no vowels, so codes do not spell words, and no letters
// that read alike (I, O, U, Y, A, E).
const userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// userCodeLen is the length without the hyphen: 20^8 ≈ 2^34 codes.
const userCodeLen = 8

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("devicelogin: read random: " + err.Error())
	}
	return b
}

// newSecret returns 256 random bits, base64url encoded, after prefix.
func newSecret(prefix string) string {
	return prefix + base64.RawURLEncoding.EncodeToString(randomBytes(32))
}

func newDeviceCode() string { return newSecret(deviceCodePrefix) }

func newToken() string { return newSecret(auth.CLITokenPrefix) }

// deviceHash is the key a device code is stored under.
func deviceHash(code string) (string, bool) {
	if !strings.HasPrefix(code, deviceCodePrefix) || len(code) > 128 {
		return "", false
	}
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:]), true
}

// tokenHash is what is stored for a token. The token carries 256 random
// bits, so a plain SHA-256 can be neither reversed nor guessed.
func tokenHash(token string) ([]byte, bool) {
	if !strings.HasPrefix(token, auth.CLITokenPrefix) || len(token) > 128 {
		return nil, false
	}
	sum := sha256.Sum256([]byte(token))
	return sum[:], true
}

// newUserCode returns a code such as WDJB-MJHT.
func newUserCode() string {
	out := make([]byte, 0, userCodeLen)
	for len(out) < userCodeLen {
		for _, b := range randomBytes(userCodeLen * 2) {
			// 240 = 12 * 20: reject the rest so every letter is equally likely.
			if b < 240 && len(out) < userCodeLen {
				out = append(out, userCodeAlphabet[int(b)%len(userCodeAlphabet)])
			}
		}
	}
	return formatUserCode(string(out))
}

func formatUserCode(raw string) string { return raw[:4] + "-" + raw[4:] }

// normalizeUserCode accepts what people type: any case, with or without the
// hyphen or spaces. It returns the canonical form, or false.
func normalizeUserCode(in string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(in) {
		switch {
		case r == '-' || unicode.IsSpace(r):
			continue
		case r < utf8.RuneSelf && strings.IndexByte(userCodeAlphabet, byte(r)) >= 0:
			b.WriteRune(r)
		default:
			return "", false
		}
	}
	if b.Len() != userCodeLen {
		return "", false
	}
	return formatUserCode(b.String()), true
}

// cleanDeviceName trims a device name and refuses control characters, which
// could disguise the name on the confirmation page or in a terminal.
func cleanDeviceName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxDeviceNameLen {
		return "", false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	return name, true
}
