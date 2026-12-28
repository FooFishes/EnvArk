package sso

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/instance"
)

func TestResolveAccount(t *testing.T) {
	now := time.Now()
	email := "grace@example.com"
	account := func(verified, unclaimed bool, change func(*gen.User)) gen.ListUsersByEmailRow {
		u := gen.User{ID: uuid.NewV7(), Username: "grace", Email: &email}
		if verified {
			u.EmailVerifiedAt = &now
		}
		if change != nil {
			change(&u)
		}
		return gen.ListUsersByEmailRow{User: u, Unclaimed: unclaimed}
	}
	disabled := func(u *gen.User) { u.DisabledAt = &now }
	admin := func(u *gen.User) { u.IsInstanceAdmin = true }
	type rows = []gen.ListUsersByEmailRow

	cases := []struct {
		name    string
		rows    rows
		domains []string
		user    bool // the first row
		claim   bool
		create  bool
		err     error
	}{
		{name: "the account that verified the email", rows: rows{account(true, false, nil)}, user: true},
		{name: "a verified email comes before an added account", rows: rows{account(true, false, nil), account(false, true, nil)}, user: true},
		{name: "an added account nobody used is claimed", rows: rows{account(false, true, nil)}, user: true, claim: true},
		{name: "next to an account in use that names the email", rows: rows{account(false, true, nil), account(false, false, nil)}, user: true, claim: true},
		{name: "two added accounts", rows: rows{account(false, true, nil), account(false, true, nil)}, err: errBindRequired},
		{name: "an account in use with the email unverified", rows: rows{account(false, false, nil)}, domains: []string{"example.com"}, err: errBindRequired},
		{name: "an instance administrator binds by hand", rows: rows{account(true, false, admin)}, err: errBindRequired},
		{name: "a disabled account", rows: rows{account(true, false, disabled)}, domains: []string{"example.com"}, err: errDisabled},
		{name: "a disabled account nobody used", rows: rows{account(false, true, disabled)}, err: errDisabled},
		{name: "no account and no allowed domain", err: errNoAccount},
		{name: "no account and another domain", domains: []string{"ample.com", "example.org"}, err: errNoAccount},
		{name: "no account in an allowed domain", domains: []string{"example.com"}, create: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := resolveAccount(c.rows, "Grace@Example.com", instance.LoginPolicy{AllowedDomains: c.domains})
			if !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if c.user != (got.user.ID != uuid.Nil()) || c.user && got.user.ID != c.rows[0].User.ID || got.claim != c.claim || got.create != c.create {
				t.Fatalf("got %+v", got)
			}
		})
	}
}
