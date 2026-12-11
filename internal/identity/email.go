package identity

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
)

// CodeEmailFromIdP: users of an identity provider cannot change their own
// email; an organization administrator changes it on the user detail page.
const CodeEmailFromIdP = "email_managed_by_idp"

func registerEmail(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "changeEmail", Method: http.MethodPut, Path: "/me/email",
		Summary:     "Fill in, change or remove the email",
		Description: "Needs a recent verification. Users of an identity provider cannot change their own email.",
		Tags:        []string{"me"}, DefaultStatus: http.StatusNoContent, Security: httpapi.SessionAuth,
	}, s.changeEmail)
}

// ChangeEmailInput is the caller's new email.
type ChangeEmailInput struct {
	Body struct {
		Email string `json:"email" maxLength:"254" doc:"The new email; empty removes it"`
	}
}

// checkOwnEmail validates a user's change of their own email to email
// (trimmed): the user must log in with a password rather than through an
// identity provider, and a filled-in email must look like one.
func checkOwnEmail(user gen.User, email string) error {
	if user.IdpID != nil {
		return apierr.Conflict(CodeEmailFromIdP, "users of an identity provider cannot change their own email")
	}
	if email != "" && !instance.ValidEmail(email) {
		return apierr.Invalid(apierr.Field("body.email", "invalid_email", "not an email address"))
	}
	return nil
}

// changeEmail sets the caller's email. Their logins stay as they are.
func (s *Service) changeEmail(ctx context.Context, in *ChangeEmailInput) (*struct{}, error) {
	p := auth.FromContext(ctx)
	user, err := s.DB.GetUserByID(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	email := strings.TrimSpace(in.Body.Email)
	if err := checkOwnEmail(user, email); err != nil {
		return nil, err
	}
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	before := ""
	if user.Email != nil {
		before = *user.Email
	}
	if email == before {
		return nil, nil
	}
	var next *string
	if email != "" {
		next = &email
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.SetUserEmail(ctx, gen.SetUserEmailParams{ID: user.ID, Email: next}); err != nil {
			return err
		}
		// The account belongs to no single organization: every organization
		// of the user sees the change, as with command-line logins; a user of
		// none leaves one record of the instance.
		orgs, err := q.ListUserOrgs(ctx, user.ID)
		if err != nil {
			return err
		}
		e := audit.Event{
			Action: audit.ActionMemberEmailChange, ResourceType: "user", Resource: user.Username,
			Detail: map[string]any{"from_email": before, "to_email": email},
		}
		if len(orgs) == 0 {
			return audit.Record(ctx, q, e)
		}
		for _, o := range orgs {
			e.OrgID = &o.ID
			if err := audit.Record(ctx, q, e); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
