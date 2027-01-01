// Package sso serves single sign-on through OpenID Connect identity
// providers: the instance administrator's provider list, and the login that
// sends the browser to a provider and back.
package sso

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/members"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Error codes of single sign-on.
const (
	CodeSSOUnavailable = "sso_unavailable"
	CodeIdPCheckFailed = "idp_check_failed"
	CodeSSOState       = "sso_state_invalid"
	CodeSSOFailed      = "sso_failed"
	CodeSSONoAccount   = "sso_no_account"
	CodeAccountOff     = "account_disabled"
	// CodeSSOBindRequired: an account names the email, but only its owner can
	// say that the identity is theirs, by logging in and binding it.
	CodeSSOBindRequired = "sso_bind_required"
	// CodeIdentityInUse: the identity logs another account in.
	CodeIdentityInUse = "identity_in_use"
	// CodeIdentityBound: the account has an identity at the provider already.
	CodeIdentityBound = "identity_bound"
)

// CallbackPath is where identity providers send the browser back to, below
// the public address of the Web console.
const CallbackPath = "/auth/oidc/callback"

// Service implements the single sign-on endpoints.
type Service struct {
	DB       *db.DB
	Keys     *seal.Keyring
	Redis    *redis.Client
	Identity *identity.Service
	Log      *slog.Logger
	// Public is the external address of the Web console; without it single
	// sign-on is off.
	Public       config.Public
	CookieSecure bool
	// HTTPClient talks to identity providers. Defaults to one with a timeout.
	HTTPClient *http.Client

	flow *flow
}

// CallbackURL is the redirect URI to register with identity providers, or
// empty when single sign-on is off.
func (s *Service) CallbackURL() string {
	if s.Public.URL == "" {
		return ""
	}
	return s.Public.URL + CallbackPath
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	if s.HTTPClient == nil {
		s.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	s.flow = newFlow(redisStates{rdb: s.Redis}, s.HTTPClient, s.CallbackURL(), s.providerConfig)

	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"instance"}
		return op
	}
	const base = "/instance/idps"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listIdentityProviders", Method: http.MethodGet, Path: base, Summary: "List the OIDC identity providers"}), s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createIdentityProvider", Method: http.MethodPost, Path: base, Summary: "Connect an OIDC identity provider after checking it can be reached", DefaultStatus: http.StatusCreated}), s.create)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateIdentityProvider", Method: http.MethodPut, Path: base + "/{id}", Summary: "Change an OIDC identity provider after checking it can be reached"}), s.update)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteIdentityProvider", Method: http.MethodDelete, Path: base + "/{id}", Summary: "Remove an OIDC identity provider",
		Description:   "Its users can no longer log in through it, and their logins end. Refused with last_instance_admin or last_org_admin when the instance, or an organization of its users, would be left without an administrator who can log in.",
		DefaultStatus: http.StatusNoContent}), s.remove)
	registerLogin(api, s)
}

// requireAdmin allows instance administrators only: the identity providers
// belong to the instance settings group.
func requireAdmin(ctx context.Context) (*auth.Principal, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	if !p.IsInstanceAdmin {
		return nil, apierr.Forbidden()
	}
	return p, nil
}

func secretAAD(id uuid.UUID) []byte  { return []byte("envark/idp-secret/v1:" + id.String()) }
func dataKeyAAD(id uuid.UUID) []byte { return []byte("envark/idp-data-key/v1:" + id.String()) }

func (s *Service) systemKey(ctx context.Context) (crypto.Key, error) {
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return crypto.Key{}, err
	}
	return s.Keys.UnwrapSystemKey(inst.SystemKey)
}

// sealSecret encrypts a client secret with a fresh data key wrapped by the system key.
func (s *Service) sealSecret(ctx context.Context, id uuid.UUID, secret string) (ciphertext, wrapped []byte, err error) {
	sys, err := s.systemKey(ctx)
	if err != nil {
		return nil, nil, err
	}
	dk := crypto.NewKey()
	return crypto.Seal(dk, []byte(secret), secretAAD(id)), crypto.Wrap(sys, dk, dataKeyAAD(id)), nil
}

