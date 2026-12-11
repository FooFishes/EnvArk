package machine

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// Prefixes make each kind of credential recognizable, for example by secret
// scanners: ar_ Client ID, ars_ AppRole secret, evm_ machine access token.
const (
	clientIDPrefix = "ar_"
	secretPrefix   = "ars_"
	tokenPrefix    = "evm_"
)

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// randomBase62 returns n uniformly random base62 characters.
func randomBase62(n int) string {
	out := make([]byte, 0, n)
	buf := make([]byte, n*2)
	for len(out) < n {
		if _, err := rand.Read(buf); err != nil {
			panic("machine: read random: " + err.Error())
		}
		for _, b := range buf {
			// 248 = 4 * 62: reject the rest so every character is equally likely.
			if b < 248 && len(out) < n {
				out = append(out, base62[b%62])
			}
		}
	}
	return string(out)
}

// randomToken returns 256 random bits, base64url encoded, after prefix.
func randomToken(prefix string) string {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		panic("machine: read random: " + err.Error())
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw)
}

func newClientID() string { return clientIDPrefix + randomBase62(8) }

// newSecret returns a new AppRole secret.
func newSecret() string { return randomToken(secretPrefix) }

// hashSecret is what is stored for an AppRole secret. The secret carries 256
// random bits, so a plain SHA-256 cannot be reversed or guessed; a slow
// password hash would only cost time on every login.
func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// verifySecret compares a presented secret with the stored hash in constant time.
func verifySecret(hash []byte, secret string) bool {
	if len(hash) != sha256.Size || !strings.HasPrefix(secret, secretPrefix) {
		return false
	}
	return subtle.ConstantTimeCompare(hashSecret(secret), hash) == 1
}

// tokenID is the key an access token is stored under: its SHA-256, so a
// leaked Redis dump does not hand out usable tokens.
func tokenID(token string) (string, bool) {
	if !strings.HasPrefix(token, tokenPrefix) || len(token) > 128 {
		return "", false
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:]), true
}

// MaxAllowlist caps the entries of an IP allowlist.
const MaxAllowlist = 50

// parseAllowlist normalizes CIDRs and single addresses (which become /32 or
// /128). It returns the indexes of entries that are neither.
func parseAllowlist(entries []string) (list []string, bad []int) {
	seen := map[string]bool{}
	for i, e := range entries {
		e = strings.TrimSpace(e)
		var p netip.Prefix
		if strings.Contains(e, "/") {
			parsed, err := netip.ParsePrefix(e)
			// IPv4-mapped IPv6 ranges are refused; write them as IPv4.
			if err != nil || parsed.Addr().Is4In6() {
				bad = append(bad, i)
				continue
			}
			p = parsed.Masked()
		} else {
			a, err := netip.ParseAddr(e)
			if err != nil || a.Zone() != "" {
				bad = append(bad, i)
				continue
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if s := p.String(); !seen[s] {
			seen[s] = true
			list = append(list, s)
		}
	}
	return list, bad
}

// ipAllowed reports whether the client address falls inside the allowlist.
func ipAllowed(allowlist []string, clientIP string) bool {
	a, err := netip.ParseAddr(clientIP)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, e := range allowlist {
		p, err := netip.ParsePrefix(e)
		if err == nil && p.Contains(a) {
			return true
		}
	}
	return false
}

// checkAppRole decides whether an AppRole may authenticate now from
// clientIP. Logins and renewals also need renewals left; requests with an
// access token already issued do not.
func checkAppRole(m gen.MachineIdentity, now time.Time, clientIP string, login bool) *apierr.Problem {
	if !ipAllowed(m.IpAllowlist, clientIP) {
		return apierr.New(http.StatusForbidden, CodeIPNotAllowed, "the client address is not in the IP allowlist")
	}
	if m.ExpiresAt == nil || !now.Before(*m.ExpiresAt) {
		return apierr.New(http.StatusUnauthorized, CodeAppRoleExpired, "the AppRole has expired")
	}
	if login && exhausted(m) {
		return apierr.New(http.StatusForbidden, CodeRenewalLimit, "the AppRole has used up its renewals")
	}
	return nil
}

// exhausted reports whether the AppRole has used every renewal.
func exhausted(m gen.MachineIdentity) bool {
	return m.MaxRenewals == nil || m.Renewals >= *m.MaxRenewals
}
