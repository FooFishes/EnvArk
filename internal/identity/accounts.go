package identity

import (
	"strings"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// EmailOwner is which account the person who proved an email may use.
type EmailOwner struct {
	// User is the account, nil when there is none for them.
	User *gen.User
	// Claim: an administrator added the account for this email and nobody has
	// used it yet. The person makes it theirs, and the email verified.
	Claim bool
	// Taken: an account in use names the email without having verified it.
	// It may or may not be theirs, so they get neither that account nor a
	// second one.
	Taken bool
}

// OwnerOfEmail picks from the accounts that name an email.
func OwnerOfEmail(rows []gen.ListUsersByEmailRow) EmailOwner {
	var unclaimed []gen.User
	for _, r := range rows {
		if r.User.EmailVerifiedAt != nil {
			return EmailOwner{User: &r.User}
		}
		if r.Unclaimed {
			unclaimed = append(unclaimed, r.User)
		}
	}
	if len(unclaimed) == 1 {
		return EmailOwner{User: &unclaimed[0], Claim: true}
	}
	return EmailOwner{Taken: len(rows) > 0}
}

// UsernameFrom makes a valid username of a name a provider gives, or of the
// part of an email before the '@'.
func UsernameFrom(name, email string) string {
	for _, s := range []string{name, email} {
		s, _, _ = strings.Cut(s, "@")
		s = strings.Map(func(c rune) rune {
			switch {
			case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
				return c
			case c >= 'A' && c <= 'Z':
				return c + 'a' - 'A'
			}
			return -1
		}, s)
		if s = strings.Trim(s, "._-"); s != "" {
			return s[:min(len(s), 56)] // room for a number that tells it from others
		}
	}
	return "user"
}
