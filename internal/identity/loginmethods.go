package identity

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
)

// Error codes of the login methods.
const (
	// CodeLoginMethodDisabled: the instance does not allow this way of
	// logging in.
	CodeLoginMethodDisabled = "login_method_disabled"
	// CodeLastLoginMethod: without it the account could not log in.
	CodeLastLoginMethod = "last_login_method"
	// CodeAdminPassword: an instance administrator keeps a password, which
	// unsealing asks for.
	CodeAdminPassword = "admin_password_required"
)

// ErrMethodDisabled is the answer to a login the instance does not allow.
func ErrMethodDisabled() error {
	return apierr.New(http.StatusForbidden, CodeLoginMethodDisabled, "the instance does not allow this way of logging in")
}

// LoginPolicy loads which ways of logging in the instance allows.
func (s *Service) LoginPolicy(ctx context.Context) (instance.LoginPolicy, error) {
	raw, err := s.DB.GetInstanceSettings(ctx)
	if err != nil {
		return instance.LoginPolicy{}, err
	}
	return instance.LoginPolicyOf(raw)
}

func registerLoginMethods(api *httpapi.API, s *Service) {
	me := []string{"me"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "removePassword", Method: http.MethodDelete, Path: "/me/password",
		Summary:     "Remove the password",
		Description: "Needs a recent verification. Refused with last_login_method when no allowed login method would be left, and with admin_password_required for instance administrators. Other logins of the user end.",
		Tags:        me, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.removePassword)
	huma.Register(api.V1, huma.Operation{
		OperationID: "unbindIdentity", Method: http.MethodDelete, Path: "/me/identities/{provider}",
		Summary:     "Unbind an identity provider",
		Description: "Needs a recent verification. Refused with last_login_method when no allowed login method would be left. Other logins of the user end.",
		Tags:        me, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.unbindIdentity)
}

// BoundIdentity is an identity provider the user can log in through.
type BoundIdentity struct {
	ID         string     `json:"id" doc:"Identity provider id"`
	Name       string     `json:"name" doc:"Identity provider name"`
	Email      string     `json:"email,omitempty" doc:"The account at the provider, as it last named it"`
	BoundAt    time.Time  `json:"bound_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func (s *Service) boundIdentities(ctx context.Context, uid uuid.UUID) ([]BoundIdentity, error) {
	rows, err := s.DB.ListUserIdentities(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]BoundIdentity, 0, len(rows))
	for _, r := range rows {
		out = append(out, BoundIdentity{ID: r.IdpID.String(), Name: r.Name, Email: r.Email, BoundAt: r.CreatedAt, LastUsedAt: r.LastUsedAt})
	}
	return out, nil
}

// removeMethod takes a login method of the caller away with remove, unless
// none would be left. The logins it may have opened end, the caller's stays.
func (s *Service) removeMethod(ctx context.Context, p *auth.Principal, remove func(q *gen.Queries) error) error {
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		// Two removals must not each count on the method the other removes.
		if err := q.LockUser(ctx, p.UserID); err != nil {
			return err
		}
		if err := remove(q); err != nil {
			return err
		}
		left, err := q.CanUserLogIn(ctx, p.UserID)
		if err != nil {
			return err
		}
		if !left {
			return apierr.Conflict(CodeLastLoginMethod, "no other allowed login method would be left")
		}
		if err := q.DeleteAllUserAgentGrants(ctx, p.UserID); err != nil {
			return err
		}
		return q.DeleteAllUserCLITokens(ctx, p.UserID)
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return prob
	}
	if err != nil {
		return apierr.Internal(err)
	}
	if err := s.Sessions.DeleteAllForUser(ctx, p.UserID, p.Session.ID); err != nil {
		s.Log.ErrorContext(ctx, "end other sessions", "err", err)
	}
	return nil
}

func (s *Service) removePassword(ctx context.Context, _ *struct{}) (*struct{}, error) {
	p := auth.FromContext(ctx)
	if p.IsInstanceAdmin {
		return nil, apierr.Conflict(CodeAdminPassword, "instance administrators keep a password to unseal the server")
	}
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	return nil, s.removeMethod(ctx, p, func(q *gen.Queries) error { return q.RemoveUserPassword(ctx, p.UserID) })
}

// IdentityPath selects an identity provider.
type IdentityPath struct {
	Provider string `path:"provider" format:"uuid"`
}

func (s *Service) unbindIdentity(ctx context.Context, in *IdentityPath) (*struct{}, error) {
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	id, err := uuid.Parse(in.Provider)
	if err != nil {
		return nil, apierr.NotFound("bound identity")
	}
	return nil, s.removeMethod(ctx, p, func(q *gen.Queries) error {
		idp, err := q.GetIdentityProvider(ctx, id)
		if err != nil {
			return notFound(err, "bound identity")
		}
		n, err := q.DeleteUserIdentity(ctx, gen.DeleteUserIdentityParams{UserID: p.UserID, IdpID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.NotFound("bound identity")
		}
		return audit.RecordForUser(ctx, q, &p.UserID, audit.Event{
			Action: audit.ActionIdentityUnbind, ResourceType: "user", Resource: p.Username, Detail: map[string]any{"idp": idp.Name},
		})
	})
}
