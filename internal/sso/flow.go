package sso

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

// loginTTL is how long a started login may take at the identity provider.
const loginTTL = 10 * time.Minute

// providerTTL is how long discovery and signing keys of a provider are reused.
const providerTTL = time.Hour

// providerConfig is an identity provider with its client secret opened.
type providerConfig struct {
	ID           uuid.UUID
	Name         string
	Issuer       string
	ClientID     string
	ClientSecret string
}

// pendingLogin is what EnvArk remembers between sending the browser to the
// identity provider and the provider sending it back.
type pendingLogin struct {
	Provider uuid.UUID `json:"p"`
	Nonce    string    `json:"n"`
	Verifier string    `json:"v"`
	// Binding is the SHA-256 of the value in the browser's binding cookie, so
	// that only the browser that started the login can finish it.
	Binding  string `json:"b"`
	Redirect string `json:"r,omitempty"`
	purpose
}

// Modes of a round trip to the provider.
const (
	modeLogin  = ""
	modeReauth = "reauth" // User confirms their identity
	modeBind   = "bind"   // User adds the identity as a login method
)

// purpose is what the round trip is for. The zero value is a login; the
// others are for the logged-in User.
type purpose struct {
	Mode string    `json:"m,omitempty"`
	User uuid.UUID `json:"u,omitzero"`
}

// stateStore keeps pending logins by their state value. take returns a
// pending login at most once.
type stateStore interface {
	put(ctx context.Context, state string, p pendingLogin) error
	take(ctx context.Context, state string) (pendingLogin, bool, error)
}

type redisStates struct{ rdb *redis.Client }

func stateKey(state string) string { return "envark:oidc-state:" + hashHex(state) }

func (r redisStates) put(ctx context.Context, state string, p pendingLogin) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return r.rdb.Set(ctx, stateKey(state), b, loginTTL).Err()
}

func (r redisStates) take(ctx context.Context, state string) (pendingLogin, bool, error) {
	b, err := r.rdb.GetDel(ctx, stateKey(state)).Bytes()
	if errors.Is(err, redis.Nil) {
		return pendingLogin{}, false, nil
	}
	if err != nil {
		return pendingLogin{}, false, err
	}
	var p pendingLogin
	if err := json.Unmarshal(b, &p); err != nil {
		return pendingLogin{}, false, nil
	}
	return p, true, nil
}

// Identity is what a verified ID token says about the person who logged in.
type Identity struct {
	Subject           string
	Email             string
	EmailVerified     bool
	PreferredUsername string
	Name              string
	// AuthTime is when the person last authenticated at the provider, if it says.
	AuthTime time.Time
}

// Errors of the callback. Their details go to the log, not to the browser.
var (
	// errState means the state is unknown, used, expired or from another browser.
	errState = errors.New("sso: login state invalid")
	// errProvider means the provider refused the code or returned an unusable token.
	errProvider = errors.New("sso: identity provider response rejected")
)

// flow runs the OpenID Connect authorization code flow with PKCE.
type flow struct {
	states      stateStore
	client      *http.Client
	callbackURL string
	lookup      func(ctx context.Context, id uuid.UUID) (providerConfig, error)
	now         func() time.Time

	mu    sync.Mutex
	cache map[uuid.UUID]cachedProvider
}

type cachedProvider struct {
	issuer  string
	p       *oidc.Provider
	fetched time.Time
}

func newFlow(states stateStore, client *http.Client, callbackURL string, lookup func(context.Context, uuid.UUID) (providerConfig, error)) *flow {
	return &flow{states: states, client: client, callbackURL: callbackURL, lookup: lookup, now: time.Now, cache: map[uuid.UUID]cachedProvider{}}
}

// provider returns the discovered provider, reusing it for providerTTL.
func (f *flow) provider(ctx context.Context, cfg providerConfig) (*oidc.Provider, error) {
	f.mu.Lock()
	c, ok := f.cache[cfg.ID]
	f.mu.Unlock()
	if ok && c.issuer == cfg.Issuer && f.now().Sub(c.fetched) < providerTTL {
		return c.p, nil
	}
	// The provider keeps the client for fetching signing keys later; the
	// request context must not cancel those fetches.
	p, err := oidc.NewProvider(oidc.ClientContext(context.WithoutCancel(ctx), f.client), cfg.Issuer)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.cache[cfg.ID] = cachedProvider{issuer: cfg.Issuer, p: p, fetched: f.now()}
	f.mu.Unlock()
	return p, nil
}

// forget drops a provider from the cache after it changed or was removed.
func (f *flow) forget(id uuid.UUID) {
	f.mu.Lock()
	delete(f.cache, id)
	f.mu.Unlock()
}

