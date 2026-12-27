// Package machine serves machine identities: AppRoles and OIDC federation
// trust rules, the logins that turn their credentials into short-lived access
// tokens, and the resolution of those tokens on every API request.
//
// Access tokens are opaque random strings. They live in Redis under their
// SHA-256 with an expiry equal to the token's own, next to the browser
// sessions: lookups on every request stay off PostgreSQL, expired tokens
// disappear by themselves, and losing Redis only means machines log in again.
package machine

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/members"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// Error codes of machine identities.
const (
	CodeIPNotAllowed      = "ip_not_allowed"
	CodeAppRoleExpired    = "approle_expired"
	CodeRenewalLimit      = "renewal_limit_reached"
	CodeNotRenewable      = "not_renewable"
	CodeOIDCTokenInvalid  = "oidc_token_invalid"
	CodeOIDCClaims        = "oidc_claims_mismatch"
	CodeOIDCAmbiguous     = "oidc_rule_ambiguous"
	CodeOIDCIssuerOffline = "oidc_issuer_unreachable"
)

// DefaultTokenTTL is how long an access token lasts unless configured.
const DefaultTokenTTL = time.Hour

// Service implements the machine identity endpoints and resolves access tokens.
type Service struct {
	DB         *db.DB
	Redis      *redis.Client
	Access     *policy.Loader
	Log        *slog.Logger
	Federation *Federation
	// TokenTTL is the lifetime of an access token; renewals extend it by the same.
	TokenTTL time.Duration
}

func (s *Service) ttl() time.Duration {
	if s.TokenTTL > 0 {
		return s.TokenTTL
	}
	return DefaultTokenTTL
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		if len(op.Tags) == 0 {
			op.Tags = []string{"machines"}
		}
		return op
	}
	const o = "/orgs/{org}"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listMachineIdentities", Method: http.MethodGet, Path: o + "/machines", Summary: "List AppRoles and OIDC trust rules"}), s.list)

	huma.Register(api.V1, reg(huma.Operation{OperationID: "createAppRole", Method: http.MethodPost, Path: o + "/approles", Summary: "Create an AppRole", Description: "Returns the Secret once; only its hash is stored.", DefaultStatus: http.StatusCreated}), s.createAppRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getAppRole", Method: http.MethodGet, Path: o + "/approles/{approle}", Summary: "Get an AppRole with its path policies"}), s.getAppRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateAppRole", Method: http.MethodPatch, Path: o + "/approles/{approle}", Summary: "Change an AppRole's name, IP allowlist, expiry or renewal limit"}), s.updateAppRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteAppRole", Method: http.MethodDelete, Path: o + "/approles/{approle}", Summary: "Delete an AppRole and its path policies", DefaultStatus: http.StatusNoContent}), s.deleteAppRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "regenerateAppRoleSecret", Method: http.MethodPost, Path: o + "/approles/{approle}/secret", Summary: "Replace an AppRole's Secret", Description: "The old Secret and every access token issued with it stop working, and the renewal count starts over. Returns the new Secret once."}), s.regenerateSecret)

	huma.Register(api.V1, reg(huma.Operation{OperationID: "createTrustRule", Method: http.MethodPost, Path: o + "/trust-rules", Summary: "Add an OIDC federation trust rule", DefaultStatus: http.StatusCreated}), s.createTrustRule)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getTrustRule", Method: http.MethodGet, Path: o + "/trust-rules/{rule}", Summary: "Get a trust rule with its path policies"}), s.getTrustRule)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateTrustRule", Method: http.MethodPatch, Path: o + "/trust-rules/{rule}", Summary: "Change a trust rule", Description: "Changing the issuer, audience or a condition ends the access tokens issued under the rule."}), s.updateTrustRule)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteTrustRule", Method: http.MethodDelete, Path: o + "/trust-rules/{rule}", Summary: "Delete a trust rule and its path policies", DefaultStatus: http.StatusNoContent}), s.deleteTrustRule)

	registerLogin(api, s)
}

