package members

import (
	"context"
	"fmt"
	"net/http"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// ResetPasswordInput is the new password of a user.
type ResetPasswordInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	User string `path:"user" doc:"Username"`
	Body struct {
		Password string `json:"password" minLength:"1" maxLength:"256"`
	}
}

func checkPassword(password string) []apierr.FieldError {
	if utf8.RuneCountInString(password) < auth.MinPasswordLength {
		return []apierr.FieldError{apierr.Field("body.password", "password_too_short", fmt.Sprintf("at least %d characters", auth.MinPasswordLength))}
	}
	return nil
}

// resetPassword sets the password of a user who forgot theirs or has none.
// Their other login methods stay; every login of the user ends.
func (s *Service) resetPassword(ctx context.Context, in *ResetPasswordInput) (*MemberOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.users", policy.Edit); err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	m, ok := v.memberByName(in.User)
	if !ok {
		return nil, apierr.NotFound("user")
	}
	if err := guardTarget(acc.Principal, m, "change your own password in your personal settings"); err != nil {
		return nil, err
	}
	if err := guardAdminLogin(v, acc.Principal, m); err != nil {
		return nil, err
	}
	if err := guardShared(acc.Principal, m.OrgCount); err != nil {
		return nil, err
	}
	if fields := checkPassword(in.Body.Password); fields != nil {
		return nil, apierr.Invalid(fields...)
	}
	// The caller knows the password they set, so they prove who they are first.
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(in.Body.Password)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := lockUnshared(ctx, q, acc.Principal, m.ID); err != nil {
			return err
		}
		// A database trigger ends the command-line logins with it.
		if err := q.SetUserPassword(ctx, gen.SetUserPasswordParams{ID: m.ID, PasswordHash: &hash}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionMemberPasswordReset, ResourceType: "user", Resource: m.Username,
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	s.endAllLogins(ctx, m.ID, m.Username)
	v, err = loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &MemberOutput{Body: v.memberSummary(v.memberByID[m.ID])}, nil
}

// guardTarget refuses changes an administrator may not make to the account
// of member m: their own (self names the change for the log), and an instance
// administrator's unless the caller is one too, since instance administrators
// answer to the instance rather than to one organization.
func guardTarget(p *auth.Principal, m gen.ListOrgMembersRow, self string) error {
	if m.ID == p.UserID {
		return apierr.Conflict(CodeSelf, self)
	}
	if m.IsInstanceAdmin && !p.IsInstanceAdmin {
		return apierr.Forbidden()
	}
	return nil
}

// guardAdminLogin refuses to set an organization administrator's password
// unless the caller is one too. A custom role that edits users could
// otherwise set a password its holder knows on the administrator's account
// and take it over. Holding the role through a user group counts.
func guardAdminLogin(v *orgView, p *auth.Principal, m gen.ListOrgMembersRow) error {
	if v.holdsBuiltin(m.ID, RoleOrgAdmin) && !v.holdsBuiltin(p.UserID, RoleOrgAdmin) {
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "only an organization administrator can set an organization administrator's password")
	}
	return nil
}

// guardShared refuses to change the email or the password of an account
// that belongs to several organizations: whoever changes them can take the
// account over, and with it what the user reaches in the other organizations.
// The user changes their own; instance administrators answer for all of them.
func guardShared(p *auth.Principal, orgs int32) error {
	if orgs > 1 && !p.IsInstanceAdmin {
		return apierr.Conflict(CodeAccountShared, "the account also belongs to other organizations")
	}
	return nil
}

// lockUnshared is guardShared inside the transaction of the change: the user
// may have joined another organization since the page was loaded.
func lockUnshared(ctx context.Context, q *gen.Queries, p *auth.Principal, uid uuid.UUID) error {
	if err := q.LockUser(ctx, uid); err != nil {
		return err
	}
	n, err := q.CountUserOrgs(ctx, uid)
	if err != nil {
		return err
	}
	return guardShared(p, n)
}

// endAllLogins ends every browser session of a user after their account
// changed under them (disabled, or given another password). Command-line
// logins end in the database change itself, by the users_end_cli_tokens
// trigger.
func (s *Service) endAllLogins(ctx context.Context, uid uuid.UUID, username string) {
	if err := s.Sessions.DeleteAllForUser(ctx, uid, ""); err != nil {
		s.Log.ErrorContext(ctx, "end the sessions of a user", "user", username, "err", err)
	}
}
