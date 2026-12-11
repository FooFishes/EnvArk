package sso

import (
	"errors"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// TestResolveAccountAfterSwitch follows a user whose administrator changed
// their login method. The rows below are what the change leaves behind
// (SetUserProviderLogin and SetUserLocalLogin): the new provider without a
// subject and without a password, or a password without a provider.
func TestResolveAccountAfterSwitch(t *testing.T) {
	github, authentik := uuid.NewV7(), uuid.NewV7()
	email := "grace@example.com"
	atAuthentik := Identity{Subject: "ak-7", Email: "Grace@Example.com", EmailVerified: true}
	atGitHub := Identity{Subject: "gh-1", Email: email, EmailVerified: true}

	// grace logged in through GitHub before: her subject there is bound.
	before := gen.User{ID: uuid.NewV7(), Username: "grace", Email: ptr(email), IdpID: &github, IdpSubject: ptr("gh-1")}
	// Switched to Authentik.
	toAuthentik := before
	toAuthentik.IdpID, toAuthentik.IdpSubject = &authentik, nil
	// Switched to a local account.
	toLocal := before
	toLocal.IdpID, toLocal.IdpSubject, toLocal.PasswordHash = nil, nil, ptr("hash")
	// A local account switched to GitHub.
	fromLocal := gen.User{ID: uuid.NewV7(), Username: "grace", Email: ptr(email), IdpID: &github}

	cases := []struct {
		name     string
		idp      uuid.UUID
		id       Identity
		bound    *gen.User
		byEmail  []gen.User
		want     uuid.UUID
		wantBind bool
		err      error
	}{
		{name: "the new provider links the user again by email", idp: authentik, id: atAuthentik, byEmail: []gen.User{toAuthentik}, want: before.ID, wantBind: true},
		{name: "the new provider needs a verified email", idp: authentik, id: Identity{Subject: "ak-7", Email: email}, byEmail: []gen.User{toAuthentik}, err: errNoAccount},
		// The old subject finds no row: the provider and subject were replaced.
		{name: "the old provider no longer logs the user in", idp: github, id: atGitHub, byEmail: []gen.User{toAuthentik}, err: errNoAccount},
		{name: "a local account is not reached through the old provider", idp: github, id: atGitHub, byEmail: []gen.User{toLocal}, err: errNoAccount},
		{name: "a local account switched to a provider is linked by email", idp: github, id: atGitHub, byEmail: []gen.User{fromLocal}, want: fromLocal.ID, wantBind: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, bind, err := resolveAccount(c.idp, c.id, c.bound, c.byEmail)
			if !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if c.err != nil {
				return
			}
			if got.ID != c.want || bind != c.wantBind {
				t.Fatalf("got %s bind=%v, want %s bind=%v", got.Username, bind, c.want, c.wantBind)
			}
		})
	}
}
