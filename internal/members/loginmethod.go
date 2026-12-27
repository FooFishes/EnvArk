package members

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Error codes of a login method change.
const (
	// CodeLoginUnchanged: the user already logs in the requested way.
	CodeLoginUnchanged = "login_method_unchanged"
	// CodeEmailRequired: the user has no email, so no provider login can be
	// linked to them.
	CodeEmailRequired = "email_required"
	// CodeEmailTaken: another user of the provider waits for a first login
	// with the same email, so neither would be linked.
	CodeEmailTaken = "email_taken"
)

// LoginMethodBody is the login method a user is switched to.
type LoginMethodBody struct {
	LoginMethod string `json:"login_method" enum:"local,sso" doc:"local: a password the administrator sets now; sso: an identity provider"`
	IdP         string `json:"idp,omitempty" doc:"Identity provider id; required for sso"`
	Password    string `json:"password,omitempty" maxLength:"256" doc:"New initial password; required for local, not allowed for sso"`
}

// ChangeLoginMethodInput switches a user to another login method.
type ChangeLoginMethodInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	User string `path:"user" doc:"Username"`
	Body struct {
		LoginMethodBody
		version.Given
	}
}

// changeLoginMethod switches a user between a local account and the identity
// providers. The user's roles, groups and path policies stay; every login of
// the user ends.
func (s *Service) changeLoginMethod(ctx context.Context, in *ChangeLoginMethodInput) (*MemberOutput, error) {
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
	if err := guardTarget(acc.Principal, m, "cannot change your own login method"); err != nil {
		return nil, err
	}
	if err := guardAdminLogin(v, acc.Principal, m); err != nil {
		return nil, err
	}
	if err := guardShared(acc.Principal, m.OrgCount); err != nil {
		return nil, err
	}
	if err := version.Check(in.Body.Version, v.memberSummary(m).Version); err != nil {
		return nil, err
	}
	// Whoever changes a login method can set a password they know on the
	// account, so the caller proves who they are first.
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	b := in.Body.LoginMethodBody
	var idp *gen.IdentityProvider
	if b.LoginMethod == LoginSSO {
		if idp, err = s.findProvider(ctx, b.IdP); err != nil {
			return nil, apierr.Internal(err)
		}
	}
	cur := v.memberSummary(m)
	if err := checkLoginChange(b, cur, idp); err != nil {
		return nil, err
	}
	var hash string
	if idp != nil {
		// Two users waiting for the same email would both be passed over at
		// the first login, as when adding a user.
		n, err := s.DB.CountUnboundProviderUsersByEmail(ctx, gen.CountUnboundProviderUsersByEmailParams{IdpID: &idp.ID, Email: strings.TrimSpace(cur.Email)})
		if err != nil {
			return nil, apierr.Internal(err)
		}
		if n > 0 {
			return nil, apierr.Conflict(CodeEmailTaken, "another user of this provider waits for this email")
		}
	} else if hash, err = auth.HashPassword(b.Password); err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := lockUnshared(ctx, q, acc.Principal, m.ID); err != nil {
			return err
		}
		var err error
		if idp != nil {
			err = q.SetUserProviderLogin(ctx, gen.SetUserProviderLoginParams{ID: m.ID, IdpID: idp.ID})
		} else {
			err = q.SetUserLocalLogin(ctx, gen.SetUserLocalLoginParams{ID: m.ID, PasswordHash: hash})
		}
		if err != nil {
			return err
		}
		// Switching between two providers leaves the password untouched, so
		// the trigger that ends command-line logins on a new password does
		// not fire: end them here, in the same transaction.
		if err := q.DeleteAllUserCLITokens(ctx, m.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionMemberLoginMethodChange, ResourceType: "user", Resource: m.Username,
			Detail: loginChangeDetail(cur, idp),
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

// findProvider loads the provider an id names, or nil when there is none.
func (s *Service) findProvider(ctx context.Context, id string) (*gen.IdentityProvider, error) {
	pid, err := uuid.Parse(id)
	if err != nil {
		return nil, nil
	}
	p, err := s.DB.GetIdentityProvider(ctx, pid)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// checkLoginChange validates switching the user cur to the login method in b.
// idp is the provider b names, nil when b names none that exists.
//
//   - A local account needs a new initial password; a provider login has none.
//   - The new method must differ from the current one: the same provider again
//     is refused like local to local.
//   - A provider login needs the user's email: the first login through the
//     provider is linked to the user by the email the provider verified.
func checkLoginChange(b LoginMethodBody, cur MemberSummary, idp *gen.IdentityProvider) error {
	sso := b.LoginMethod == LoginSSO
	var fields []apierr.FieldError
	switch {
	case !sso && utf8.RuneCountInString(b.Password) < auth.MinPasswordLength:
		fields = append(fields, apierr.Field("body.password", "password_too_short", fmt.Sprintf("at least %d characters", auth.MinPasswordLength)))
	case sso && b.Password != "":
		fields = append(fields, apierr.Field("body.password", "password_not_allowed", "users of an identity provider have no password"))
	}
	if sso && idp == nil {
		fields = append(fields, apierr.Field("body.idp", "idp_not_found", "no such identity provider"))
	}
	if len(fields) > 0 {
		return apierr.Invalid(fields...)
	}
	same := cur.LoginMethod == LoginLocal
	if sso {
		same = cur.LoginMethod == LoginSSO && cur.IdP != nil && cur.IdP.ID == idp.ID.String()
	}
	if same {
		return apierr.Conflict(CodeLoginUnchanged, "the user already logs in this way")
	}
	if sso && strings.TrimSpace(cur.Email) == "" {
		return apierr.Conflict(CodeEmailRequired, "the provider's verified email identifies the user on the next login")
	}
	return nil
}

// loginChangeDetail is the audit detail of a change: the old and the new
// login method, with their providers.
func loginChangeDetail(cur MemberSummary, idp *gen.IdentityProvider) map[string]any {
	d := map[string]any{"from_method": cur.LoginMethod, "to_method": LoginLocal}
	if cur.IdP != nil {
		d["from_idp"] = cur.IdP.Name
	}
	if idp != nil {
		d["to_method"] = LoginSSO
		d["to_idp"] = idp.Name
	}
	return d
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

// guardAdminLogin refuses to change an organization administrator's login
// method unless the caller is one too. A custom role that edits users could
// otherwise set a password its holder knows on the administrator's account
// and take it over. Holding the role through a user group counts.
func guardAdminLogin(v *orgView, p *auth.Principal, m gen.ListOrgMembersRow) error {
	if v.holdsBuiltin(m.ID, RoleOrgAdmin) && !v.holdsBuiltin(p.UserID, RoleOrgAdmin) {
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "only an organization administrator can change an organization administrator's login method")
	}
	return nil
}

// guardShared refuses to change the email or the login method of an account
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
// changed under them (disabled, or switched to another login method).
// Command-line logins end in the database change itself: the
// users_end_cli_tokens trigger on disable, DeleteAllUserCLITokens on a login
// method change.
func (s *Service) endAllLogins(ctx context.Context, uid uuid.UUID, username string) {
	if err := s.Sessions.DeleteAllForUser(ctx, uid, ""); err != nil {
		s.Log.ErrorContext(ctx, "end the sessions of a user", "user", username, "err", err)
	}
}
