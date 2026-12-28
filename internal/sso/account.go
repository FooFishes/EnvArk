package sso

import (
	"errors"

	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/instance"
)

// Account mapping errors.
var (
	// errNoAccount means no EnvArk user may log in with this identity.
	errNoAccount = errors.New("sso: no account for this identity")
	// errDisabled means the user exists but is disabled.
	errDisabled = errors.New("sso: account disabled")
	// errBindRequired means an account names the email, but its owner has to
	// bind the identity by hand.
	errBindRequired = errors.New("sso: identity must be bound by the account's owner")
)

// resolved is the account a new identity gets: an existing one, or one to
// create.
type resolved struct {
	user   gen.User
	claim  bool // the first use of an account an administrator added
	create bool
}

// resolveAccount decides which account an identity that is not bound yet
// logs in as. The provider vouches for email, and rows are the accounts that
// name it.
//
//   - The account that verified the same email, or that an administrator added
//     for it and nobody has used, is the person's.
//   - An instance administrator is not reached this way: whoever runs a
//     provider could otherwise become one. They bind the identity themselves.
//   - Neither is an account in use that names the email unverified.
//   - Without an account, one is created when the email's domain is allowed.
func resolveAccount(rows []gen.ListUsersByEmailRow, email string, allowed instance.LoginPolicy) (resolved, error) {
	owner := identity.OwnerOfEmail(rows)
	switch {
	case owner.User != nil && owner.User.DisabledAt != nil:
		return resolved{}, errDisabled
	case owner.User != nil && owner.User.IsInstanceAdmin, owner.Taken:
		return resolved{}, errBindRequired
	case owner.User != nil:
		return resolved{user: *owner.User, claim: owner.Claim}, nil
	case allowed.MayCreateAccount(email):
		return resolved{create: true}, nil
	}
	return resolved{}, errNoAccount
}
