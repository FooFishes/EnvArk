package server

// End-to-end tests of single sign-on, Passkeys, two-step verification and
// login method changes, against real PostgreSQL and Redis (see
// integration_test.go for how to run them). The server gets a public address,
// so single sign-on and Passkeys are on. The identity provider is a fake
// OpenID provider in this file; the Passkey is a software authenticator.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/pquerna/otp/totp"

	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
)

const identityPW = "correct horse battery"

// identityEnv is a test server with a public address: http://localhost:<port>.
type identityEnv struct {
	srv    *httptest.Server
	public string
	deps   Deps
}

// identityServer is testServer with ENVARK_PUBLIC_URL set, which single
// sign-on and Passkeys need. Passkeys refuse an IP address as relying party,
// so the public address names localhost.
func identityServer(t *testing.T) *identityEnv {
	t.Helper()
	dbURL, redisURL := os.Getenv("ENVARK_TEST_DATABASE_URL"), os.Getenv("ENVARK_TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("set ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL to run integration tests")
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))

	wipe, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wipe.Pool.Exec(ctx, "drop schema public cascade; create schema public"); err != nil {
		t.Fatal(err)
	}
	if err := wipe.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	wipe.Close()

	srv := httptest.NewUnstartedServer(nil)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	public := "http://localhost:" + port
	cfg := config.Config{
		DatabaseURL: dbURL, RedisURL: redisURL, MasterKey: crypto.NewKey().Base64(),
		SessionIdle: 30 * time.Minute, SessionMaxAge: 24 * time.Hour, PublicURL: public,
	}
	d, closeAll, err := Open(ctx, cfg, log)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	if err := d.Redis.FlushDB(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	h, _ := Routes(d)
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		closeAll()
	})
	return &identityEnv{srv: srv, public: public, deps: d}
}

// callbackURL is the redirect URI to register with identity providers.
func (e *identityEnv) callbackURL() string { return e.public + "/auth/oidc/callback" }