func (s *Service) openSecret(ctx context.Context, p gen.IdentityProvider) (string, error) {
	sys, err := s.systemKey(ctx)
	if err != nil {
		return "", err
	}
	dk, err := crypto.Unwrap(sys, p.ClientSecretKey, dataKeyAAD(p.ID))
	if err != nil {
		return "", err
	}
	b, err := crypto.Open(dk, p.ClientSecret, secretAAD(p.ID))
	return string(b), err
}

// providerConfig loads a provider with its secret opened.
func (s *Service) providerConfig(ctx context.Context, id uuid.UUID) (providerConfig, error) {
	p, err := s.DB.GetIdentityProvider(ctx, id)
	if err != nil {
		return providerConfig{}, err
	}
	secret, err := s.openSecret(ctx, p)
	if err != nil {
		return providerConfig{}, err
	}
	return providerConfig{ID: p.ID, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: secret}, nil
}

// IdentityProvider is a connected provider as the settings page shows it.
type IdentityProvider struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Protocol  string    `json:"protocol" enum:"oidc"`
	Issuer    string    `json:"issuer"`
	ClientID  string    `json:"client_id"`
	UserCount int       `json:"user_count" doc:"Users who can log in through this provider"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	// Users lets the removal confirmation name who would be locked out.
	Users []ProviderUser `json:"users" doc:"Users who can log in through this provider, once per organization they belong to; empty outside the provider list"`
	version.Field
}

// providerVersion covers what update changes and shows; the Client Secret
// is never shown, and an empty one keeps what is stored.
func providerVersion(name, issuer, clientID string) string {
	return version.Of(name, issuer, clientID)
}

// ProviderUser is a user with an identity at a provider.
type ProviderUser struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
	OtherLogin  bool   `json:"other_login" doc:"The user also has a password or another identity provider"`
	// Org is where an administrator can give the user a password.
	Org *ProviderUserOrg `json:"org,omitempty" doc:"An organization the user belongs to; absent for a user in none"`
}

// ProviderUserOrg names the organization of a provider user.
type ProviderUserOrg struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// providerUsers groups the users of every provider by provider id.
func providerUsers(rows []gen.ListIdentityProviderUsersRow) map[uuid.UUID][]ProviderUser {
	out := map[uuid.UUID][]ProviderUser{}
	for _, r := range rows {
		u := ProviderUser{Username: r.Username, DisplayName: r.DisplayName, OtherLogin: r.OtherLogin}
		if r.OrgSlug != nil && r.OrgName != nil {
			u.Org = &ProviderUserOrg{Slug: *r.OrgSlug, Name: *r.OrgName}
		}
		out[r.IdpID] = append(out[r.IdpID], u)
	}
	return out
}

// IdentityProvidersOutput lists identity providers.
type IdentityProvidersOutput struct {
	Body struct {
		Providers []IdentityProvider `json:"providers"`
		// CallbackURL is absent while the server has no public address.
		CallbackURL string `json:"callback_url,omitempty" doc:"Redirect URI to register with each provider; absent while ENVARK_PUBLIC_URL is not set"`
	}
}

func (s *Service) list(ctx context.Context, _ *struct{}) (*IdentityProvidersOutput, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.ListIdentityProviders(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	userRows, err := s.DB.ListIdentityProviderUsers(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	users := providerUsers(userRows)
	out := &IdentityProvidersOutput{}
	out.Body.CallbackURL = s.CallbackURL()
	out.Body.Providers = make([]IdentityProvider, 0, len(rows))
	for _, r := range rows {
		p := IdentityProvider{
			ID: r.ID.String(), Name: r.Name, Protocol: "oidc", Issuer: r.Issuer, ClientID: r.ClientID,
			UserCount: int(r.UserCount), Users: users[r.ID], UpdatedAt: r.UpdatedAt, UpdatedBy: r.UpdatedByName,
			Field: version.Field{Version: providerVersion(r.Name, r.Issuer, r.ClientID)},
		}
		if p.Users == nil {
			p.Users = []ProviderUser{}
		}
		out.Body.Providers = append(out.Body.Providers, p)
	}
	return out, nil
}

// IdentityProviderBody is the form of a provider.
type IdentityProviderBody struct {
	Name         string `json:"name" minLength:"1" maxLength:"64" doc:"Shown on the login page as Log in with <name>"`
	Issuer       string `json:"issuer" minLength:"1" maxLength:"512" doc:"Issuer URL; its /.well-known/openid-configuration must be reachable"`
	ClientID     string `json:"client_id" minLength:"1" maxLength:"256"`
	ClientSecret string `json:"client_secret,omitempty" maxLength:"1024" doc:"Required when connecting; left empty when changing, the stored secret stays"`
}

// CreateProviderInput connects a provider.
type CreateProviderInput struct {
	Body IdentityProviderBody
}

// ProviderPath selects a provider.
type ProviderPath struct {
	ID string `path:"id" format:"uuid"`
}

// UpdateProviderInput changes a provider.
type UpdateProviderInput struct {
	ID   string `path:"id" format:"uuid"`
	Body struct {
		IdentityProviderBody
		version.Given
	}
}

// ProviderOutput returns one provider.
type ProviderOutput struct {
	Body IdentityProvider
}

// validate trims the form and checks it without contacting the provider.
func (b *IdentityProviderBody) validate(creating bool) []apierr.FieldError {
	b.Name = strings.TrimSpace(b.Name)
	b.Issuer = strings.TrimSpace(b.Issuer)
	b.ClientID = strings.TrimSpace(b.ClientID)
	var fields []apierr.FieldError
	if b.Name == "" || utf8.RuneCountInString(b.Name) > 64 {
		fields = append(fields, apierr.Field("body.name", "invalid_name", "1 to 64 characters"))
	}
	if !validIssuer(b.Issuer) {
		fields = append(fields, apierr.Field("body.issuer", "invalid_issuer", "an https URL"))
	}
	if b.ClientID == "" {
		fields = append(fields, apierr.Field("body.client_id", "required", "required"))
	}
	if creating && b.ClientSecret == "" {
		fields = append(fields, apierr.Field("body.client_secret", "required", "required"))
	}
	return fields
}

// check contacts the provider and turns a failure into the problem the form shows.
func (s *Service) check(ctx context.Context, cfg providerConfig) error {
	err := checkProvider(ctx, s.HTTPClient, cfg, s.CallbackURL())
	if err == nil {
		return nil
	}
	var ce *CheckError
	if !errors.As(err, &ce) {
		return apierr.Internal(err)
	}
	s.Log.InfoContext(ctx, "identity provider check failed", "issuer", cfg.Issuer, "err", err)
	return apierr.New(http.StatusUnprocessableEntity, CodeIdPCheckFailed, "the identity provider cannot be used",
		apierr.FieldError{Location: "body." + ce.Field, Code: ce.Reason, Value: ce.Value})
}

func (s *Service) requireSSO() error {
	if s.Public.URL == "" {
		return apierr.Conflict(CodeSSOUnavailable, "set ENVARK_PUBLIC_URL to use single sign-on")
	}
	return nil
}

func (s *Service) create(ctx context.Context, in *CreateProviderInput) (*ProviderOutput, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireSSO(); err != nil {
		return nil, err
	}
	b := in.Body
	if fields := b.validate(true); len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	id := uuid.NewV7()
	if err := s.check(ctx, providerConfig{ID: id, Name: b.Name, Issuer: b.Issuer, ClientID: b.ClientID, ClientSecret: b.ClientSecret}); err != nil {
		return nil, err
	}
	ct, wrapped, err := s.sealSecret(ctx, id, b.ClientSecret)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	actor := p.UserID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateIdentityProvider(ctx, gen.CreateIdentityProviderParams{
			ID: id, Name: b.Name, Issuer: b.Issuer, ClientID: b.ClientID, ClientSecret: ct, ClientSecretKey: wrapped,
			UpdatedBy: &actor, UpdatedByName: p.Name(),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionIdpCreate, ResourceType: "idp", Resource: b.Name, Detail: map[string]any{"issuer": b.Issuer}})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "name taken", apierr.Field("body.name", apierr.CodeNameTaken, "name taken"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &ProviderOutput{Body: IdentityProvider{
		ID: id.String(), Name: b.Name, Protocol: "oidc", Issuer: b.Issuer, ClientID: b.ClientID,
		Users: []ProviderUser{}, UpdatedAt: time.Now(), UpdatedBy: p.Name(),
		Field: version.Field{Version: providerVersion(b.Name, b.Issuer, b.ClientID)},
	}}, nil
}

func (s *Service) update(ctx context.Context, in *UpdateProviderInput) (*ProviderOutput, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireSSO(); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, apierr.NotFound("identity provider")
	}
	cur, err := s.providerConfig(ctx, id)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("identity provider")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := version.Check(in.Body.Version, providerVersion(cur.Name, cur.Issuer, cur.ClientID)); err != nil {
		return nil, err
	}
	b := in.Body.IdentityProviderBody
	if fields := b.validate(false); len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	if b.ClientSecret == "" {
		b.ClientSecret = cur.ClientSecret
	}
	if err := s.check(ctx, providerConfig{ID: id, Name: b.Name, Issuer: b.Issuer, ClientID: b.ClientID, ClientSecret: b.ClientSecret}); err != nil {
		return nil, err
	}
	ct, wrapped, err := s.sealSecret(ctx, id, b.ClientSecret)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	actor := p.UserID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.UpdateIdentityProvider(ctx, gen.UpdateIdentityProviderParams{
			ID: id, Name: b.Name, Issuer: b.Issuer, ClientID: b.ClientID, ClientSecret: ct, ClientSecretKey: wrapped,
			UpdatedBy: &actor, UpdatedByName: p.Name(),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionIdpUpdate, ResourceType: "idp", Resource: b.Name, Detail: map[string]any{"issuer": b.Issuer}})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "name taken", apierr.Field("body.name", apierr.CodeNameTaken, "name taken"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.flow.forget(id)
	return &ProviderOutput{Body: IdentityProvider{
		ID: id.String(), Name: b.Name, Protocol: "oidc", Issuer: b.Issuer, ClientID: b.ClientID,
		Users: []ProviderUser{}, UpdatedAt: time.Now(), UpdatedBy: p.Name(),
		Field: version.Field{Version: providerVersion(b.Name, b.Issuer, b.ClientID)},
	}}, nil
}

// remove deletes a provider, and with it the identities bound at it. Users
// without another login method can no longer log in until an administrator
// gives them a password. The logins of its users end, except the caller's
// own session. The removal is refused when it
// would leave the instance, or an organization of its users, without an
// administrator who can log in.
func (s *Service) remove(ctx context.Context, in *ProviderPath) (*struct{}, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, apierr.NotFound("identity provider")
	}
	cur, err := s.DB.GetIdentityProvider(ctx, id)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("identity provider")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var users []uuid.UUID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		// Lock the instance administrators first, as revoking one does, so
		// the count below is not raced by a concurrent revocation.
		if _, err := q.ListInstanceAdmins(ctx); err != nil {
			return err
		}
		orgs, err := q.ListIdentityProviderUserOrgs(ctx, id)
		if err != nil {
			return err
		}
		if users, err = q.ListIdentityProviderUserIDs(ctx, id); err != nil {
			return err
		}
		for _, u := range users {
			if err := q.DeleteAllUserCLITokens(ctx, u); err != nil {
				return err
			}
			if err := q.DeleteAllUserAgentGrants(ctx, u); err != nil {
				return err
			}
		}
		if _, err := q.DeleteIdentityProvider(ctx, id); err != nil {
			return err
		}
		// The identities went with it: the instance and every organization of
		// its users must keep an administrator who can log in.
		n, err := q.CountActiveInstanceAdmins(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.Conflict(members.CodeLastInstanceAdmin, "the instance needs at least one administrator who can log in")
		}
		for _, org := range orgs {
			if err := members.CheckOrgAdmins(ctx, q, org); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionIdpDelete, ResourceType: "idp", Resource: cur.Name})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.flow.forget(id)
	for _, u := range users {
		keep := ""
		if u == p.UserID && p.Session != nil {
			keep = p.Session.ID
		}
		if err := s.Identity.Sessions.DeleteAllForUser(ctx, u, keep); err != nil {
			s.Log.ErrorContext(ctx, "end the sessions of a provider user", "user", u, "err", err)
		}
	}
	return nil, nil
}
