package sso

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/url"
	"testing"
	"time"
	"uuid"
)

const testCallback = "https://envark.example/auth/oidc/callback"

type flowFixture struct {
	idp    *fakeIdP
	states *memStates
	flow   *flow
	cfg    providerConfig
}

func newFlowFixture(t *testing.T) *flowFixture {
	t.Helper()
	idp := newFakeIdP(t)
	cfg := idp.config()
	cfg.ID = uuid.NewV7()
	fx := &flowFixture{idp: idp, states: &memStates{}, cfg: cfg}
	fx.flow = newFlow(fx.states, idp.srv.Client(), testCallback, func(_ context.Context, id uuid.UUID) (providerConfig, error) {
		if id != fx.cfg.ID {
			return providerConfig{}, errors.New("no such provider")
		}
		return fx.cfg, nil
	})
	return fx
}

var alice = map[string]any{"sub": "u-123", "email": "alice@example.com", "email_verified": true, "preferred_username": "alice"}

// login runs a login up to the callback and returns what the callback gets.
func (fx *flowFixture) begin(t *testing.T) (state, code, binding string) {
	t.Helper()
	authURL, binding, err := fx.flow.begin(context.Background(), fx.cfg, "/o/acme/projects", purpose{})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	if got := u.Query().Get("redirect_uri"); got != testCallback {
		t.Fatalf("redirect_uri = %q", got)
	}
	state, code = fx.idp.authorize(authURL, alice)
	return state, code, binding
}

func TestLoginCompletes(t *testing.T) {
	fx := newFlowFixture(t)
	state, code, binding := fx.begin(t)
	pending, cfg, id, err := fx.flow.finish(context.Background(), state, code, binding)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ID != fx.cfg.ID || pending.Redirect != "/o/acme/projects" {
		t.Fatalf("pending = %+v, provider = %v", pending, cfg.ID)
	}
	want := Identity{Subject: "u-123", Email: "alice@example.com", EmailVerified: true, PreferredUsername: "alice"}
	if id != want {
		t.Fatalf("identity = %+v, want %+v", id, want)
	}
}

func TestStateIsSingleUse(t *testing.T) {
	fx := newFlowFixture(t)
	state, code, binding := fx.begin(t)
	if _, _, _, err := fx.flow.finish(context.Background(), state, code, binding); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := fx.flow.finish(context.Background(), state, code, binding)
	if !errors.Is(err, errState) {
		t.Fatalf("second use of a state: err = %v, want errState", err)
	}
}

func TestStateBelongsToTheBrowserThatStarted(t *testing.T) {
	fx := newFlowFixture(t)
	state, code, _ := fx.begin(t)
	// An attacker's callback link opened in the victim's browser carries no
	// (or another) binding cookie.
	for _, binding := range []string{"", randomToken()} {
		_, _, _, err := fx.flow.finish(context.Background(), state, code, binding)
		if !errors.Is(err, errState) {
			t.Fatalf("binding %q: err = %v, want errState", binding, err)
		}
	}
}

func TestUnknownStateFails(t *testing.T) {
	fx := newFlowFixture(t)
	_, code, binding := fx.begin(t)
	if _, _, _, err := fx.flow.finish(context.Background(), randomToken(), code, binding); !errors.Is(err, errState) {
		t.Fatalf("err = %v, want errState", err)
	}
}

func TestRemovedProviderFails(t *testing.T) {
	fx := newFlowFixture(t)
	state, code, binding := fx.begin(t)
	fx.cfg.ID = uuid.NewV7() // the lookup no longer finds the provider the login started with
	if _, _, _, err := fx.flow.finish(context.Background(), state, code, binding); !errors.Is(err, errState) {
		t.Fatalf("err = %v, want errState", err)
	}
}

func TestCodeNeedsTheVerifierOfThisLogin(t *testing.T) {
	fx := newFlowFixture(t)
	state, code, binding := fx.begin(t)
	// Someone who got hold of the code without the verifier cannot redeem it.
	fx.states.mu.Lock()
	p := fx.states.m[state]
	p.Verifier = "x" + p.Verifier[1:]
	fx.states.m[state] = p
	fx.states.mu.Unlock()
	if _, _, _, err := fx.flow.finish(context.Background(), state, code, binding); !errors.Is(err, errProvider) {
		t.Fatalf("err = %v, want errProvider", err)
	}
}

func TestIDTokenChecks(t *testing.T) {
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*fakeIdP){
		"nonce of another login": func(f *fakeIdP) { f.edit = func(c map[string]any) { c["nonce"] = "replayed" } },
		"no nonce":               func(f *fakeIdP) { f.edit = func(c map[string]any) { delete(c, "nonce") } },
		"another audience":       func(f *fakeIdP) { f.edit = func(c map[string]any) { c["aud"] = "someone-else" } },
		"another issuer":         func(f *fakeIdP) { f.edit = func(c map[string]any) { c["iss"] = "https://evil.example" } },
		"expired":                func(f *fakeIdP) { f.edit = func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() } },
		"foreign signature":      func(f *fakeIdP) { f.signWith = other },
		"no subject":             func(f *fakeIdP) { f.edit = func(c map[string]any) { delete(c, "sub") } },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newFlowFixture(t)
			breakIt(fx.idp)
			state, code, binding := fx.begin(t)
			if _, _, _, err := fx.flow.finish(context.Background(), state, code, binding); !errors.Is(err, errProvider) {
				t.Fatalf("err = %v, want errProvider", err)
			}
		})
	}
}

func TestEmailVerifiedAsString(t *testing.T) {
	fx := newFlowFixture(t)
	authURL, binding, err := fx.flow.begin(context.Background(), fx.cfg, "", purpose{})
	if err != nil {
		t.Fatal(err)
	}
	state, code := fx.idp.authorize(authURL, map[string]any{"sub": "u-9", "email": "bob@example.com", "email_verified": "true"})
	_, _, id, err := fx.flow.finish(context.Background(), state, code, binding)
	if err != nil || !id.EmailVerified {
		t.Fatalf("identity = %+v, err = %v", id, err)
	}
}

func TestReauthAsksTheProviderToAuthenticateAgain(t *testing.T) {
	fx := newFlowFixture(t)
	uid := uuid.NewV7()
	authURL, binding, err := fx.flow.begin(context.Background(), fx.cfg, "/o/acme/projects", purpose{Mode: modeReauth, User: uid})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	if q := u.Query(); q.Get("prompt") != "login" || q.Get("max_age") != "0" {
		t.Fatalf("reauth request %v, want prompt=login and max_age=0", q)
	}
	at := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	state, code := fx.idp.authorize(authURL, map[string]any{"sub": "u-123", "auth_time": at.Unix()})
	pending, _, id, err := fx.flow.finish(context.Background(), state, code, binding)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Mode != modeReauth || pending.User != uid {
		t.Fatalf("pending = %+v, want a reauth of %s", pending, uid)
	}
	if !id.AuthTime.Equal(at) {
		t.Fatalf("auth_time = %v, want %v", id.AuthTime, at)
	}
}