// setup initializes the instance; alice is instance and organization
// administrator. It returns her browser and the organization's API path.
func (e *identityEnv) setup(t *testing.T) (*client, string) {
	t.Helper()
	alice := newClient(t, e.srv)
	var kit struct {
		SetupID string `json:"setup_id"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	alice.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": identityPW},
	}, nil)
	alice.login("alice", identityPW)
	var me struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &me)
	return alice, "/orgs/" + me.Orgs[0].Slug
}

// browser is a new client logged in with a password and no second factor.
func (e *identityEnv) browser(t *testing.T, user, password string) *client {
	t.Helper()
	c := newClient(t, e.srv)
	c.login(user, password)
	return c
}

// staleVerification makes c's session look as if its user last proved their
// identity longer ago than the reauthentication window allows.
func (e *identityEnv) staleVerification(c *client) {
	c.t.Helper()
	ctx := context.Background()
	sess, err := e.deps.Sessions.Lookup(ctx, c.cookieValue(auth.CookieName))
	if err != nil {
		c.t.Fatalf("session of the client: %v", err)
	}
	sess.VerifiedAt = time.Now().Add(-identity.ReauthWindow - time.Minute)
	if err := e.deps.Sessions.Update(ctx, sess); err != nil {
		c.t.Fatal(err)
	}
}

// cookieValue is the value of an API cookie in c's jar.
func (c *client) cookieValue(name string) string {
	u, err := url.Parse(c.base + "/")
	if err != nil {
		c.t.Fatal(err)
	}
	for _, k := range c.http.Jar.Cookies(u) {
		if k.Name == name {
			return k.Value
		}
	}
	return ""
}

// identityProblem is the body of an error response.
type identityProblem struct {
	Code   string `json:"code"`
	Errors []struct {
		Location string `json:"location"`
		Code     string `json:"code"`
		Value    any    `json:"value"`
	} `json:"errors"`
}

// expectField fails unless the request fails with status and code and the
// problem names field with fieldCode. It returns the problem.
func (c *client) expectField(status int, code, field, fieldCode, method, path string, body any) identityProblem {
	c.t.Helper()
	c.expect(status, code, method, path, body)
	var p identityProblem
	if err := json.Unmarshal([]byte(c.lastError), &p); err != nil {
		c.t.Fatalf("%s %s: problem %s: %v", method, path, c.lastError, err)
	}
	for _, f := range p.Errors {
		if f.Location == field && f.Code == fieldCode {
			return p
		}
	}
	c.t.Fatalf("%s %s: no %s on %s in\n%s", method, path, fieldCode, field, c.lastError)
	return p
}

// identityMember is a user as the member list and detail show them.
type identityMember struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	LoginMethod string `json:"login_method"`
	IdP         *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"idp"`
	MFA         []string   `json:"mfa"`
	Disabled    bool       `json:"disabled"`
	LastLoginAt *time.Time `json:"last_login_at"`
}

func (c *client) member(o, user string) identityMember {
	c.t.Helper()
	var out struct {
		Member identityMember `json:"member"`
	}
	c.must("GET", o+"/members/"+user, nil, &out)
	return out.Member
}

// identityMe is GET /me.
type identityMe struct {
	User struct {
		Username       string `json:"username"`
		TOTPEnabled    bool   `json:"totp_enabled"`
		PasskeyEnabled bool   `json:"passkey_enabled"`
		HasPassword    bool   `json:"has_password"`
		IdP            *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"idp"`
	} `json:"user"`
}

func (c *client) me() identityMe {
	c.t.Helper()
	var out identityMe
	c.must("GET", "/me", nil, &out)
	return out
}

// ---------------------------------------------------------------------------
// A fake OpenID provider: discovery, signing keys, authorization, token and
// userinfo endpoints. ID tokens are signed with go-jose.

// oidcPerson is an account at the identity provider.
type oidcPerson struct {
	Sub           string
	Email         string
	EmailVerified bool
	Name          string
	// EmailInUserinfo leaves the email out of the ID token: only the userinfo
	// endpoint has it, as with some providers.
	EmailInUserinfo bool
	// AuthTime is when the person last authenticated at the provider.
	AuthTime time.Time
}

type oidcGrant struct {
	person                     oidcPerson
	challenge, nonce, redirect string
}

type fakeOIDC struct {
	t        *testing.T
	srv      *httptest.Server
	signer   jose.Signer
	foreign  jose.Signer // another key under the same key id
	jwks     jose.JSONWebKeySet
	clientID string
	secret   string
	callback string

	mu sync.Mutex
	// session is who is logged in at the provider in the browser.
	session       *oidcPerson
	codes         map[string]oidcGrant
	tokens        map[string]oidcPerson
	lastAuthorize url.Values
	// Knobs for failure cases.
	tamper       func(claims map[string]any)
	wrongKey     bool
	ignorePrompt bool // keep the earlier authentication when asked to log in again
}

func newFakeOIDC(t *testing.T, clientID, secret, callback string) *fakeOIDC {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signerFor := func(k *rsa.PrivateKey) jose.Signer {
		s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: k, KeyID: "k1", Algorithm: string(jose.RS256)}},
			(&jose.SignerOptions{}).WithType("JWT"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	f := &fakeOIDC{
		t: t, signer: signerFor(key), foreign: signerFor(other), clientID: clientID, secret: secret, callback: callback,
		jwks:  jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: string(jose.RS256), Use: "sig"}}},
		codes: map[string]oidcGrant{}, tokens: map[string]oidcPerson{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /jwks", f.keys)
	mux.HandleFunc("GET /authorize", f.authorize)
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("GET /userinfo", f.userinfo)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOIDC) issuer() string { return f.srv.URL }

// logIn makes p the person logged in at the provider, authenticated now
// unless p says when.
func (f *fakeOIDC) logIn(p oidcPerson) {
	if p.AuthTime.IsZero() {
		p.AuthTime = time.Now()
	}
	f.mu.Lock()
	f.session = &p
	f.mu.Unlock()
}

// set changes the failure knobs.
func (f *fakeOIDC) set(fn func(f *fakeOIDC)) {
	f.mu.Lock()
	fn(f)
	f.mu.Unlock()
}

// authorizeQuery is the query of the last authorization request.
func (f *fakeOIDC) authorizeQuery() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastAuthorize
}

func oidcJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeOIDC) discovery(w http.ResponseWriter, _ *http.Request) {
	iss := f.issuer()
	oidcJSON(w, http.StatusOK, map[string]any{
		"issuer": iss, "authorization_endpoint": iss + "/authorize", "token_endpoint": iss + "/token",
		"jwks_uri": iss + "/jwks", "userinfo_endpoint": iss + "/userinfo",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"scopes_supported":                      []string{"openid", "profile", "email"},
	})
}

func (f *fakeOIDC) keys(w http.ResponseWriter, _ *http.Request) { oidcJSON(w, http.StatusOK, f.jwks) }

// authorize checks the request like a provider does, then sends the browser
// back to the redirect URI with a code for the logged-in person.
func (f *fakeOIDC) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	switch {
	case q.Get("client_id") != f.clientID:
		http.Error(w, "unknown client "+q.Get("client_id"), http.StatusBadRequest)
		return
	case q.Get("redirect_uri") != f.callback:
		http.Error(w, "unregistered redirect_uri "+q.Get("redirect_uri"), http.StatusBadRequest)
		return
	case q.Get("response_type") != "code" || !slices.Contains(strings.Fields(q.Get("scope")), "openid"):
		http.Error(w, "not an OpenID code flow request", http.StatusBadRequest)
		return
	case q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "":
		http.Error(w, "PKCE with S256 required", http.StatusBadRequest)
		return
	case q.Get("state") == "" || q.Get("nonce") == "":
		http.Error(w, "state and nonce required", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAuthorize = q
	if f.session == nil {
		http.Error(w, "nobody is logged in at the provider", http.StatusUnauthorized)
		return
	}
	if (q.Get("prompt") == "login" || q.Get("max_age") == "0") && !f.ignorePrompt {
		f.session.AuthTime = time.Now()
	}
	code := identityToken()
	f.codes[code] = oidcGrant{person: *f.session, challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), redirect: q.Get("redirect_uri")}
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
}

func oidcError(w http.ResponseWriter, status int, code string) {
	oidcJSON(w, status, map[string]string{"error": code})
}

// token redeems a code: client credentials, redirect URI and PKCE verifier
// must match the authorization request.
func (f *fakeOIDC) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oidcError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	id, secret, basic := r.BasicAuth()
	if basic {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != f.clientID || secret != f.secret {
		oidcError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	code := r.PostForm.Get("code")
	g, found := f.codes[code]
	delete(f.codes, code)
	if r.PostForm.Get("grant_type") != "authorization_code" || !found || r.PostForm.Get("redirect_uri") != g.redirect {
		oidcError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		oidcError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	at := "at-" + identityToken()
	f.tokens[at] = g.person
	atSum := sha256.Sum256([]byte(at))
	now, p := time.Now(), g.person
	claims := map[string]any{
		"iss": f.issuer(), "sub": p.Sub, "aud": f.clientID, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"nonce": g.nonce, "auth_time": p.AuthTime.Unix(), "at_hash": base64.RawURLEncoding.EncodeToString(atSum[:16]),
		"name": p.Name,
	}
	if !p.EmailInUserinfo {
		claims["email"], claims["email_verified"] = p.Email, p.EmailVerified
	}
	if f.tamper != nil {
		f.tamper(claims)
	}
	signer := f.signer
	if f.wrongKey {
		signer = f.foreign
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		f.t.Error(err)
		return
	}
	jws, err := signer.Sign(payload)
	if err != nil {
		f.t.Error(err)
		return
	}
	raw, err := jws.CompactSerialize()
	if err != nil {
		f.t.Error(err)
		return
	}
	oidcJSON(w, http.StatusOK, map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": 300, "id_token": raw})
}

func (f *fakeOIDC) userinfo(w http.ResponseWriter, r *http.Request) {
	at := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	p, ok := f.tokens[at]
	f.mu.Unlock()
	if !ok {
		oidcError(w, http.StatusUnauthorized, "invalid_token")
		return
	}
	oidcJSON(w, http.StatusOK, map[string]any{"sub": p.Sub, "email": p.Email, "email_verified": p.EmailVerified, "name": p.Name})
}

// approve plays the browser at the provider: it opens the authorization URL
// and returns the state and code the provider sends to the console's
// callback page.
func (f *fakeOIDC) approve(authURL string) (state, code string) {
	f.t.Helper()
	if !strings.HasPrefix(authURL, f.issuer()+"/authorize?") {
		f.t.Fatalf("authorization URL %s is not at the provider %s", authURL, f.issuer())
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(authURL)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusFound {
		f.t.Fatalf("authorization request: %d %s", resp.StatusCode, body)
	}
	back := resp.Header.Get("Location")
	if !strings.HasPrefix(back, f.callback+"?") {
		f.t.Fatalf("the provider sent the browser to %s, want the console's callback %s", back, f.callback)
	}
	u, err := url.Parse(back)
	if err != nil {
		f.t.Fatal(err)
	}
	return u.Query().Get("state"), u.Query().Get("code")
}

func identityToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ssoAnswer is the answer of the callback.
type ssoAnswer struct {
	MFARequired bool     `json:"mfa_required"`
	MFAMethods  []string `json:"mfa_methods"`
	Username    string   `json:"username"`
	Redirect    string   `json:"redirect"`
	Reauth      bool     `json:"reauth"`
}

// ssoStart starts a login through a provider, as the login page's button does.
func (c *client) ssoStart(provider, redirect string) string {
	c.t.Helper()
	var out struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	c.must("POST", "/auth/oidc/"+provider+"/start", map[string]string{"redirect": redirect}, &out)
	return out.AuthorizationURL
}

// ssoFinish hands state and code to the server, as the callback page does.
func (c *client) ssoFinish(state, code string) (ssoAnswer, int, string) {
	c.t.Helper()
	var out ssoAnswer
	status, problem := c.do("POST", "/auth/oidc/callback", map[string]string{"state": state, "code": code}, &out)
	return out, status, problem
}

// ssoLogin logs in through the provider and expects success.
func (c *client) ssoLogin(f *fakeOIDC, provider string) ssoAnswer {
	c.t.Helper()
	state, code := f.approve(c.ssoStart(provider, ""))
	out, status, problem := c.ssoFinish(state, code)
	if status >= 400 {
		c.t.Fatalf("single sign-on: %d %s\n%s", status, problem, c.lastError)
	}
	return out
}

// ssoLoginFails logs in through the provider and expects the callback to fail.
func (c *client) ssoLoginFails(f *fakeOIDC, provider string, wantStatus int, wantCode string) {
	c.t.Helper()
	state, code := f.approve(c.ssoStart(provider, ""))
	if _, status, problem := c.ssoFinish(state, code); status != wantStatus || problem != wantCode {
		c.t.Fatalf("single sign-on: got %d %q, want %d %q\n%s", status, problem, wantStatus, wantCode, c.lastError)
	}
}

// identityProvider is a provider in the instance settings.
type identityProvider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Issuer    string `json:"issuer"`
	ClientID  string `json:"client_id"`
	UserCount int    `json:"user_count"`
	Users     []struct {
		Username string `json:"username"`
		Org      *struct {
			Slug string `json:"slug"`
		} `json:"org"`
	} `json:"users"`
}

// connect adds f as an identity provider named name and returns its id.
func (c *client) connect(f *fakeOIDC, name string) string {
	c.t.Helper()
	var p identityProvider
	c.must("POST", "/instance/idps", map[string]string{"name": name, "issuer": f.issuer(), "client_id": f.clientID, "client_secret": f.secret}, &p)
	if p.ID == "" || p.Name != name {
		c.t.Fatalf("created provider = %+v", p)
	}
	return p.ID
}

func (c *client) providers() map[string]identityProvider {
	c.t.Helper()
	var out struct {
		Providers []identityProvider `json:"providers"`
	}
	c.must("GET", "/instance/idps", nil, &out)
	m := map[string]identityProvider{}
	for _, p := range out.Providers {
		m[p.Name] = p
	}
	return m
}

// ---------------------------------------------------------------------------
// An authenticator app.

// totpDevice is an authenticator app holding one secret. It hands out each
// time step's code once, like a user reading a new code.
type totpDevice struct {
	t      *testing.T
	secret string
	used   map[int64]bool
}

// enrolTOTP sets up an authenticator app for c's user.
func (c *client) enrolTOTP() *totpDevice {
	c.t.Helper()
	var start struct {
		Secret string `json:"secret"`
		URI    string `json:"uri"`
	}
	c.must("POST", "/me/totp", nil, &start)
	if start.Secret == "" || !strings.HasPrefix(start.URI, "otpauth://totp/EnvArk:") {
		c.t.Fatalf("authenticator setup = %+v", start)
	}
	d := &totpDevice{t: c.t, secret: start.Secret, used: map[int64]bool{}}
	c.must("POST", "/me/totp/confirm", map[string]string{"code": d.code()}, nil)
	return d
}

func (d *totpDevice) at(step int64) string {
	code, err := totp.GenerateCode(d.secret, time.Unix(step*30, 0))
	if err != nil {
		d.t.Fatal(err)
	}
	return code
}

// code is a code the server accepts for the next few seconds and that this
// device did not hand out before. The server accepts the codes of the
// previous, current and next 30-second step.
func (d *totpDevice) code() string {
	for {
		now := time.Now()
		step := now.Unix() / 30
		if now.Unix()%30 < 27 {
			for _, s := range []int64{step, step + 1, step - 1} {
				if !d.used[s] {
					d.used[s] = true
					return d.at(s)
				}
			}
		}
		time.Sleep(time.Until(time.Unix((step+1)*30, 0)) + 50*time.Millisecond)
	}
}

// wrong is a code the server refuses.
func (d *totpDevice) wrong() string {
	step := time.Now().Unix() / 30
	valid := map[string]bool{}
	for s := step - 2; s <= step+2; s++ {
		valid[d.at(s)] = true
	}
	for n := 0; ; n++ {
		if c := fmt.Sprintf("%06d", (123456+n*7919)%1000000); !valid[c] {
			return c
		}
	}
}

// loginTOTP logs in with a password and an authenticator code.
func (c *client) loginTOTP(user, password string, d *totpDevice) {
	c.t.Helper()
	var out struct {
		MFARequired bool     `json:"mfa_required"`
		MFAMethods  []string `json:"mfa_methods"`
	}
	c.must("POST", "/auth/login", map[string]string{"username": user, "password": password}, &out)
	if !out.MFARequired || !slices.Contains(out.MFAMethods, "totp") {
		c.t.Fatalf("%s: password step = %+v, want a pending authenticator code", user, out)
	}
	c.must("POST", "/auth/login/totp", map[string]string{"code": d.code()}, nil)
}

// passwordStep logs in with a password and expects a second factor to be due.
func (c *client) passwordStep(user, password string, wantMethods ...string) {
	c.t.Helper()
	var out struct {
		MFARequired bool     `json:"mfa_required"`
		MFAMethods  []string `json:"mfa_methods"`
	}
	c.must("POST", "/auth/login", map[string]string{"username": user, "password": password}, &out)
	if !out.MFARequired || !slices.Equal(out.MFAMethods, wantMethods) {
		c.t.Fatalf("%s: password step = %+v, want second factors %v", user, out, wantMethods)
	}
	c.expect(http.StatusUnauthorized, "mfa_required", "GET", "/me", nil)
}

// ---------------------------------------------------------------------------
// A software Passkey: one P-256 key with a signature counter.

type softPasskey struct {
	key        *ecdsa.PrivateKey
	id         []byte
	counter    uint32
	origin     string
	userHandle []byte
}

func newSoftPasskey(t *testing.T, origin string) *softPasskey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &softPasskey{key: key, id: id, origin: origin}
}

// passkeyCreation is the part of PublicKeyCredentialCreationOptions the
// authenticator reads.
type passkeyCreation struct {
	Challenge string `json:"challenge"`
	RP        struct {
		ID string `json:"id"`
	} `json:"rp"`
	User struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"user"`
	Exclude []struct {
		ID string `json:"id"`
	} `json:"excludeCredentials"`
	Attestation string `json:"attestation"`
}

// passkeyRequest is the part of PublicKeyCredentialRequestOptions the
// authenticator reads.
type passkeyRequest struct {
	Challenge string `json:"challenge"`
	RPID      string `json:"rpId"`
	Allow     []struct {
		ID string `json:"id"`
	} `json:"allowCredentials"`
}

func (a *softPasskey) clientData(typ protocol.CeremonyType, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	return b
}

func (a *softPasskey) authData(rpID string, flags protocol.AuthenticatorFlags, attested []byte) []byte {
	rp := sha256.Sum256([]byte(rpID))
	out := append(rp[:], byte(flags))
	out = binary.BigEndian.AppendUint32(out, a.counter)
	return append(out, attested...)
}

func (a *softPasskey) credential() protocol.PublicKeyCredential {
	return protocol.PublicKeyCredential{
		Credential: protocol.Credential{ID: base64.RawURLEncoding.EncodeToString(a.id), Type: "public-key"},
		RawID:      a.id,
	}
}

// create answers navigator.credentials.create with a "none" attestation.
func (a *softPasskey) create(t *testing.T, o passkeyCreation) json.RawMessage {
	t.Helper()
	uh, err := base64.RawURLEncoding.DecodeString(o.User.ID)
	if err != nil {
		t.Fatalf("user handle %q: %v", o.User.ID, err)
	}
	a.userHandle = uh
	cose, err := webauthncbor.Marshal(webauthncose.EC2PublicKeyData{
		PublicKeyData: webauthncose.PublicKeyData{KeyType: int64(webauthncose.EllipticKey), Algorithm: int64(webauthncose.AlgES256)},
		Curve:         int64(webauthncose.P256),
		XCoord:        a.key.PublicKey.X.FillBytes(make([]byte, 32)),
		YCoord:        a.key.PublicKey.Y.FillBytes(make([]byte, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	attested := make([]byte, 16) // AAGUID of zeros
	attested = binary.BigEndian.AppendUint16(attested, uint16(len(a.id)))
	attested = append(attested, a.id...)
	attested = append(attested, cose...)
	ad := a.authData(o.RP.ID, protocol.FlagUserPresent|protocol.FlagUserVerified|protocol.FlagAttestedCredentialData, attested)
	att, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": ad})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(protocol.CredentialCreationResponse{
		PublicKeyCredential: a.credential(),
		AttestationResponse: protocol.AuthenticatorAttestationResponse{
			AuthenticatorResponse: protocol.AuthenticatorResponse{ClientDataJSON: a.clientData(protocol.CreateCeremony, o.Challenge)},
			AttestationObject:     att,
			Transports:            []string{"internal"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// get answers navigator.credentials.get, signing with the current counter.
func (a *softPasskey) get(t *testing.T, o passkeyRequest) json.RawMessage {
	t.Helper()
	cd := a.clientData(protocol.AssertCeremony, o.Challenge)
	ad := a.authData(o.RPID, protocol.FlagUserPresent|protocol.FlagUserVerified, nil)
	h := sha256.Sum256(cd)
	digest := sha256.Sum256(append(slices.Clone(ad), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(protocol.CredentialAssertionResponse{
		PublicKeyCredential: a.credential(),
		AssertionResponse: protocol.AuthenticatorAssertionResponse{
			AuthenticatorResponse: protocol.AuthenticatorResponse{ClientDataJSON: cd},
			AuthenticatorData:     ad, Signature: sig, UserHandle: a.userHandle,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// forged is a copy of a that signs with another key.
func (a *softPasskey) forged(t *testing.T) *softPasskey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := *a
	f.key = key
	return &f
}

// registrationOptions starts binding a Passkey.
func (c *client) registrationOptions() passkeyCreation {
	c.t.Helper()
	var out struct {
		Options passkeyCreation `json:"options"`
	}
	c.must("POST", "/me/passkeys/start", nil, &out)
	return out.Options
}

// requestOptions starts a Passkey assertion at path (login or reauth).
func (c *client) requestOptions(path string) passkeyRequest {
	c.t.Helper()
	var out struct {
		Options passkeyRequest `json:"options"`
	}
	c.must("POST", path, nil, &out)
	return out.Options
}

// bindPasskey binds a as a Passkey of c's user and returns its id.
func (c *client) bindPasskey(a *softPasskey, name string) string {
	c.t.Helper()
	var out struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	c.must("POST", "/me/passkeys", map[string]any{"name": name, "credential": a.create(c.t, c.registrationOptions())}, &out)
	if out.ID == "" || out.Name != name {
		c.t.Fatalf("bound passkey = %+v", out)
	}
	return out.ID
}

// ---------------------------------------------------------------------------

func TestIntegrationIdentityProviders(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	anon := newClient(t, env.srv)

	// With a public address the login page offers Passkeys; no provider yet.
	var offered struct {
		Password  bool `json:"password"`
		Passkey   bool `json:"passkey"`
		Providers []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"providers"`
	}
	anon.must("GET", "/auth/providers", nil, &offered)
	if !offered.Password || !offered.Passkey || len(offered.Providers) != 0 {
		t.Fatalf("login options = %+v", offered)
	}
	var list struct {
		CallbackURL string `json:"callback_url"`
	}
	alice.must("GET", "/instance/idps", nil, &list)
	if list.CallbackURL != env.callbackURL() {
		t.Fatalf("callback URL = %q, want %q", list.CallbackURL, env.callbackURL())
	}

	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	form := func(name, issuer, secret string) map[string]string {
		return map[string]string{"name": name, "issuer": issuer, "client_id": idp.clientID, "client_secret": secret}
	}
	// The connection test runs before saving and names the field at fault.
	alice.expectField(http.StatusUnprocessableEntity, "idp_check_failed", "body.client_secret", "invalid_client",
		"POST", "/instance/idps", form("Authentik", idp.issuer(), "wrong"))
	p := alice.expectField(http.StatusUnprocessableEntity, "idp_check_failed", "body.issuer", "issuer_mismatch",
		"POST", "/instance/idps", form("Authentik", idp.issuer()+"/", idp.secret))
	if p.Errors[0].Value != idp.issuer() {
		t.Fatalf("issuer mismatch shows %v, want the issuer the provider declares", p.Errors[0].Value)
	}
	alice.expectField(http.StatusUnprocessableEntity, "idp_check_failed", "body.issuer", "discovery_status",
		"POST", "/instance/idps", form("Authentik", idp.issuer()+"/missing", idp.secret))
	alice.expectField(http.StatusUnprocessableEntity, "idp_check_failed", "body.issuer", "discovery_unreachable",
		"POST", "/instance/idps", form("Authentik", "http://127.0.0.1:1", idp.secret))
	// Issuers must be https, except on this machine.
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.issuer", "invalid_issuer",
		"POST", "/instance/idps", form("Authentik", "http://idp.example.com", idp.secret))
	if n := len(alice.providers()); n != 0 {
		t.Fatalf("%d providers saved by failed checks", n)
	}

	id := alice.connect(idp, "Authentik")
	alice.expect(http.StatusConflict, "name_taken", "POST", "/instance/idps", form("authentik", idp.issuer(), idp.secret))
	// Changing the provider without a secret keeps the stored one, which the check uses.
	alice.must("PUT", "/instance/idps/"+id, map[string]string{"name": "Authentik", "issuer": idp.issuer(), "client_id": idp.clientID}, nil)
	alice.expectField(http.StatusUnprocessableEntity, "idp_check_failed", "body.client_secret", "invalid_client",
		"PUT", "/instance/idps/"+id, form("Authentik", idp.issuer(), "wrong"))

	anon.must("GET", "/auth/providers", nil, &offered)
	if len(offered.Providers) != 1 || offered.Providers[0].ID != id || offered.Providers[0].Name != "Authentik" {
		t.Fatalf("login page providers = %+v", offered.Providers)
	}

	// Identity providers belong to the instance settings: organization
	// members cannot see or change them.
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": identityPW, "email": "bob@example.com"}, nil)
	bob := env.browser(t, "bob", identityPW)
	bob.expect(http.StatusForbidden, "forbidden", "GET", "/instance/idps", nil)
	bob.expect(http.StatusForbidden, "forbidden", "POST", "/instance/idps", form("Other", idp.issuer(), idp.secret))
	bob.expect(http.StatusForbidden, "forbidden", "DELETE", "/instance/idps/"+id, nil)

	// Adding a user who logs in through the provider: an email, no password.
	sso := func(username, email string) map[string]any {
		return map[string]any{"username": username, "email": email, "login_method": "sso", "idp": id}
	}
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "email_required", "POST", o+"/members", sso("carol", ""))
	withPassword := sso("carol", "carol@example.com")
	withPassword["password"] = identityPW
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.password", "password_not_allowed", "POST", o+"/members", withPassword)
	unknown := sso("carol", "carol@example.com")
	unknown["idp"] = "0193a000-0000-7000-8000-00000000a001"
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.idp", "idp_not_found", "POST", o+"/members", unknown)

	var carol identityMember
	alice.must("POST", o+"/members", sso("carol", "carol@example.com"), &carol)
	if carol.LoginMethod != "sso" || carol.IdP == nil || carol.IdP.ID != id || carol.IdP.Name != "Authentik" {
		t.Fatalf("carol = %+v", carol)
	}
	// Two users waiting for the same email would both be passed over.
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "email_taken", "POST", o+"/members", sso("carol2", "Carol@Example.com"))

	got := alice.providers()["Authentik"]
	if got.UserCount != 1 || len(got.Users) != 1 || got.Users[0].Username != "carol" || got.Users[0].Org == nil || "/orgs/"+got.Users[0].Org.Slug != o {
		t.Fatalf("provider = %+v", got)
	}

	// Changes to identity providers go to 实例审计, not to the
	// organization's audit log.
	for _, action := range []string{"idp.create", "idp.update"} {
		if events := auditEvents(alice, "/instance/audit", action); len(events) != 1 || events[0].Actor != "alice" || events[0].Resource != "Authentik" {
			t.Fatalf("%s events = %+v", action, events)
		}
		if events := auditEvents(alice, o+"/audit", action); len(events) != 0 {
			t.Fatalf("%s events in the organization's log = %+v", action, events)
		}
	}
}

func TestIntegrationIdentityWithoutPublicURL(t *testing.T) {
	srv := testServer(t) // no ENVARK_PUBLIC_URL
	alice := newClient(t, srv)
	var kit struct {
		SetupID string `json:"setup_id"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	alice.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": identityPW},
	}, nil)
	alice.login("alice", identityPW)

	// Neither single sign-on nor Passkeys are offered.
	var offered struct {
		Passkey   bool  `json:"passkey"`
		Providers []any `json:"providers"`
	}
	newClient(t, srv).must("GET", "/auth/providers", nil, &offered)
	if offered.Passkey || len(offered.Providers) != 0 {
		t.Fatalf("login options = %+v", offered)
	}
	var list map[string]any
	alice.must("GET", "/instance/idps", nil, &list)
	if _, ok := list["callback_url"]; ok {
		t.Fatalf("a callback URL without a public address: %v", list)
	}
	alice.expect(http.StatusConflict, "sso_unavailable", "POST", "/instance/idps",
		map[string]string{"name": "Authentik", "issuer": "https://idp.example.com", "client_id": "envark", "client_secret": "s3cret"})
	alice.expect(http.StatusConflict, "sso_unavailable", "POST", "/auth/oidc/0193a000-0000-7000-8000-00000000a001/start", map[string]string{})
	alice.expect(http.StatusConflict, "passkey_unavailable", "POST", "/me/passkeys/start", nil)
	alice.expect(http.StatusConflict, "passkey_unavailable", "POST", "/auth/reauth/passkey/start", nil)
}

func TestIntegrationIdentitySSOLogin(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	addSSO := func(username, email string) {
		alice.must("POST", o+"/members", map[string]any{"username": username, "email": email, "login_method": "sso", "idp": id}, nil)
	}
	addSSO("carol", "carol@example.com")
	addSSO("dave", "dave@example.com")
	// erin is a local account with an email; single sign-on never reaches it.
	alice.must("POST", o+"/members", map[string]any{"username": "erin", "password": identityPW, "email": "erin@example.com"}, nil)
	carolAtIdP := oidcPerson{Sub: "u-carol", Email: "carol@example.com", EmailVerified: true, Name: "Carol"}

	browser := newClient(t, env.srv)
	browser.expect(http.StatusNotFound, "not_found", "POST", "/auth/oidc/0193a000-0000-7000-8000-00000000a001/start", map[string]string{})

	// An email the provider has not verified matches nobody.
	unverified := carolAtIdP
	unverified.EmailVerified = false
	idp.logIn(unverified)
	browser.ssoLoginFails(idp, id, http.StatusForbidden, "sso_no_account")

	// The ID token must carry this login's nonce, be issued to EnvArk by the
	// provider, be signed with its key and be unexpired.
	idp.logIn(carolAtIdP)
	for name, tamper := range map[string]func(claims map[string]any){
		"nonce":    func(c map[string]any) { c["nonce"] = "another login" },
		"audience": func(c map[string]any) { c["aud"] = "another-client" },
		"issuer":   func(c map[string]any) { c["iss"] = "https://evil.example" },
		"expiry":   func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() },
		"at_hash":  func(c map[string]any) { c["at_hash"] = "AAAAAAAAAAAAAAAAAAAAAA" },
		"key":      nil, // the claims are right, the signature is by another key
	} {
		idp.set(func(f *fakeOIDC) { f.tamper, f.wrongKey = tamper, tamper == nil })
		c := newClient(t, env.srv)
		state, code := idp.approve(c.ssoStart(id, ""))
		if _, status, problem := c.ssoFinish(state, code); status != http.StatusUnauthorized || problem != "sso_failed" {
			t.Fatalf("ID token with a wrong %s: %d %s", name, status, problem)
		}
	}
	idp.set(func(f *fakeOIDC) { f.tamper, f.wrongKey = nil, false })

	// The state must be one this browser started.
	state, code := idp.approve(browser.ssoStart(id, "/o/acme/projects"))
	if _, status, problem := browser.ssoFinish("not-the-state", code); status != http.StatusBadRequest || problem != "sso_state_invalid" {
		t.Fatalf("unknown state: %d %s", status, problem)
	}
	other := newClient(t, env.srv)
	otherState, otherCode := idp.approve(other.ssoStart(id, ""))
	if _, status, problem := browser.ssoFinish(otherState, otherCode); status != http.StatusBadRequest || problem != "sso_state_invalid" {
		t.Fatalf("state of another browser: %d %s", status, problem)
	}

	// The first login links carol by the verified email.
	res, status, problem := browser.ssoFinish(state, code)
	if status != http.StatusOK {
		t.Fatalf("callback: %d %s\n%s", status, problem, browser.lastError)
	}
	if res.Username != "carol" || res.MFARequired || res.Redirect != "/o/acme/projects" || res.Reauth {
		t.Fatalf("callback = %+v", res)
	}
	me := browser.me()
	if me.User.Username != "carol" || me.User.HasPassword || me.User.IdP == nil || me.User.IdP.Name != "Authentik" {
		t.Fatalf("/me = %+v", me)
	}
	if m := alice.member(o, "carol"); m.LastLoginAt == nil {
		t.Fatal("the login through the provider was not recorded")
	}
	// A state is used once.
	if _, status, problem := browser.ssoFinish(state, code); status != http.StatusBadRequest || problem != "sso_state_invalid" {
		t.Fatalf("replayed state: %d %s", status, problem)
	}

	// From now on carol is known by her subject: a new email does not matter,
	// and another identity with her email is nobody.
	moved := carolAtIdP
	moved.Email = "carol@new.example"
	idp.logIn(moved)
	if res := newClient(t, env.srv).ssoLogin(idp, id); res.Username != "carol" {
		t.Fatalf("carol with a new email logged in as %q", res.Username)
	}
	idp.logIn(oidcPerson{Sub: "u-mallory", Email: "carol@example.com", EmailVerified: true})
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_no_account")
	// A local account is never reached through single sign-on.
	idp.logIn(oidcPerson{Sub: "u-erin", Email: "erin@example.com", EmailVerified: true})
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_no_account")
	// Some providers put the email in the userinfo response only.
	idp.logIn(oidcPerson{Sub: "u-dave", Email: "dave@example.com", EmailVerified: true, EmailInUserinfo: true})
	if res := newClient(t, env.srv).ssoLogin(idp, id); res.Username != "dave" {
		t.Fatalf("dave logged in as %q", res.Username)
	}
	// Only paths on this site are kept as the place to return to.
	idp.logIn(carolAtIdP)
	c := newClient(t, env.srv)
	state, code = idp.approve(c.ssoStart(id, "//evil.example/x"))
	if res, status, _ := c.ssoFinish(state, code); status != http.StatusOK || res.Redirect != "" {
		t.Fatalf("redirect to another site kept: %d %+v", status, res)
	}

	// A disabled user cannot log in through the provider either.
	alice.must("POST", o+"/members/carol/disable", nil, nil)
	browser.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "account_disabled")
	alice.must("POST", o+"/members/carol/enable", nil, nil)

	// With a second factor bound, the provider's answer is not enough.
	carol := newClient(t, env.srv)
	carol.ssoLogin(idp, id)
	device := carol.enrolTOTP()
	carol = newClient(t, env.srv)
	if res := carol.ssoLogin(idp, id); !res.MFARequired || !slices.Equal(res.MFAMethods, []string{"totp"}) {
		t.Fatalf("callback with a second factor = %+v", res)
	}
	carol.expect(http.StatusUnauthorized, "mfa_required", "GET", "/me", nil)
	carol.must("POST", "/auth/login/totp", map[string]string{"code": device.code()}, nil)
	if carol.me().User.Username != "carol" {
		t.Fatal("carol is not logged in after the second factor")
	}

	// Without a password, carol confirms her identity at the provider again.
	env.staleVerification(carol)
	carol.expect(http.StatusForbidden, "reauth_required", "DELETE", "/me/totp", nil)
	carol.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth", map[string]string{"password": identityPW})
	reauth := func() string {
		var out struct {
			AuthorizationURL string `json:"authorization_url"`
		}
		carol.must("POST", "/auth/oidc/reauth", map[string]string{"redirect": "/settings/profile"}, &out)
		return out.AuthorizationURL
	}
	// A provider that does not authenticate her again is not enough.
	stale := carolAtIdP
	stale.AuthTime = time.Now().Add(-time.Hour)
	idp.logIn(stale)
	idp.set(func(f *fakeOIDC) { f.ignorePrompt = true })
	state, code = idp.approve(reauth())
	if q := idp.authorizeQuery(); q.Get("prompt") != "login" || q.Get("max_age") != "0" {
		t.Fatalf("reauth did not ask the provider to authenticate again: %v", q)
	}
	if _, status, problem := carol.ssoFinish(state, code); status != http.StatusUnauthorized || problem != "invalid_credentials" {
		t.Fatalf("reauth with an old authentication: %d %s", status, problem)
	}
	idp.set(func(f *fakeOIDC) { f.ignorePrompt = false })
	// Another identity at the provider does not confirm carol.
	idp.logIn(oidcPerson{Sub: "u-dave", Email: "dave@example.com", EmailVerified: true})
	state, code = idp.approve(reauth())
	if _, status, problem := carol.ssoFinish(state, code); status != http.StatusUnauthorized || problem != "invalid_credentials" {
		t.Fatalf("reauth by another identity: %d %s", status, problem)
	}
	carol.expect(http.StatusForbidden, "reauth_required", "DELETE", "/me/totp", nil)

	idp.logIn(stale) // logged in an hour ago; the provider asks her again
	session := carol.cookieValue(auth.CookieName)
	state, code = idp.approve(reauth())
	res, status, problem = carol.ssoFinish(state, code)
	if status != http.StatusOK || !res.Reauth || res.Username != "carol" || res.Redirect != "/settings/profile" {
		t.Fatalf("reauth: %d %s %+v\n%s", status, problem, res, carol.lastError)
	}
	if carol.cookieValue(auth.CookieName) != session {
		t.Fatal("reauth replaced the session")
	}
	carol.must("DELETE", "/me/totp", nil, nil)

	// Users with a password confirm with it instead.
	erin := env.browser(t, "erin", identityPW)
	erin.expect(http.StatusConflict, "conflict", "POST", "/auth/oidc/reauth", map[string]string{})

	// A user of a provider cannot set a password to log in around it.
	carol.expect(http.StatusConflict, "password_managed_by_idp", "POST", "/me/password", map[string]string{"current": "", "new": identityPW})
	// Nor does a password stored anyway let them in: their password login fails,
	// and so does a password reauth.
	hash, err := auth.HashPassword(identityPW)
	if err != nil {
		t.Fatal(err)
	}
	carolID, err := env.deps.DB.GetUserByUsername(t.Context(), "carol")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.deps.DB.SetUserPassword(t.Context(), gen.SetUserPasswordParams{ID: carolID.ID, PasswordHash: &hash}); err != nil {
		t.Fatal(err)
	}
	newClient(t, env.srv).expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login",
		map[string]string{"username": "carol", "password": identityPW})
	// Removing the provider leaves its users unable to log in at all.
	alice.must("DELETE", "/instance/idps/"+id, nil, nil)
	newClient(t, env.srv).expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login",
		map[string]string{"username": "carol", "password": identityPW})
}

// cliLogin logs a command-line device in as the user of browser and returns
// its access token.
func cliLogin(t *testing.T, srv *httptest.Server, browser *client) string {
	t.Helper()
	device := newClient(t, srv)
	var start struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	device.must("POST", "/auth/cli/device", map[string]string{"device_name": "laptop"}, &start)
	browser.must("POST", "/auth/cli/requests/"+start.UserCode+"/allow", nil, nil)
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	device.must("POST", "/auth/cli/token", map[string]string{"device_code": start.DeviceCode}, &tok)
	return tok.AccessToken
}

func TestIntegrationIdentityLoginMethod(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	idpA := newFakeOIDC(t, "envark-a", "secret-a", env.callbackURL())
	idpB := newFakeOIDC(t, "envark-b", "secret-b", env.callbackURL())
	a, b := alice.connect(idpA, "Authentik"), alice.connect(idpB, "Keycloak")
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": identityPW, "email": "bob@example.com"}, nil)
	alice.must("POST", o+"/members", map[string]any{"username": "olga", "password": identityPW, "roles": []string{"org_admin"}}, nil)
	alice.must("POST", o+"/members", map[string]any{"username": "nina", "password": identityPW}, nil)
	toSSO := func(idp string) map[string]string { return map[string]string{"login_method": "sso", "idp": idp} }
	toLocal := func(password string) map[string]string {
		return map[string]string{"login_method": "local", "password": password}
	}
	method := o + "/members/%s/login-method"
	put := func(c *client, user string, body any) identityMember {
		t.Helper()
		var out identityMember
		c.must("PUT", fmt.Sprintf(method, user), body, &out)
		return out
	}

	// Who may change whose login method.
	olga := env.browser(t, "olga", identityPW)
	bob := env.browser(t, "bob", identityPW)
	alice.expect(http.StatusConflict, "self_not_allowed", "PUT", fmt.Sprintf(method, "alice"), toSSO(a))
	olga.expect(http.StatusConflict, "self_not_allowed", "PUT", fmt.Sprintf(method, "olga"), toSSO(a))
	olga.expect(http.StatusForbidden, "forbidden", "PUT", fmt.Sprintf(method, "alice"), toLocal("another horse battery"))
	bob.expect(http.StatusForbidden, "forbidden", "PUT", fmt.Sprintf(method, "nina"), toLocal("another horse battery"))
	alice.expect(http.StatusNotFound, "not_found", "PUT", fmt.Sprintf(method, "nobody"), toSSO(a))
	alice.expect(http.StatusConflict, "login_method_unchanged", "PUT", fmt.Sprintf(method, "bob"), toLocal("another horse battery"))
	alice.expect(http.StatusConflict, "email_required", "PUT", fmt.Sprintf(method, "nina"), toSSO(a))
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.password", "password_not_allowed",
		"PUT", fmt.Sprintf(method, "bob"), map[string]string{"login_method": "sso", "idp": a, "password": identityPW})

	// local → Authentik. Every login of bob ends; his password is gone.
	device := bob.enrolTOTP()
	bob = newClient(t, env.srv)
	bob.loginTOTP("bob", identityPW, device)
	cli := cliLogin(t, env.srv, bob)
	cliClient := func() *client { c := newClient(t, env.srv); c.http.Transport = bearer{token: cli}; return c }
	cliClient().must("GET", "/auth/cli/whoami", nil, nil)

	m := put(olga, "bob", toSSO(a))
	if m.LoginMethod != "sso" || m.IdP == nil || m.IdP.Name != "Authentik" {
		t.Fatalf("bob after the change = %+v", m)
	}
	// Two-step verification stays.
	if !slices.Equal(m.MFA, []string{"totp"}) {
		t.Fatalf("bob's second factors after the change = %v", m.MFA)
	}
	bob.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	cliClient().expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/cli/whoami", nil)
	newClient(t, env.srv).expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "bob", "password": identityPW})
	alice.expect(http.StatusConflict, "login_method_unchanged", "PUT", fmt.Sprintf(method, "bob"), toSSO(a))

	// The first login through Authentik links bob by email, then asks for his code.
	bobAtA := oidcPerson{Sub: "a-bob", Email: "bob@example.com", EmailVerified: true}
	idpA.logIn(bobAtA)
	bob = newClient(t, env.srv)
	if res := bob.ssoLogin(idpA, a); res.Username != "bob" || !res.MFARequired {
		t.Fatalf("bob through Authentik = %+v", res)
	}
	bob.must("POST", "/auth/login/totp", map[string]string{"code": device.code()}, nil)

	// Authentik → Keycloak: Authentik no longer logs bob in; Keycloak links him again by email.
	put(alice, "bob", toSSO(b))
	bob.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	newClient(t, env.srv).ssoLoginFails(idpA, a, http.StatusForbidden, "sso_no_account")
	idpB.logIn(oidcPerson{Sub: "kc-1234", Email: "BOB@example.com", EmailVerified: true})
	bob = newClient(t, env.srv)
	if res := bob.ssoLogin(idpB, b); res.Username != "bob" {
		t.Fatalf("bob through Keycloak = %+v", res)
	}

	// Back to Authentik: the old link is gone, the next login links him again.
	put(alice, "bob", toSSO(a))
	newClient(t, env.srv).ssoLoginFails(idpB, b, http.StatusForbidden, "sso_no_account")
	idpA.logIn(oidcPerson{Sub: "a-bob-2", Email: "bob@example.com", EmailVerified: true})
	if res := newClient(t, env.srv).ssoLogin(idpA, a); res.Username != "bob" {
		t.Fatalf("bob back through Authentik = %+v", res)
	}

	// Authentik → local with a new initial password.
	m = put(alice, "bob", toLocal("brand new horse battery"))
	if m.LoginMethod != "local" || m.IdP != nil {
		t.Fatalf("bob after switching to local = %+v", m)
	}
	newClient(t, env.srv).ssoLoginFails(idpA, a, http.StatusForbidden, "sso_no_account")
	newClient(t, env.srv).passwordStep("bob", "brand new horse battery", "totp")

	var events struct {
		Events []struct {
			Resource string         `json:"resource"`
			Detail   map[string]any `json:"detail"`
		} `json:"events"`
	}
	alice.must("GET", o+"/audit?action=member.login_method_change", nil, &events)
	if len(events.Events) != 4 {
		t.Fatalf("%d login method changes audited, want 4", len(events.Events))
	}
	first, last := events.Events[3].Detail, events.Events[0].Detail // newest first
	if first["from_method"] != "local" || first["to_method"] != "sso" || first["to_idp"] != "Authentik" ||
		last["from_method"] != "sso" || last["from_idp"] != "Authentik" || last["to_method"] != "local" {
		t.Fatalf("audit details: first %v, last %v", first, last)
	}

	// A provider user still waiting for the first login keeps the email.
	alice.must("POST", o+"/members", map[string]any{"username": "carol", "email": "carol@example.com", "login_method": "sso", "idp": a}, nil)
	alice.must("POST", o+"/members", map[string]any{"username": "dave", "password": identityPW, "email": "Carol@example.com"}, nil)
	alice.expect(http.StatusConflict, "email_taken", "PUT", fmt.Sprintf(method, "dave"), toSSO(a))

	// A disabled user can be switched and stays disabled.
	alice.must("POST", o+"/members/dave/disable", nil, nil)
	if m := put(alice, "dave", toSSO(b)); !m.Disabled || m.LoginMethod != "sso" {
		t.Fatalf("disabled dave after the change = %+v", m)
	}
	idpB.logIn(oidcPerson{Sub: "kc-dave", Email: "carol@example.com", EmailVerified: true})
	newClient(t, env.srv).ssoLoginFails(idpB, b, http.StatusForbidden, "account_disabled")
	put(alice, "bob", toSSO(b))
	// An organization administrator adds frank with Keycloak, picked from the
	// login page's provider list as the console does; frank then logs in
	// through Keycloak in a browser and on the command line.
	var offered struct {
		Providers []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"providers"`
	}
	olga.must("GET", "/auth/providers", nil, &offered)
	keycloak := ""
	for _, p := range offered.Providers {
		if p.Name == "Keycloak" {
			keycloak = p.ID
		}
	}
	if keycloak != b {
		t.Fatalf("login page providers = %+v", offered.Providers)
	}
	olga.must("POST", o+"/members", map[string]any{"username": "frank", "email": "frank@example.com", "login_method": "sso", "idp": keycloak}, nil)
	idpB.logIn(oidcPerson{Sub: "kc-frank", Email: "frank@example.com", EmailVerified: true})
	frank := newClient(t, env.srv)
	frank.ssoLogin(idpB, b)
	frankCLI := newClient(t, env.srv)
	frankCLI.http.Transport = bearer{token: cliLogin(t, env.srv, frank)}
	frankCLI.must("GET", "/auth/cli/whoami", nil, nil)

	// Removing a provider lists its users first, and needs a recent verification.
	got := alice.providers()["Keycloak"]
	var users []string
	for _, u := range got.Users {
		users = append(users, u.Username)
		if u.Org == nil || "/orgs/"+u.Org.Slug != o {
			t.Fatalf("Keycloak user %s without the organization: %+v", u.Username, u)
		}
	}
	if got.UserCount != 3 || !slices.Equal(users, []string{"bob", "dave", "frank"}) {
		t.Fatalf("Keycloak lists %v (%d users)", users, got.UserCount)
	}
	// frank is an organization administrator through Keycloak only.
	var frankID struct {
		Member struct {
			ID string `json:"id"`
		} `json:"member"`
	}
	alice.must("GET", o+"/members/frank", nil, &frankID)
	alice.must("POST", o+"/role-bindings", map[string]any{"role": "org_admin", "subject_type": "user", "subject_id": frankID.Member.ID}, nil)
	org, err := env.deps.DB.GetOrgBySlug(t.Context(), strings.TrimPrefix(o, "/orgs/"))
	if err != nil {
		t.Fatal(err)
	}
	adminsBefore, err := env.deps.DB.CountActiveOrgAdmins(t.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.staleVerification(alice)
	alice.expect(http.StatusForbidden, "reauth_required", "DELETE", "/instance/idps/"+b, nil)
	alice.must("POST", "/auth/reauth", map[string]string{"password": identityPW}, nil)
	alice.must("DELETE", "/instance/idps/"+b, nil, nil)
	// Without a login method frank no longer counts as an administrator who can log in.
	if after, err := env.deps.DB.CountActiveOrgAdmins(t.Context(), org.ID); err != nil || after != adminsBefore-1 {
		t.Fatalf("organization administrators who can log in: %d before, %d after (%v)", adminsBefore, after, err)
	}

	// Its users keep their accounts but cannot log in until they get another
	// login method; logins they still have end, as on a login method change.
	if m := alice.member(o, "bob"); m.LoginMethod != "none" || m.IdP != nil {
		t.Fatalf("bob after removing Keycloak = %+v", m)
	}
	frank.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	frankCLI.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/cli/whoami", nil)
	alice.me() // the administrator who removed it stays logged in
	newClient(t, env.srv).expect(http.StatusNotFound, "not_found", "POST", "/auth/oidc/"+b+"/start", map[string]string{})
	if _, ok := alice.providers()["Keycloak"]; ok {
		t.Fatal("Keycloak is still listed")
	}
	put(alice, "bob", toLocal("third horse battery"))
	newClient(t, env.srv).passwordStep("bob", "third horse battery", "totp")

	// Only an organization administrator changes an organization
	// administrator's login method, held directly (olga) or through a user
	// group (gus). hugo edits users through a custom role and could otherwise
	// set a password he knows on their accounts.
	var role struct {
		ID string `json:"id"`
	}
	alice.must("POST", o+"/roles", map[string]any{"name": "user admins", "permissions": map[string]any{
		"groups": map[string]string{}, "items": map[string]string{"members.users": "edit"},
	}}, &role)
	alice.must("POST", o+"/members", map[string]any{"username": "hugo", "password": identityPW, "roles": []string{role.ID}}, nil)
	alice.must("POST", o+"/members", map[string]any{"username": "gus", "password": identityPW, "email": "gus@example.com"}, nil)
	var admins struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	alice.must("POST", o+"/groups", map[string]any{"name": "admins", "members": []string{"gus"}}, &admins)
	alice.must("POST", o+"/role-bindings", map[string]string{"role": "org_admin", "subject_type": "group", "subject_id": admins.Group.ID}, nil)
	hugo := env.browser(t, "hugo", identityPW)
	hugo.expect(http.StatusForbidden, "forbidden", "PUT", fmt.Sprintf(method, "olga"), toLocal("hugo knows this one"))
	hugo.expect(http.StatusForbidden, "forbidden", "PUT", fmt.Sprintf(method, "gus"), toSSO(a))
	if m := alice.member(o, "gus"); m.LoginMethod != "local" {
		t.Fatalf("gus after hugo's refused change = %+v", m)
	}
	// He still changes users who are not organization administrators.
	if m := put(hugo, "bob", toSSO(a)); m.LoginMethod != "sso" || m.IdP == nil || m.IdP.Name != "Authentik" {
		t.Fatalf("bob after hugo's change = %+v", m)
	}

	// A change needs a verification within the last ten minutes. A refused
	// caller is refused before being asked to verify.
	env.staleVerification(hugo)
	hugo.expect(http.StatusForbidden, "forbidden", "PUT", fmt.Sprintf(method, "gus"), toSSO(a))
	hugo.expect(http.StatusForbidden, "reauth_required", "PUT", fmt.Sprintf(method, "bob"), toLocal("fourth horse battery"))
	if m := alice.member(o, "bob"); m.LoginMethod != "sso" {
		t.Fatalf("bob after hugo's change without a recent verification = %+v", m)
	}
	env.staleVerification(olga)
	olga.expect(http.StatusForbidden, "reauth_required", "PUT", fmt.Sprintf(method, "gus"), toSSO(a))
	if m := alice.member(o, "gus"); m.LoginMethod != "local" {
		t.Fatalf("gus before olga verified again = %+v", m)
	}
	olga.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth", map[string]string{"password": "wrong horse battery"})
	olga.expect(http.StatusForbidden, "reauth_required", "PUT", fmt.Sprintf(method, "gus"), toSSO(a))
	olga.must("POST", "/auth/reauth", map[string]string{"password": identityPW}, nil)
	if m := put(olga, "gus", toSSO(a)); m.LoginMethod != "sso" || m.IdP == nil || m.IdP.Name != "Authentik" {
		t.Fatalf("gus after olga's change = %+v", m)
	}
}

// Removing a provider must leave the instance and each organization of its
// users an administrator who can log in.
func TestIntegrationIdentityProviderRemovalKeepsAdmins(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	alice.must("POST", o+"/members", map[string]any{"username": "carol", "email": "carol@example.com", "login_method": "sso", "idp": id}, nil)
	idp.logIn(oidcPerson{Sub: "u-carol", Email: "carol@example.com", EmailVerified: true})
	carol := newClient(t, env.srv)
	carol.ssoLogin(idp, id)

	var detail struct {
		Member struct {
			ID    string `json:"id"`
			Roles []struct {
				Role struct {
					ID string `json:"id"`
				} `json:"role"`
				BindingID string `json:"binding_id"`
			} `json:"roles"`
		} `json:"member"`
	}
	adminBinding := func(by *client, user string) (memberID, binding string) {
		by.must("GET", o+"/members/"+user, nil, &detail)
		for _, r := range detail.Member.Roles {
			if r.Role.ID == "org_admin" {
				binding = r.BindingID
			}
		}
		return detail.Member.ID, binding
	}
	carolID, _ := adminBinding(alice, "carol")
	_, aliceBinding := adminBinding(alice, "alice")

	// carol is the only organization administrator: removing the provider
	// would leave the organization without one who can log in.
	alice.must("POST", o+"/role-bindings", map[string]any{"role": "org_admin", "subject_type": "user", "subject_id": carolID}, nil)
	alice.must("DELETE", o+"/role-bindings/"+aliceBinding, nil, nil)
	alice.expect(http.StatusConflict, "last_org_admin", "DELETE", "/instance/idps/"+id, nil)
	if _, ok := alice.providers()["Authentik"]; !ok {
		t.Fatal("the provider was removed")
	}
	carol.me() // and carol's login is untouched
	aliceID, _ := adminBinding(carol, "alice")
	carol.must("POST", o+"/role-bindings", map[string]any{"role": "org_admin", "subject_type": "user", "subject_id": aliceID}, nil)

	// carol is the only instance administrator.
	alice.must("POST", "/instance/admins", map[string]string{"username": "carol"}, nil)
	carol.must("DELETE", "/instance/admins/alice", nil, nil)
	carol.expect(http.StatusConflict, "last_instance_admin", "DELETE", "/instance/idps/"+id, nil)
	carol.me()

	// With another instance administrator who can log in, it goes.
	carol.must("POST", "/instance/admins", map[string]string{"username": "alice"}, nil)
	carol.must("DELETE", "/instance/idps/"+id, nil, nil)
	carol.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
}

// The last organization administrator check takes the organization's lock,
// so two changes cannot both count the other's administrator.
func TestIntegrationOrgAdminCheckWaitsForLock(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	org, err := env.deps.DB.GetOrgBySlug(t.Context(), strings.TrimPrefix(o, "/orgs/"))
	if err != nil {
		t.Fatal(err)
	}
	var detail struct {
		Member struct {
			Roles []struct {
				Role struct {
					ID string `json:"id"`
				} `json:"role"`
				BindingID string `json:"binding_id"`
			} `json:"roles"`
		} `json:"member"`
	}
	alice.must("GET", o+"/members/alice", nil, &detail)
	binding := ""
	for _, r := range detail.Member.Roles {
		if r.Role.ID == "org_admin" {
			binding = r.BindingID
		}
	}

	tx, err := env.deps.DB.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "select 1 from orgs where id = $1 for no key update", org.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan [2]any, 1)
	go func() {
		status, code := alice.do("DELETE", o+"/role-bindings/"+binding, nil, nil)
		done <- [2]any{status, code}
	}()
	select {
	case got := <-done:
		t.Fatalf("the check did not wait for the organization's lock: %v", got)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got[0] != http.StatusConflict || got[1] != "last_org_admin" {
		t.Fatalf("removing the last administrator: %v", got)
	}
}

// A locked account cannot log in or confirm its identity through the
// provider either.
func TestIntegrationIdentitySSOLockout(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	alice.must("POST", o+"/members", map[string]any{"username": "carol", "email": "carol@example.com", "login_method": "sso", "idp": id}, nil)
	idp.logIn(oidcPerson{Sub: "u-carol", Email: "carol@example.com", EmailVerified: true})
	carol := newClient(t, env.srv)
	carol.ssoLogin(idp, id)

	// A reauth started before the account was locked.
	var started struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	carol.must("POST", "/auth/oidc/reauth", map[string]string{}, &started)
	state, code := idp.approve(started.AuthorizationURL)

	anon := newClient(t, env.srv)
	for range 10 {
		anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "carol", "password": "wrong password"})
	}
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusTooManyRequests, "rate_limited")
	carol.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/oidc/reauth", map[string]string{})
	if _, status, problem := carol.ssoFinish(state, code); status != http.StatusTooManyRequests || problem != "rate_limited" {
		t.Fatalf("reauth of a locked account: %d %s", status, problem)
	}
	carol.me() // the login she has stays

	// Once the window is over, single sign-on works again and starts the count over.
	env.deps.Redis.Del(t.Context(), "envark:login-fail:carol")
	anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "carol", "password": "wrong password"})
	newClient(t, env.srv).ssoLogin(idp, id)
	if n, _ := env.deps.Redis.Exists(t.Context(), "envark:login-fail:carol").Result(); n != 0 {
		t.Fatal("a completed single sign-on kept the failed attempts")
	}
}

func TestIntegrationIdentityTOTP(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": identityPW}, nil)
	bob := env.browser(t, "bob", identityPW)

	// Setting up: the first code must be right, and the setup expires.
	var start struct {
		Secret string `json:"secret"`
	}
	bob.must("POST", "/me/totp", nil, &start)
	device := &totpDevice{t: t, secret: start.Secret, used: map[int64]bool{}}
	bob.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.code", "invalid_mfa_code", "POST", "/me/totp/confirm", map[string]string{"code": device.wrong()})
	enrolment := device.code()
	bob.must("POST", "/me/totp/confirm", map[string]string{"code": enrolment}, nil)
	bob.expect(http.StatusConflict, "setup_expired", "POST", "/me/totp/confirm", map[string]string{"code": device.wrong()})
	if !bob.me().User.TOTPEnabled || !slices.Equal(alice.member(o, "bob").MFA, []string{"totp"}) {
		t.Fatal("the authenticator is not shown as bound")
	}

	// Logging in: the password, then a code; until then the session is good for nothing else.
	c := newClient(t, env.srv)
	c.passwordStep("bob", identityPW, "totp")
	c.expect(http.StatusUnauthorized, "mfa_required", "POST", "/auth/reauth", map[string]string{"password": identityPW})
	pending := c.cookieValue(auth.CookieName)
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.code", "invalid_mfa_code", "POST", "/auth/login/totp", map[string]string{"code": device.wrong()})
	// Each code is accepted once, including the one that confirmed the setup.
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.code", "invalid_mfa_code", "POST", "/auth/login/totp", map[string]string{"code": enrolment})
	code := device.code()
	c.must("POST", "/auth/login/totp", map[string]string{"code": code}, nil)
	if c.me().User.Username != "bob" {
		t.Fatal("bob is not logged in")
	}
	// The session token changes once the second factor is done.
	if c.cookieValue(auth.CookieName) == pending {
		t.Fatal("the session token from before the second factor still works")
	}
	c.expect(http.StatusConflict, "conflict", "POST", "/auth/login/totp", map[string]string{"code": device.wrong()})
	replay := newClient(t, env.srv)
	replay.passwordStep("bob", identityPW, "totp")
	replay.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.code", "invalid_mfa_code", "POST", "/auth/login/totp", map[string]string{"code": code})

	// Removing the authenticator needs a recent verification, which a code gives.
	env.staleVerification(c)
	c.expect(http.StatusForbidden, "reauth_required", "DELETE", "/me/totp", nil)
	c.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth", map[string]string{"code": device.wrong()})
	c.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth", map[string]string{"code": code})
	c.must("POST", "/auth/reauth", map[string]string{"code": device.code()}, nil)
	c.must("DELETE", "/me/totp", nil, nil)
	if c.me().User.TOTPEnabled {
		t.Fatal("the authenticator is still bound")
	}
	env.browser(t, "bob", identityPW) // no second factor any more
}

func TestIntegrationIdentityPasskey(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": identityPW}, nil)
	bob := env.browser(t, "bob", identityPW)

	var list struct {
		Passkeys []struct {
			ID         string     `json:"id"`
			Name       string     `json:"name"`
			LastUsedAt *time.Time `json:"last_used_at"`
		} `json:"passkeys"`
	}
	bob.must("GET", "/me/passkeys", nil, &list)
	if len(list.Passkeys) != 0 {
		t.Fatalf("passkeys = %+v", list.Passkeys)
	}

	// Binding: the options name this server as relying party.
	key := newSoftPasskey(t, env.public)
	opts := bob.registrationOptions()
	if opts.RP.ID != "localhost" || opts.User.Name != "bob" || opts.Challenge == "" || len(opts.Exclude) != 0 {
		t.Fatalf("registration options = %+v", opts)
	}
	answer := key.create(t, opts)
	bob.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/me/passkeys", map[string]any{"name": "", "credential": answer})
	// The empty name was refused before the ceremony was used.
	var created struct {
		ID string `json:"id"`
	}
	bob.must("POST", "/me/passkeys", map[string]any{"name": "MacBook Pro", "credential": answer}, &created)
	// A ceremony is answered once.
	bob.expect(http.StatusConflict, "challenge_expired", "POST", "/me/passkeys", map[string]any{"name": "again", "credential": answer})
	// The same authenticator cannot be bound twice.
	opts = bob.registrationOptions()
	if len(opts.Exclude) != 1 || opts.Exclude[0].ID != base64.RawURLEncoding.EncodeToString(key.id) {
		t.Fatalf("registration options exclude %+v, want the bound key", opts.Exclude)
	}
	bob.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.credential", "invalid_passkey",
		"POST", "/me/passkeys", map[string]any{"name": "again", "credential": key.create(t, opts)})
	// Another site's ceremony is refused.
	evil := newSoftPasskey(t, "https://evil.example")
	bob.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.credential", "invalid_passkey",
		"POST", "/me/passkeys", map[string]any{"name": "evil", "credential": evil.create(t, bob.registrationOptions())})
	if !bob.me().User.PasskeyEnabled || !slices.Equal(alice.member(o, "bob").MFA, []string{"passkey"}) {
		t.Fatal("the passkey is not shown as bound")
	}

	// Logging in with the Passkey as second factor.
	c := newClient(t, env.srv)
	c.passwordStep("bob", identityPW, "passkey")
	key.counter = 1
	c.expect(http.StatusConflict, "challenge_expired", "POST", "/auth/login/passkey", map[string]any{"credential": key.get(t, passkeyRequest{Challenge: "none", RPID: "localhost"})})
	first := c.requestOptions("/auth/login/passkey/start")
	if first.RPID != "localhost" || len(first.Allow) != 1 || first.Allow[0].ID != base64.RawURLEncoding.EncodeToString(key.id) {
		t.Fatalf("login options = %+v", first)
	}
	// Only the latest challenge counts.
	second := c.requestOptions("/auth/login/passkey/start")
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.credential", "invalid_passkey",
		"POST", "/auth/login/passkey", map[string]any{"credential": key.get(t, first)})
	// A signature by another key is refused.
	c.requestOptions("/auth/login/passkey/start")
	second = c.requestOptions("/auth/login/passkey/start")
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.credential", "invalid_passkey",
		"POST", "/auth/login/passkey", map[string]any{"credential": key.forged(t).get(t, second)})
	second = c.requestOptions("/auth/login/passkey/start")
	c.must("POST", "/auth/login/passkey", map[string]any{"credential": key.get(t, second)}, nil)
	if c.me().User.Username != "bob" {
		t.Fatal("bob is not logged in")
	}
	bob.must("GET", "/me/passkeys", nil, &list)
	if len(list.Passkeys) != 1 || list.Passkeys[0].Name != "MacBook Pro" || list.Passkeys[0].LastUsedAt == nil {
		t.Fatalf("passkeys after use = %+v", list.Passkeys)
	}

	// A counter that does not move forward means a copied key.
	c2 := newClient(t, env.srv)
	c2.passwordStep("bob", identityPW, "passkey")
	c2.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.credential", "invalid_passkey",
		"POST", "/auth/login/passkey", map[string]any{"credential": key.get(t, c2.requestOptions("/auth/login/passkey/start"))})
	key.counter = 2
	c2.must("POST", "/auth/login/passkey", map[string]any{"credential": key.get(t, c2.requestOptions("/auth/login/passkey/start"))}, nil)

	// The Passkey confirms identity before removing it.
	env.staleVerification(c2)
	c2.expect(http.StatusForbidden, "reauth_required", "DELETE", "/me/passkeys/"+created.ID, nil)
	key.counter = 3
	c2.expect(http.StatusConflict, "challenge_expired", "POST", "/auth/reauth", map[string]any{"passkey": key.get(t, second)})
	c2.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth",
		map[string]any{"passkey": key.forged(t).get(t, c2.requestOptions("/auth/reauth/passkey/start"))})
	c2.must("POST", "/auth/reauth", map[string]any{"passkey": key.get(t, c2.requestOptions("/auth/reauth/passkey/start"))}, nil)
	c2.must("DELETE", "/me/passkeys/"+created.ID, nil, nil)
	env.browser(t, "bob", identityPW) // no second factor any more

	// At most 10 Passkeys per user.
	for i := range identity.MaxPasskeys {
		bob.bindPasskey(newSoftPasskey(t, env.public), fmt.Sprintf("key %d", i))
	}
	bob.expect(http.StatusConflict, "passkey_limit", "POST", "/me/passkeys/start", nil)
	c3 := newClient(t, env.srv)
	c3.passwordStep("bob", identityPW, "passkey")
}

func TestIntegrationIdentityLockout(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	for _, u := range []string{"luke", "tina", "pia"} {
		alice.must("POST", o+"/members", map[string]any{"username": u, "password": identityPW}, nil)
	}
	login := func(user, password string) map[string]string {
		return map[string]string{"username": user, "password": password}
	}

	// 10 wrong passwords lock the account, whatever the case of the name;
	// even the right password is refused then.
	anon := newClient(t, env.srv)
	for i := range 10 {
		anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", login("luke", "wrong password"))
		if i == 0 {
			// The window is fixed from the first failure: shorten what is
			// left of it, and later failures must not extend it again.
			env.deps.Redis.Expire(context.Background(), "envark:login-fail:luke", time.Minute)
		}
	}
	if ttl := env.deps.Redis.TTL(context.Background(), "envark:login-fail:luke").Val(); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("later failures moved the end of the window: %v left", ttl)
	}
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/login", login("luke", identityPW))
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/login", login("LUKE", identityPW))
	env.browser(t, "alice", identityPW) // other accounts are not affected

	// Wrong codes count towards the same limit, and logging in with the
	// password again does not start the count over.
	tina := env.browser(t, "tina", identityPW)
	device := tina.enrolTOTP()
	first := newClient(t, env.srv)
	first.passwordStep("tina", identityPW, "totp")
	for range 9 {
		first.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/auth/login/totp", map[string]string{"code": device.wrong()})
	}
	second := newClient(t, env.srv)
	second.passwordStep("tina", identityPW, "totp")
	// The tenth wrong code ends the waiting session at once.
	second.expect(http.StatusTooManyRequests, "account_locked", "POST", "/auth/login/totp", map[string]string{"code": device.wrong()})
	if second.cookieValue(auth.CookieName) != "" {
		t.Fatal("the cookie of the waiting session is kept")
	}
	second.expect(http.StatusUnauthorized, "unauthenticated", "POST", "/auth/login/totp", map[string]string{"code": device.code()})
	// The other waiting session is refused, and so is the password login.
	first.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/login/totp", map[string]string{"code": device.code()})
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/login", login("tina", identityPW))

	// Passkey failures count with wrong codes.
	pia := env.browser(t, "pia", identityPW)
	piaDevice := pia.enrolTOTP()
	key := newSoftPasskey(t, env.public)
	pia.bindPasskey(key, "YubiKey")
	c := newClient(t, env.srv)
	c.passwordStep("pia", identityPW, "totp", "passkey")
	for range 5 {
		c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/auth/login/totp", map[string]string{"code": piaDevice.wrong()})
	}
	forged := key.forged(t)
	for range 4 {
		c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/auth/login/passkey",
			map[string]any{"credential": forged.get(t, c.requestOptions("/auth/login/passkey/start"))})
	}
	c.expect(http.StatusTooManyRequests, "account_locked", "POST", "/auth/login/passkey",
		map[string]any{"credential": forged.get(t, c.requestOptions("/auth/login/passkey/start"))})
	c.expect(http.StatusUnauthorized, "unauthenticated", "POST", "/auth/login/passkey/start", nil)
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/login", login("pia", identityPW))
}

// emailOf is the email GET /me reports, "" for none.
func (c *client) emailOf() string {
	c.t.Helper()
	var out struct {
		User struct {
			Email *string `json:"email"`
		} `json:"user"`
	}
	c.must("GET", "/me", nil, &out)
	if out.User.Email == nil {
		return ""
	}
	return *out.User.Email
}

func TestIntegrationIdentityEmail(t *testing.T) {
	env := identityServer(t)

	// The instance administrator may give an email at setup; it is checked like any other.
	alice := newClient(t, env.srv)
	var kit struct {
		SetupID string `json:"setup_id"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	setup := func(email string) map[string]any {
		return map[string]any{
			"setup_id": kit.SetupID, "org_name": "Acme",
			"admin": map[string]string{"username": "alice", "password": identityPW, "email": email},
		}
	}
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.admin.email", "invalid_email", "POST", "/setup", setup("alice at example.com"))
	alice.must("POST", "/setup", setup(" alice@example.com "), nil)
	alice.login("alice", identityPW)
	if got := alice.emailOf(); got != "alice@example.com" {
		t.Fatalf("alice's email after setup = %q", got)
	}
	var orgs struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &orgs)
	o := "/orgs/" + orgs.Orgs[0].Slug

	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	for _, u := range []map[string]any{
		{"username": "bob", "password": identityPW, "email": "bob@example.com"},
		{"username": "olga", "password": identityPW, "roles": []string{"org_admin"}},
		{"username": "nina", "password": identityPW},
		{"username": "carol", "email": "carol@example.com", "login_method": "sso", "idp": id},
		// dave waits for his first login through Authentik, under a mistyped email.
		{"username": "dave", "email": "dave@exmaple.com", "login_method": "sso", "idp": id},
		{"username": "erin", "email": "erin@example.com", "login_method": "sso", "idp": id},
	} {
		alice.must("POST", o+"/members", u, nil)
	}
	carolAtIdP := oidcPerson{Sub: "u-carol", Email: "carol@example.com", EmailVerified: true}
	idp.logIn(carolAtIdP)
	carol := newClient(t, env.srv)
	carol.ssoLogin(idp, id)

	// 个人设置: a user changes their own email after confirming their identity.
	bob := env.browser(t, "bob", identityPW)
	bobElsewhere := env.browser(t, "bob", identityPW)
	bobCLI := newClient(t, env.srv)
	bobCLI.http.Transport = bearer{token: cliLogin(t, env.srv, bob)}
	own := func(email string) map[string]string { return map[string]string{"email": email} }
	bob.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "invalid_email", "PUT", "/me/email", own("bob@example .com"))
	env.staleVerification(bob)
	bob.expect(http.StatusForbidden, "reauth_required", "PUT", "/me/email", own("bob@new.example"))
	if got := bob.emailOf(); got != "bob@example.com" {
		t.Fatalf("bob's email changed without a verification: %q", got)
	}
	bob.must("POST", "/auth/reauth", map[string]string{"password": identityPW}, nil)
	bob.must("PUT", "/me/email", own(" bob@new.example "), nil)
	if got := bob.emailOf(); got != "bob@new.example" {
		t.Fatalf("bob's email = %q", got)
	}
	if m := alice.member(o, "bob"); m.Email != "bob@new.example" {
		t.Fatalf("bob's email on his detail page = %q", m.Email)
	}
	// Changing the email logs nobody out.
	bobElsewhere.me()
	bobCLI.must("GET", "/auth/cli/whoami", nil, nil)
	// An empty email removes it; saving the same email again changes nothing.
	bob.must("PUT", "/me/email", own(""), nil)
	if got := bob.emailOf(); got != "" {
		t.Fatalf("bob's email after removing it = %q", got)
	}
	bob.must("PUT", "/me/email", own(""), nil)
	// The language needs no verification, also for users of an identity provider.
	for _, l := range []string{"zh-CN", "en"} {
		carol.must("PUT", "/me/language", map[string]string{"language": l}, nil)
		var me struct {
			User struct {
				Language string `json:"language"`
			} `json:"user"`
		}
		carol.must("GET", "/me", nil, &me)
		if me.User.Language != l {
			t.Fatalf("carol's language = %q, want %q", me.User.Language, l)
		}
	}
	carol.expect(http.StatusUnprocessableEntity, "validation_failed", "PUT", "/me/language", map[string]string{"language": "de"})

	// Users of an identity provider cannot change their own email.
	carol.expect(http.StatusConflict, "email_managed_by_idp", "PUT", "/me/email", own("carol@new.example"))

	// The user detail page: the same targets as disabling.
	member := func(user string) string { return o + "/members/" + user + "/email" }
	put := func(c *client, user, email string) identityMember {
		t.Helper()
		var out identityMember
		c.must("PUT", member(user), own(email), &out)
		return out
	}
	olga := env.browser(t, "olga", identityPW)
	alice.expect(http.StatusConflict, "self_not_allowed", "PUT", member("alice"), own("a@example.com"))
	olga.expect(http.StatusForbidden, "forbidden", "PUT", member("alice"), own("a@example.com"))
	bob.expect(http.StatusForbidden, "forbidden", "PUT", member("nina"), own("nina@example.com"))
	alice.expect(http.StatusNotFound, "not_found", "PUT", member("nobody"), own("x@example.com"))
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "invalid_email", "PUT", member("nina"), own("nina"))
	if m := put(olga, "nina", "nina@example.com"); m.Email != "nina@example.com" {
		t.Fatalf("nina after the change = %+v", m)
	}
	// Users of a provider keep an email.
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "email_required", "PUT", member("carol"), own(" "))

	// A typo in the email of a user waiting for the first login is fixed here;
	// two users waiting with the same email would both be passed over.
	daveAtIdP := oidcPerson{Sub: "u-dave", Email: "dave@example.com", EmailVerified: true}
	idp.logIn(daveAtIdP)
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_no_account")
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "email_taken", "PUT", member("dave"), own("ERIN@example.com"))
	// erin's own email is no clash for her, nor is it for a local account.
	if m := put(alice, "erin", "Erin@example.com"); m.Email != "Erin@example.com" {
		t.Fatalf("erin after the change = %+v", m)
	}
	put(alice, "nina", "erin@example.com")
	put(alice, "dave", "dave@example.com")
	if res := newClient(t, env.srv).ssoLogin(idp, id); res.Username != "dave" {
		t.Fatalf("dave's first login after the fix = %+v", res)
	}

	// A linked user keeps logging in by subject, and stays logged in.
	if m := put(alice, "carol", "carol@new.example"); m.Email != "carol@new.example" || m.LoginMethod != "sso" {
		t.Fatalf("carol after the change = %+v", m)
	}
	carol.me()
	idp.logIn(carolAtIdP)
	if res := newClient(t, env.srv).ssoLogin(idp, id); res.Username != "carol" {
		t.Fatalf("carol after her email changed logged in as %q", res.Username)
	}

	// Both ways are audited with the old and the new email.
	var events struct {
		Events []struct {
			Actor    string         `json:"actor"`
			Resource string         `json:"resource"`
			Detail   map[string]any `json:"detail"`
		} `json:"events"`
	}
	alice.must("GET", o+"/audit?action=member.email_change", nil, &events)
	// bob twice (set, removed; saving no change is not one), nina twice, erin, dave, carol.
	if len(events.Events) != 7 {
		t.Fatalf("%d email changes audited, want 7: %+v", len(events.Events), events.Events)
	}
	last, first := events.Events[0], events.Events[len(events.Events)-1] // newest first
	if first.Actor != "bob" || first.Resource != "bob" || first.Detail["from_email"] != "bob@example.com" || first.Detail["to_email"] != "bob@new.example" {
		t.Fatalf("bob's own change audited as %+v", first)
	}
	if last.Actor != "alice" || last.Resource != "carol" || last.Detail["from_email"] != "carol@example.com" || last.Detail["to_email"] != "carol@new.example" {
		t.Fatalf("alice's change of carol audited as %+v", last)
	}
}

func TestIntegrationIdentityReauthLockout(t *testing.T) {
	env := identityServer(t)
	alice, o := env.setup(t)
	for _, u := range []string{"luke", "tina"} {
		alice.must("POST", o+"/members", map[string]any{"username": u, "password": identityPW}, nil)
	}
	login := func(user, password string) map[string]string {
		return map[string]string{"username": user, "password": password}
	}
	password := func(pw string) map[string]string { return map[string]string{"password": pw} }
	anon := newClient(t, env.srv)

	// Wrong codes and Passkeys at reauth count with wrong passwords at login.
	tina := env.browser(t, "tina", identityPW)
	device := tina.enrolTOTP()
	key := newSoftPasskey(t, env.public)
	tina.bindPasskey(key, "YubiKey")
	tina = newClient(t, env.srv)
	tina.loginTOTP("tina", identityPW, device)
	for range 4 {
		anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", login("tina", "wrong password"))
	}
	for range 3 {
		tina.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth", map[string]string{"code": device.wrong()})
	}
	forged := key.forged(t)
	for range 2 {
		tina.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth",
			map[string]any{"passkey": forged.get(t, tina.requestOptions("/auth/reauth/passkey/start"))})
	}
	// Nine failures; the right answer starts the count over.
	tina.must("POST", "/auth/reauth", password(identityPW), nil)
	for range 9 {
		tina.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth", password("wrong password"))
	}
	// The tenth failure, at login, locks the account: reauth is refused,
	// even with the right password, but this browser stays logged in.
	anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", login("tina", "wrong password"))
	tina.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/reauth", password(identityPW))
	tina.me()

	// The failure at reauth that reaches the limit ends that browser's login.
	luke := env.browser(t, "luke", identityPW)
	lukeElsewhere := env.browser(t, "luke", identityPW)
	for range 9 {
		luke.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/reauth", password("wrong password"))
	}
	luke.expect(http.StatusTooManyRequests, "account_locked", "POST", "/auth/reauth", password("wrong password"))
	if luke.cookieValue(auth.CookieName) != "" {
		t.Fatal("the session cookie was not cleared")
	}
	luke.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/login", login("luke", identityPW))
	// Other browsers of the user stay, but cannot confirm the identity either.
	lukeElsewhere.me()
	lukeElsewhere.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/reauth", password(identityPW))
	env.browser(t, "alice", identityPW) // other accounts are not affected

	// Failed logins belong to no organization; read the records directly.
	var failed, locked int
	if err := env.deps.DB.Pool.QueryRow(context.Background(), `
		select count(*) filter (where detail->>'reauth' = 'true'), count(*) filter (where detail->>'locked' = 'true')
		from audit_events where action = 'auth.login_failed' and resource = 'luke'`).Scan(&failed, &locked); err != nil {
		t.Fatal(err)
	}
	if failed != 10 || locked != 1 {
		t.Fatalf("luke's failed reauths audited: %d, %d of them locking, want 10 and 1", failed, locked)
	}

	// A provider that confirms another identity is no wrong password: it
	// does not count.
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	alice.must("POST", o+"/members", map[string]any{"username": "carol", "email": "carol@example.com", "login_method": "sso", "idp": id}, nil)
	idp.logIn(oidcPerson{Sub: "u-carol", Email: "carol@example.com", EmailVerified: true})
	carol := newClient(t, env.srv)
	carol.ssoLogin(idp, id)
	carolDevice := carol.enrolTOTP()
	idp.logIn(oidcPerson{Sub: "u-mallory", Email: "mallory@example.com", EmailVerified: true})
	for range 10 {
		var start struct {
			AuthorizationURL string `json:"authorization_url"`
		}
		carol.must("POST", "/auth/oidc/reauth", map[string]string{}, &start)
		state, code := idp.approve(start.AuthorizationURL)
		if _, status, problem := carol.ssoFinish(state, code); status != http.StatusUnauthorized || problem != "invalid_credentials" {
			t.Fatalf("reauth by another identity: %d %s", status, problem)
		}
	}
	carol.must("POST", "/auth/reauth", map[string]string{"code": carolDevice.code()}, nil)
}
