package machine

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

func TestParseAllowlist(t *testing.T) {
	list, bad := parseAllowlist([]string{" 10.0.8.0/24", "10.0.8.17/24", "172.16.4.21", "2001:db8::/32", "2001:db8::1", "nope", "10.0.0.1/33", "::ffff:10.0.0.0/104", "fe80::1%eth0"})
	want := []string{"10.0.8.0/24", "172.16.4.21/32", "2001:db8::/32", "2001:db8::1/128"}
	if !slices.Equal(list, want) {
		t.Fatalf("list = %v, want %v", list, want)
	}
	if !slices.Equal(bad, []int{5, 6, 7, 8}) {
		t.Fatalf("bad = %v", bad)
	}
}

func TestIPAllowed(t *testing.T) {
	allow := []string{"10.0.8.0/24", "172.16.4.21/32", "2001:db8::/32"}
	cases := map[string]bool{
		"10.0.8.1":          true,
		"10.0.8.255":        true,
		"10.0.9.1":          false,
		"172.16.4.21":       true,
		"172.16.4.22":       false,
		"::ffff:10.0.8.9":   true, // IPv4 behind a dual-stack listener
		"2001:db8:1::5":     true,
		"2001:db9::1":       false,
		"":                  false,
		"not-an-ip-address": false,
	}
	for ip, want := range cases {
		if got := ipAllowed(allow, ip); got != want {
			t.Errorf("ipAllowed(%q) = %v, want %v", ip, got, want)
		}
	}
	if ipAllowed(nil, "10.0.8.1") {
		t.Error("an empty allowlist let a request through")
	}
}

func TestSecretHashing(t *testing.T) {
	s := newSecret()
	if !strings.HasPrefix(s, secretPrefix) || len(s) != len(secretPrefix)+43 {
		t.Fatalf("secret %q", s)
	}
	if newSecret() == s {
		t.Fatal("two secrets are equal")
	}
	h := hashSecret(s)
	if !verifySecret(h, s) {
		t.Fatal("the secret does not verify against its own hash")
	}
	if strings.Contains(string(h), s) {
		t.Fatal("the hash contains the secret")
	}
	for _, wrong := range []string{"", s[:len(s)-1], s + "x", strings.ToUpper(s), newSecret()} {
		if verifySecret(h, wrong) {
			t.Errorf("%q verified", wrong)
		}
	}
	if verifySecret(nil, s) || verifySecret(h[:10], s) {
		t.Fatal("a broken stored hash verified")
	}
}

func TestClientIDAndTokenID(t *testing.T) {
	id := newClientID()
	if !strings.HasPrefix(id, clientIDPrefix) || len(id) != len(clientIDPrefix)+8 {
		t.Fatalf("client id %q", id)
	}
	for _, c := range id[len(clientIDPrefix):] {
		if !strings.ContainsRune(base62, c) {
			t.Fatalf("client id %q has %q", id, c)
		}
	}
	tok := randomToken(tokenPrefix)
	a, ok := tokenID(tok)
	if !ok || len(a) != 64 || strings.Contains(a, tok) {
		t.Fatalf("token id %q %v", a, ok)
	}
	if b, _ := tokenID(tok); a != b {
		t.Fatal("token id is not stable")
	}
	if _, ok := tokenID("ars_" + tok[4:]); ok {
		t.Fatal("a secret was accepted as an access token")
	}
}

func appRole(expires time.Time, renewals, max int32) gen.MachineIdentity {
	return gen.MachineIdentity{
		Kind: "approle", Name: "jenkins-deploy", IpAllowlist: []string{"10.0.8.0/24"},
		ExpiresAt: &expires, Renewals: renewals, MaxRenewals: &max,
	}
}

