package machine

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/go-jose/go-jose/v4"
)

// testIssuer is an OIDC issuer like GitHub Actions: a discovery document and
// a JWKS endpoint, signing tokens with a generated RSA key.
type testIssuer struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	signer jose.Signer
	hits   int
}

func newTestIssuer(t *testing.T) *testIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	iss := &testIssuer{key: key}
	mux := http.NewServeMux()
	iss.srv = httptest.NewServer(mux)
	t.Cleanup(iss.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		iss.hits++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": iss.srv.URL, "jwks_uri": iss.srv.URL + "/.well-known/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported":              []string{"id_token"},
			"subject_types_supported":               []string{"public", "pairwise"},
		})
	})
	mux.HandleFunc("/.well-known/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	})
	iss.signer = signerFor(t, key)
	return iss
}

func signerFor(t *testing.T, key *rsa.PrivateKey) jose.Signer {
	t.Helper()
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// token signs claims, filling in the usual GitHub Actions ones.
func (i *testIssuer) token(t *testing.T, signer jose.Signer, override map[string]any) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{
		"iss": i.srv.URL, "aud": "envark", "sub": "repo:example-org/payment-api:environment:production",
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"repository": "example-org/payment-api", "repository_owner": "example-org",
		"ref": "refs/heads/main", "ref_type": "branch", "environment": "production",
	}
	for k, v := range override {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	if signer == nil {
		signer = i.signer
	}
	jws, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestFederationVerifiesAndMatches(t *testing.T) {
	iss := newTestIssuer(t)
	fed := NewFederation()
	rules := []trustRule{
		{ID: uuid.NewV7(), Name: "gha-payment-api", Issuer: iss.srv.URL, Audience: "envark", Repository: "example-org/payment-api", Branches: []string{"main"}, Environment: "production"},
		{ID: uuid.NewV7(), Name: "gha-web-app", Issuer: iss.srv.URL, Audience: "envark", Repository: "example-org/web-app", Branches: []string{"main", "release/*"}, Environment: "production"},
		{ID: uuid.NewV7(), Name: "gha-mobile-app", Issuer: iss.srv.URL, Audience: "envark", Repository: "example-org/mobile-app", Branches: []string{"release/*"}},
	}
	ctx := context.Background()
	verify := func(override map[string]any) (ciClaims, error) {
		raw := iss.token(t, nil, override)
		got, err := unverifiedIssuer(raw)
		if err != nil || got != iss.srv.URL {
			t.Fatalf("unverified issuer %q %v", got, err)
		}
		return fed.Verify(ctx, got, raw)
	}

	c, err := verify(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Repository != "example-org/payment-api" || c.Branch != "main" || c.Environment != "production" {
		t.Fatalf("claims %+v", c)
	}
	if r, err := matchRules(rules, c); err != nil || r.Name != "gha-payment-api" {
		t.Fatalf("matched %q %v", r.Name, err)
	}

	match := []struct {
		name     string
		override map[string]any
		want     string
	}{
		{"release branch by prefix", map[string]any{"repository": "example-org/web-app", "ref": "refs/heads/release/2.4"}, "gha-web-app"},
		{"repository names ignore case", map[string]any{"repository": "Example-Org/Web-App"}, "gha-web-app"},
		{"no environment condition", map[string]any{"repository": "example-org/mobile-app", "ref": "refs/heads/release/9", "environment": nil}, "gha-mobile-app"},
		{"audience among several", map[string]any{"aud": []string{"https://github.com/example-org", "envark"}}, "gha-payment-api"},
	}
	for _, m := range match {
		c, err := verify(m.override)
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if r, err := matchRules(rules, c); err != nil || r.Name != m.want {
			t.Errorf("%s: matched %q %v, want %s", m.name, r.Name, err, m.want)
		}
	}

	mismatch := []struct {
		name     string
		override map[string]any
	}{
		{"another repository", map[string]any{"repository": "someone-else/payment-api"}},
		{"another branch", map[string]any{"ref": "refs/heads/feature/x"}},
		{"a tag, not a branch", map[string]any{"ref": "refs/tags/v1.0.0", "ref_type": "tag"}},
		{"a pull request", map[string]any{"ref": "refs/pull/12/merge", "ref_type": ""}},
		{"another environment", map[string]any{"environment": "staging"}},
		{"no environment", map[string]any{"environment": nil}},
		{"another audience", map[string]any{"aud": "https://github.com/example-org"}},
		{"prefix is not a branch name match", map[string]any{"repository": "example-org/web-app", "ref": "refs/heads/mainline"}},
	}
	for _, m := range mismatch {
		c, err := verify(m.override)
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if r, err := matchRules(rules, c); !errors.Is(err, errNoRuleMatches) {
			t.Errorf("%s: matched %q %v", m.name, r.Name, err)
		}
	}

	// Two rules for the same pipeline make the caller choose.
	twice := append(rules, trustRule{ID: uuid.NewV7(), Name: "gha-payment-any", Issuer: iss.srv.URL, Audience: "envark", Repository: "example-org/payment-api", Branches: []string{"*"}})
	c, _ = verify(nil)
	if _, err := matchRules(twice, c); !errors.Is(err, errAmbiguousRules) {
		t.Errorf("overlapping rules: %v", err)
	}
	if iss.hits != 1 {
		t.Errorf("discovery ran %d times; the issuer should be cached", iss.hits)
	}
}

func TestFederationRejectsBadTokens(t *testing.T) {
	iss := newTestIssuer(t)
	fed := NewFederation()
	ctx := context.Background()
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		raw  string
	}{
		{"signed by another key", iss.token(t, signerFor(t, other), nil)},
		{"expired", iss.token(t, nil, map[string]any{"exp": time.Now().Add(-time.Minute).Unix()})},
		{"not yet valid", iss.token(t, nil, map[string]any{"nbf": time.Now().Add(time.Hour).Unix()})},
		{"no expiry", iss.token(t, nil, map[string]any{"exp": nil})},
		{"another issuer", iss.token(t, nil, map[string]any{"iss": "https://token.actions.githubusercontent.com"})},
		{"tampered payload", tamper(iss.token(t, nil, nil))},
	}
	for _, c := range cases {
		if _, err := fed.Verify(ctx, iss.srv.URL, c.raw); !errors.Is(err, errTokenInvalid) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := fed.Verify(ctx, "https://127.0.0.1:1", iss.token(t, nil, nil)); !errors.Is(err, errIssuerUnreachable) {
		t.Errorf("unreachable issuer: %v", err)
	}
	for _, raw := range []string{"", "a.b", "a.b.c", "x." + "eyJmb28iOiJiYXIifQ" + ".y"} {
		if _, err := unverifiedIssuer(raw); err == nil {
			t.Errorf("unverifiedIssuer(%q) succeeded", raw)
		}
	}
}

// tamper swaps the payload of a JWT for one naming another repository.
func tamper(raw string) string {
	var head, sig string
	for i, part := range splitJWT(raw) {
		switch i {
		case 0:
			head = part
		case 2:
			sig = part
		}
	}
	return head + "." + "eyJpc3MiOiJ4IiwicmVwb3NpdG9yeSI6ImV2aWwvcmVwbyJ9" + "." + sig
}

func splitJWT(raw string) []string {
	var out []string
	start := 0
	for i := range len(raw) {
		if raw[i] == '.' {
			out = append(out, raw[start:i])
			start = i + 1
		}
	}
	return append(out, raw[start:])
}

func TestBranchOf(t *testing.T) {
	cases := []struct{ ref, refType, want string }{
		{"refs/heads/main", "branch", "main"},
		{"refs/heads/release/2.4", "", "release/2.4"},
		{"main", "branch", "main"}, // GitLab
		{"v1.0", "tag", ""},
		{"refs/tags/v1.0", "tag", ""},
		{"refs/pull/3/merge", "", ""},
	}
	for _, c := range cases {
		if got := branchOf(c.ref, c.refType); got != c.want {
			t.Errorf("branchOf(%q, %q) = %q, want %q", c.ref, c.refType, got, c.want)
		}
	}
}

func TestTrustRuleValidate(t *testing.T) {
	in := TrustRuleSettings{
		Name: "gha-data-pipeline", Issuer: GitHubIssuer + "/", Audience: "envark",
		Repository: "example-org/data-pipeline", Branches: []string{"main", " release/* ", "main"}, Environment: " production ",
	}
	out, fields := in.validate("body.")
	if len(fields) != 0 {
		t.Fatalf("valid rule: %v", fields)
	}
	if out.Issuer != GitHubIssuer || out.Environment != "production" || len(out.Branches) != 2 {
		t.Fatalf("normalized: %+v", out)
	}
	bad := TrustRuleSettings{
		Name: "x", Issuer: "http://token.actions.githubusercontent.com", Audience: "two words",
		Repository: "just-a-repo", Branches: []string{"ma*in"},
	}
	_, fields = bad.validate("body.")
	got := map[string]string{}
	for _, f := range fields {
		got[f.Location] = f.Code
	}
	for loc, code := range map[string]string{
		"body.issuer": "invalid_issuer", "body.audience": "invalid_audience",
		"body.repository": "invalid_repository", "body.branches[0]": "invalid_branch",
	} {
		if got[loc] != code {
			t.Errorf("%s: %q, want %q (all %v)", loc, got[loc], code, got)
		}
	}
	none := in
	none.Branches = nil
	if _, fields := none.validate("body."); len(fields) != 1 || fields[0].Code != "branches_empty" {
		t.Errorf("no branches: %v", fields)
	}
	if !validRepository("group/subgroup/project") || validRepository("owner/../x") {
		t.Error("repository paths")
	}
}