func (f *flow) oauth(cfg providerConfig, p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  f.callbackURL,
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}
}

// begin starts a login at the provider. It returns the URL to send the
// browser to and the binding value to store in the browser's cookie. For a
// reauth, the provider is asked to authenticate the person again even if
// they are still logged in there.
func (f *flow) begin(ctx context.Context, cfg providerConfig, redirect string, why purpose) (authURL, binding string, err error) {
	p, err := f.provider(ctx, cfg)
	if err != nil {
		return "", "", err
	}
	state, nonce, binding := randomToken(), randomToken(), randomToken()
	verifier := oauth2.GenerateVerifier()
	pending := pendingLogin{Provider: cfg.ID, Nonce: nonce, Verifier: verifier, Binding: hashHex(binding), Redirect: redirect, purpose: why}
	opts := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if why.Mode == modeReauth {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	if err := f.states.put(ctx, state, pending); err != nil {
		return "", "", err
	}
	return f.oauth(cfg, p).AuthCodeURL(state, opts...), binding, nil
}

// finish completes a login: the state must be one this browser started and
// has not used, the code is exchanged with the PKCE verifier, and the ID
// token must be signed by the provider, issued to this client, unexpired and
// carry the nonce of this login.
func (f *flow) finish(ctx context.Context, state, code, binding string) (pendingLogin, providerConfig, Identity, error) {
	var none Identity
	if state == "" || code == "" || binding == "" {
		return pendingLogin{}, providerConfig{}, none, errState
	}
	pending, ok, err := f.states.take(ctx, state)
	if err != nil {
		return pendingLogin{}, providerConfig{}, none, err
	}
	if !ok || subtle.ConstantTimeCompare([]byte(pending.Binding), []byte(hashHex(binding))) != 1 {
		return pendingLogin{}, providerConfig{}, none, errState
	}
	cfg, err := f.lookup(ctx, pending.Provider)
	if err != nil {
		// The provider was removed while the user was away.
		return pendingLogin{}, providerConfig{}, none, fmt.Errorf("%w: %v", errState, err)
	}
	p, err := f.provider(ctx, cfg)
	if err != nil {
		return pending, cfg, none, fmt.Errorf("%w: discovery: %v", errProvider, err)
	}
	hctx := oidc.ClientContext(ctx, f.client)
	tok, err := f.oauth(cfg, p).Exchange(hctx, code, oauth2.VerifierOption(pending.Verifier))
	if err != nil {
		return pending, cfg, none, fmt.Errorf("%w: exchange: %v", errProvider, err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return pending, cfg, none, fmt.Errorf("%w: no id_token", errProvider)
	}
	verifier := p.Verifier(&oidc.Config{ClientID: cfg.ClientID, Now: f.now})
	idt, err := verifier.Verify(hctx, raw)
	if err != nil {
		return pending, cfg, none, fmt.Errorf("%w: id_token: %v", errProvider, err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(pending.Nonce)) != 1 {
		return pending, cfg, none, fmt.Errorf("%w: nonce mismatch", errProvider)
	}
	if idt.AccessTokenHash != "" {
		if err := idt.VerifyAccessToken(tok.AccessToken); err != nil {
			return pending, cfg, none, fmt.Errorf("%w: at_hash: %v", errProvider, err)
		}
	}
	var claims struct {
		Email             string `json:"email"`
		EmailVerified     any    `json:"email_verified"`
		PreferredUsername string `json:"preferred_username"`
		Name              string `json:"name"`
		AuthTime          int64  `json:"auth_time"`
	}
	if err := idt.Claims(&claims); err != nil {
		return pending, cfg, none, fmt.Errorf("%w: claims: %v", errProvider, err)
	}
	id := Identity{
		Subject: idt.Subject, Email: strings.TrimSpace(claims.Email), EmailVerified: truthy(claims.EmailVerified),
		PreferredUsername: claims.PreferredUsername, Name: claims.Name,
	}
	if claims.AuthTime > 0 {
		id.AuthTime = time.Unix(claims.AuthTime, 0)
	}
	if id.Subject == "" {
		return pending, cfg, none, fmt.Errorf("%w: no subject", errProvider)
	}
	// Some providers put the email only in the userinfo response.
	if id.Email == "" && p.UserInfoEndpoint() != "" {
		if info, err := p.UserInfo(hctx, oauth2.StaticTokenSource(tok)); err == nil && info.Subject == id.Subject {
			id.Email, id.EmailVerified = strings.TrimSpace(info.Email), info.EmailVerified
		}
	}
	return pending, cfg, id, nil
}

// truthy reads email_verified, which some providers send as a string.
func truthy(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return strings.EqualFold(b, "true")
	default:
		return false
	}
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
