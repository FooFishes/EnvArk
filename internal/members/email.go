package members

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

func registerEmail(api *httpapi.API, reg func(huma.Operation) huma.Operation, s *Service) {
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "changeMemberEmail", Method: http.MethodPut, Path: "/orgs/{org}/members/{user}/email",
		Summary:     "Change a user's email",
		Description: "The user's logins stay. A user still waiting for their first login through an identity provider is linked by the new email.",
	}), s.changeEmail)
}

// ChangeMemberEmailInput is a user's new email.
type ChangeMemberEmailInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	User string `path:"user" doc:"Username"`
	Body struct {
		Email string `json:"email" maxLength:"254" doc:"The new email; empty removes it, except for users of an identity provider"`
		version.Given
	}
}

// checkMemberEmail validates the email (trimmed) an administrator gives the
// user cur, by the rules of adding a user: a filled-in email must look like
// one, and a user of an identity provider keeps one.
func checkMemberEmail(cur MemberSummary, email string) error {
	switch {
	case email == "" && cur.LoginMethod == LoginSSO:
		return apierr.Invalid(apierr.Field("body.email", CodeEmailRequired, "users of an identity provider need an email"))
	case email != "" && !instance.ValidEmail(email):
		return apierr.Invalid(apierr.Field("body.email", "invalid_email", "not an email address"))
	}
	return nil
}

// changeEmail sets the email of a user of the organization. Like disabling,
// it is not for the caller's own account (that is 个人设置) nor, unless the
// caller is one too, an instance administrator's. No login of the user ends.
func (s *Service) changeEmail(ctx context.Context, in *ChangeMemberEmailInput) (*MemberOutput, error) {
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
	if err := guardTarget(acc.Principal, m, "change your own email in your personal settings"); err != nil {
		return nil, err
	}
	if err := guardShared(acc.Principal, m.OrgCount); err != nil {
		return nil, err
	}
	cur := v.memberSummary(m)
	if err := version.Check(in.Body.Version, cur.Version); err != nil {
		return nil, err
	}
	email := strings.TrimSpace(in.Body.Email)
	if err := checkMemberEmail(cur, email); err != nil {
		return nil, err
	}
	if email == cur.Email {
		return &MemberOutput{Body: cur}, nil
	}
	user, err := s.DB.GetUserByID(ctx, m.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// A user still waiting for the first login through their provider is
	// linked by this email then: as when adding a user, no other user of the
	// provider may be waiting with the same one.
	if user.IdpID != nil && user.IdpSubject == nil && email != "" {
		n, err := s.DB.CountOtherUnboundProviderUsersByEmail(ctx, gen.CountOtherUnboundProviderUsersByEmailParams{IdpID: user.IdpID, ID: user.ID, Email: email})
		if err != nil {
			return nil, apierr.Internal(err)
		}
		if n > 0 {
			return nil, apierr.Invalid(apierr.Field("body.email", CodeEmailTaken, "another user of this provider waits for this email"))
		}
	}
	var next *string
	if email != "" {
		next = &email
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := lockUnshared(ctx, q, acc.Principal, m.ID); err != nil {
			return err
		}
		if err := q.SetUserEmail(ctx, gen.SetUserEmailParams{ID: m.ID, Email: next}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionMemberEmailChange, ResourceType: "user", Resource: m.Username,
			Detail: map[string]any{"from_email": cur.Email, "to_email": email},
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	v, err = loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &MemberOutput{Body: v.memberSummary(v.memberByID[m.ID])}, nil
}
