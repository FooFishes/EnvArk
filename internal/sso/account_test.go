package sso

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

func ptr[T any](v T) *T { return &v }

func TestResolveAccount(t *testing.T) {
	github, authentik := uuid.NewV7(), uuid.NewV7()
	verified := Identity{Subject: "s-1", Email: "Grace@Example.com", EmailVerified: true}
	now := time.Now()

	// grace was added with GitHub as her login method and has not logged in yet.
	grace := gen.User{ID: uuid.NewV7(), Username: "grace", Email: ptr("grace@example.com"), IdpID: &github}
	// A local account that happens to use the same email.
	local := gen.User{ID: uuid.NewV7(), Username: "grace-local", Email: ptr("grace@example.com"), PasswordHash: ptr("hash")}
	// A user of another provider with the same email.
	other := gen.User{ID: uuid.NewV7(), Username: "grace-ak", Email: ptr("grace@example.com"), IdpID: &authentik}
	// grace after her first login.
	bound := grace
	bound.IdpSubject = ptr("s-1")

	cases := []struct {
		name     string
		id       Identity
		bound    *gen.User
		byEmail  []gen.User
		want     uuid.UUID
		wantBind bool
		err      error
	}{
		{name: "first login binds the pre-added user", id: verified, byEmail: []gen.User{local, grace, other}, want: grace.ID, wantBind: true},
		{name: "later logins use the subject", id: Identity{Subject: "s-1", Email: "changed@example.com"}, bound: &bound, want: grace.ID},
		{name: "unverified email matches nobody", id: Identity{Subject: "s-1", Email: "grace@example.com"}, byEmail: []gen.User{grace}, err: errNoAccount},
		{name: "no email matches nobody", id: Identity{Subject: "s-1", EmailVerified: true}, byEmail: []gen.User{grace}, err: errNoAccount},
		{name: "a local account is never taken over", id: verified, byEmail: []gen.User{local}, err: errNoAccount},
		{name: "a user of another provider is not matched", id: verified, byEmail: []gen.User{other}, err: errNoAccount},
		{name: "a user already bound to another subject is not matched", id: Identity{Subject: "s-2", Email: "grace@example.com", EmailVerified: true}, byEmail: []gen.User{bound}, err: errNoAccount},
		{name: "two candidates match nobody", id: verified, byEmail: []gen.User{grace, {ID: uuid.NewV7(), Email: ptr("grace@example.com"), IdpID: &github}}, err: errNoAccount},
		{name: "no account is created on the fly", id: verified, err: errNoAccount},
		{name: "a disabled user cannot log in", id: verified, byEmail: []gen.User{func() gen.User { u := grace; u.DisabledAt = &now; return u }()}, err: errDisabled},
		{name: "a disabled bound user cannot log in", id: verified, bound: func() *gen.User { u := bound; u.DisabledAt = &now; return &u }(), err: errDisabled},
		{name: "a subject bound under another provider does not count", id: verified, bound: func() *gen.User { u := bound; u.IdpID = &authentik; return &u }(), err: errNoAccount},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, bind, err := resolveAccount(github, c.id, c.bound, c.byEmail)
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