// OrgPath selects an organization.
type OrgPath struct {
	Org string `path:"org" doc:"Organization slug"`
}

// MachinePolicy is a path policy granted to a machine identity.
type MachinePolicy struct {
	ID        string      `json:"id"`
	Project   members.Ref `json:"project"`
	Scope     string      `json:"scope" doc:"environment:path, e.g. prod:/ai/*"`
	Actions   []string    `json:"actions"`
	CreatedAt time.Time   `json:"created_at"`
}

// MachinesOutput lists the machine identities of an organization.
type MachinesOutput struct {
	Body struct {
		AppRoles   []AppRole   `json:"approles"`
		TrustRules []TrustRule `json:"trust_rules"`
	}
}

func (s *Service) list(ctx context.Context, in *OrgPath) (*MachinesOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.View); err != nil {
		return nil, err
	}
	rows, err := s.DB.ListMachineIdentities(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	counts, err := s.policyCounts(ctx, acc.Org.ID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := &MachinesOutput{}
	out.Body.AppRoles, out.Body.TrustRules = []AppRole{}, []TrustRule{}
	for _, m := range rows {
		switch m.Kind {
		case auth.MachineAppRole:
			out.Body.AppRoles = append(out.Body.AppRoles, appRoleView(m, counts[m.ID], now))
		case auth.MachineOIDC:
			out.Body.TrustRules = append(out.Body.TrustRules, trustRuleView(m, counts[m.ID]))
		}
	}
	return out, nil
}

func (s *Service) policyCounts(ctx context.Context, org uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := s.DB.CountMachinePathPolicies(ctx, org)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := make(map[uuid.UUID]int, len(rows))
	for _, r := range rows {
		out[r.SubjectID] = int(r.Policies)
	}
	return out, nil
}

func (s *Service) policies(ctx context.Context, org, id uuid.UUID) ([]MachinePolicy, error) {
	rows, err := s.DB.ListMachinePathPolicies(ctx, gen.ListMachinePathPoliciesParams{OrgID: org, MachineID: id})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := make([]MachinePolicy, 0, len(rows))
	for _, r := range rows {
		out = append(out, MachinePolicy{
			ID: r.ID.String(), Project: members.Ref{ID: r.ProjectID.String(), Name: r.ProjectName},
			Scope: r.Scope, Actions: r.Actions, CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// load finds a machine identity of the given kind by id, else 404.
func (s *Service) load(ctx context.Context, org uuid.UUID, id, kind string) (gen.MachineIdentity, error) {
	what := "AppRole"
	if kind == auth.MachineOIDC {
		what = "trust rule"
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		return gen.MachineIdentity{}, apierr.NotFound(what)
	}
	m, err := s.DB.GetMachineIdentity(ctx, gen.GetMachineIdentityParams{OrgID: org, ID: uid})
	if db.IsNotFound(err) || (err == nil && m.Kind != kind) {
		return gen.MachineIdentity{}, apierr.NotFound(what)
	}
	if err != nil {
		return gen.MachineIdentity{}, apierr.Internal(err)
	}
	return m, nil
}

// nameField checks a machine identity name: the same characters as project
// and environment names, so it reads the same in logs and in the CLI.
func nameField(name string) (string, *apierr.FieldError) {
	name = strings.TrimSpace(name)
	if !policy.ValidName(name) {
		f := apierr.Field("body.name", "invalid_name", "lowercase letters, digits and hyphens, at most 63")
		return name, &f
	}
	return name, nil
}

func nameTaken() *apierr.Problem {
	return apierr.Conflict(apierr.CodeNameTaken, "name taken", apierr.Field("body.name", apierr.CodeNameTaken, "another machine identity has this name"))
}

// fail passes API problems through and hides everything else.
func fail(err error) error {
	if err == nil {
		return nil
	}
	var p *apierr.Problem
	if errors.As(err, &p) {
		return p
	}
	return apierr.Internal(err)
}

func ptr[T any](v T) *T { return &v }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func sameStrings(a, b []string) bool { return slices.Equal(a, b) }
