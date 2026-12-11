package sso

import (
	"errors"
	"strings"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// Account mapping errors.
var (
	// errNoAccount means no EnvArk user may log in with this identity.
	errNoAccount = errors.New("sso: no account for this identity")
	// errDisabled means the user exists but is disabled.
	errDisabled = errors.New("sso: account disabled")
)

// resolveAccount decides which user an identity from provider idp logs in as.
//
//   - A user already bound to this provider and subject is that user.
//   - Otherwise the identity may claim a user that an administrator added with
//     this provider as login method and that no identity has claimed yet, when
//     the provider vouches for the email (email_verified) and it equals the
//     user's email. The subject is then bound to the user for good.
//   - Nothing else matches: local accounts are never reachable through single
//     sign-on, an unverified email matches nobody, two candidates match
//     nobody, and no account is created on the fly.
//
// bound is the user found by provider and subject, if any; byEmail are the
// users whose email equals the identity's email, in any login method.
func resolveAccount(idp uuid.UUID, id Identity, bound *gen.User, byEmail []gen.User) (user gen.User, bind bool, err error) {
	if bound != nil {
		if bound.IdpID == nil || *bound.IdpID != idp {
			return gen.User{}, false, errNoAccount
		}
		if bound.DisabledAt != nil {
			return gen.User{}, false, errDisabled
		}
		return *bound, false, nil
	}
	email := strings.TrimSpace(id.Email)
	if email == "" || !id.EmailVerified {
		return gen.User{}, false, errNoAccount
	}
	var match []gen.User
	for _, u := range byEmail {
		if u.IdpID == nil || *u.IdpID != idp || u.IdpSubject != nil || u.PasswordHash != nil {
			continue
		}
		if u.Email == nil || !strings.EqualFold(strings.TrimSpace(*u.Email), email) {
			continue
		}
		match = append(match, u)
	}
	if len(match) != 1 {
		return gen.User{}, false, errNoAccount
	}
	if match[0].DisabledAt != nil {
		return gen.User{}, false, errDisabled
	}
	return match[0], true, nil
}