func TestCheckAppRole(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	later := now.Add(24 * time.Hour)
	cases := []struct {
		name   string
		m      gen.MachineIdentity
		ip     string
		login  bool
		code   string
		status int
	}{
		{"valid login", appRole(later, 3, 12), "10.0.8.4", true, "", 0},
		{"outside the allowlist", appRole(later, 3, 12), "10.0.9.4", true, CodeIPNotAllowed, http.StatusForbidden},
		{"expired", appRole(now.Add(-time.Second), 3, 12), "10.0.8.4", true, CodeAppRoleExpired, http.StatusUnauthorized},
		{"expires right now", appRole(now, 3, 12), "10.0.8.4", true, CodeAppRoleExpired, http.StatusUnauthorized},
		{"renewals used up", appRole(later, 12, 12), "10.0.8.4", true, CodeRenewalLimit, http.StatusForbidden},
		{"last renewal left", appRole(later, 11, 12), "10.0.8.4", true, "", 0},
		// A token already issued keeps working until it expires, renewals or not.
		{"token after the last renewal", appRole(later, 12, 12), "10.0.8.4", false, "", 0},
		{"token from outside the allowlist", appRole(later, 1, 12), "192.0.2.1", false, CodeIPNotAllowed, http.StatusForbidden},
		{"token of an expired AppRole", appRole(now.Add(-time.Minute), 1, 12), "10.0.8.4", false, CodeAppRoleExpired, http.StatusUnauthorized},
	}
	for _, c := range cases {
		p := checkAppRole(c.m, now, c.ip, c.login)
		switch {
		case c.code == "" && p != nil:
			t.Errorf("%s: refused with %s", c.name, p.Code)
		case c.code != "" && p == nil:
			t.Errorf("%s: allowed", c.name)
		case c.code != "" && (p.Code != c.code || p.Status != c.status):
			t.Errorf("%s: %d %s, want %d %s", c.name, p.Status, p.Code, c.status, c.code)
		}
	}
}

func TestAppRoleStatus(t *testing.T) {
	now := time.Now()
	if s := appRoleView(appRole(now.Add(time.Hour), 3, 12), 0, now).Status; s != StatusActive {
		t.Errorf("status %s", s)
	}
	if s := appRoleView(appRole(now.Add(-time.Hour), 12, 12), 0, now).Status; s != StatusExpired {
		t.Errorf("expired and exhausted: %s", s)
	}
	if s := appRoleView(appRole(now.Add(time.Hour), 12, 12), 0, now).Status; s != StatusExhausted {
		t.Errorf("status %s", s)
	}
}

func TestAppRoleSettingsValidate(t *testing.T) {
	now := time.Now()
	in := AppRoleSettings{Name: " ci-mobile-build ", IPAllowlist: []string{"10.0.12.7/24"}, ExpiresAt: now.Add(time.Hour), MaxRenewals: 12}
	out, fields := in.validate(now, "body.")
	if len(fields) != 0 || out.Name != "ci-mobile-build" || !slices.Equal(out.IPAllowlist, []string{"10.0.12.0/24"}) {
		t.Fatalf("valid settings: %+v %v", out, fields)
	}
	bad := AppRoleSettings{Name: "CI Build", IPAllowlist: []string{"10.0.0.0/8", "x"}, ExpiresAt: now.Add(-time.Hour), MaxRenewals: 0}
	_, fields = bad.validate(now, "body.")
	got := map[string]string{}
	for _, f := range fields {
		got[f.Location] = f.Code
	}
	want := map[string]string{
		"body.name": "invalid_name", "body.ip_allowlist[1]": "invalid_cidr",
		"body.expires_at": "expiry_in_past", "body.max_renewals": "invalid_max_renewals",
	}
	for loc, code := range want {
		if got[loc] != code {
			t.Errorf("%s: %q, want %q (all: %v)", loc, got[loc], code, got)
		}
	}
	empty := AppRoleSettings{Name: "x", ExpiresAt: now.Add(time.Hour), MaxRenewals: 1}
	if _, fields := empty.validate(now, "body."); len(fields) != 1 || fields[0].Code != "ip_allowlist_empty" {
		t.Fatalf("empty allowlist: %v", fields)
	}
}
