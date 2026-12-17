package members

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
)

// Codes of the instance administrator operations.
const (
	CodeLastInstanceAdmin = "last_instance_admin"
	CodeUserDisabled      = "user_disabled"
)

func registerInstanceAdmins(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"instance"}
		return op
	}
	const p = "/instance/admins"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listInstanceAdmins", Method: http.MethodGet, Path: p, Summary: "List the instance administrators"}), s.listInstanceAdmins)
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "grantInstanceAdmin", Method: http.MethodPost, Path: p, Summary: "Make a user an instance administrator",
		Description: "Needs a recent identity check.", DefaultStatus: http.StatusCreated,
	}), s.grantInstanceAdmin)
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "revokeInstanceAdmin", Method: http.MethodDelete, Path: p + "/{user}", Summary: "Take instance administration away from a user",
		Description: "Needs a recent identity check. The last instance administrator who can log in stays.", DefaultStatus: http.StatusNoContent,
	}), s.revokeInstanceAdmin)
}

func requireInstanceAdmin(ctx context.Context) (*auth.Principal, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	if !p.IsInstanceAdmin || p.IsMachine() {
		return nil, apierr.Forbidden()
	}
	return p, nil
}

// InstanceAdmin is one instance administrator.
type InstanceAdmin struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName string  `json:"display_name"`
	Email       *string `json:"email,omitempty"`
	Disabled    bool    `json:"disabled"`
	CanLogIn    bool    `json:"can_log_in" doc:"Enabled, with a password or an identity provider; a user of a removed identity provider cannot log in"`
	You         bool    `json:"you" doc:"The caller"`
}

// InstanceAdminsOutput lists the instance administrators.
type InstanceAdminsOutput struct {
	Body struct {
		Admins []InstanceAdmin `json:"admins"`
	}
}

func (s *Service) listInstanceAdmins(ctx context.Context, _ *struct{}) (*InstanceAdminsOutput, error) {
	p, err := requireInstanceAdmin(ctx)
	if err != nil {
		return nil, err
	}
	out := &InstanceAdminsOutput{}
	out.Body.Admins = []InstanceAdmin{}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		rows, err := q.ListInstanceAdmins(ctx)
		for _, r := range rows {
			out.Body.Admins = append(out.Body.Admins, InstanceAdmin{
				ID: r.ID.String(), Username: r.Username, DisplayName: r.DisplayName, Email: r.Email,
				Disabled: r.DisabledAt != nil, CanLogIn: r.CanLogIn, You: r.ID == p.UserID,
			})
		}
		return err
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}

// GrantInstanceAdminInput names the user.
type GrantInstanceAdminInput struct {
	Body struct {
		Username string `json:"username" minLength:"1" maxLength:"64"`
	}
}

func (s *Service) grantInstanceAdmin(ctx context.Context, in *GrantInstanceAdminInput) (*struct{}, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	u, err := s.DB.GetUserByUsername(ctx, in.Body.Username)
	if db.IsNotFound(err) {
		return nil, apierr.Invalid(apierr.Field("body.username", apierr.CodeNotFound, "no such user"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if u.DisabledAt != nil {
		return nil, apierr.Invalid(apierr.Field("body.username", CodeUserDisabled, "the user is disabled"))
	}
	if u.IsInstanceAdmin {
		return nil, nil
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.SetInstanceAdmin(ctx, gen.SetInstanceAdminParams{ID: u.ID, IsInstanceAdmin: true}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionInstanceAdminGrant, ResourceType: "user", Resource: u.Username})
	})
	return nil, fail(err)
}

// RevokeInstanceAdminInput names the user.
type RevokeInstanceAdminInput struct {
	User string `path:"user" doc:"Username"`
}

func (s *Service) revokeInstanceAdmin(ctx context.Context, in *RevokeInstanceAdminInput) (*struct{}, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		admins, err := q.ListInstanceAdmins(ctx)
		if err != nil {
			return err
		}
		var target *gen.ListInstanceAdminsRow
		active := 0
		for i, a := range admins {
			if equalFold(a.Username, in.User) {
				target = &admins[i]
			}
			if a.CanLogIn {
				active++
			}
		}
		if target == nil {
			return apierr.NotFound("instance administrator")
		}
		if target.CanLogIn && active <= 1 {
			return apierr.Conflict(CodeLastInstanceAdmin, "the instance needs at least one administrator who can log in")
		}
		if err := q.SetInstanceAdmin(ctx, gen.SetInstanceAdminParams{ID: target.ID, IsInstanceAdmin: false}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionInstanceAdminRevoke, ResourceType: "user", Resource: target.Username})
	})
	return nil, fail(err)
}
