package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/policy"
)

func registerOrgs(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "createOrg", Method: http.MethodPost, Path: "/orgs",
		Summary:     "Create an organization with the caller as its administrator",
		Description: "Only instance administrators may create organizations.",
		Tags:        []string{"orgs"}, DefaultStatus: http.StatusCreated, Security: httpapi.SessionAuth,
	}, s.createOrg)
}

// CreateOrgInput names the new organization.
type CreateOrgInput struct {
	Body struct {
		Name string `json:"name" minLength:"1" maxLength:"64"`
	}
}

// CreateOrgOutput is the new organization.
type CreateOrgOutput struct {
	Body OrgRef
}

func (s *Service) createOrg(ctx context.Context, in *CreateOrgInput) (*CreateOrgOutput, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	if !p.IsInstanceAdmin || p.IsMachine() {
		return nil, apierr.Forbidden()
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		return nil, apierr.Invalid(apierr.Field("body.name", "required", "organization name is required"))
	}
	id, slug := uuid.NewV7(), instance.NewOrgSlug()
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		// The organization key is wrapped under the root key the instance
		// uses, and a rotation waits until the organization is stored.
		if err := instance.LockRootKey(ctx, q, s.Keys); err != nil {
			return err
		}
		key, err := s.Keys.WrapOrgKey(id, crypto.NewKey())
		if err != nil {
			return err
		}
		if err := q.CreateOrg(ctx, gen.CreateOrgParams{
			ID: id, Slug: slug, Name: name, MasterKey: key, Settings: json.RawMessage(`{}`),
		}); err != nil {
			return err
		}
		if err := q.AddOrgMember(ctx, gen.AddOrgMemberParams{OrgID: id, UserID: p.UserID}); err != nil {
			return err
		}
		role := policy.RoleOrgAdmin
		if err := q.CreateRoleBinding(ctx, gen.CreateRoleBindingParams{
			ID: uuid.NewV7(), OrgID: id, BuiltinRole: &role, SubjectType: "user", SubjectID: p.UserID,
		}); err != nil {
			return err
		}
		// Both logs hold it: the instance's says who creates organizations,
		// the organization's how it began.
		for _, org := range []*uuid.UUID{nil, &id} {
			if err := audit.Record(ctx, q, audit.Event{
				OrgID: org, Action: audit.ActionOrgCreate, ResourceType: "org", Resource: name,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return nil, prob
		}
		return nil, apierr.Internal(err)
	}
	return &CreateOrgOutput{Body: OrgRef{Slug: slug, Name: name}}, nil
}
