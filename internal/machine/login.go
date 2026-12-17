package machine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

func registerLogin(api *httpapi.API, s *Service) {
	tags := []string{"machine-auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "machineLoginAppRole", Method: http.MethodPost, Path: "/auth/machine/approle",
		Summary: "Log in with an AppRole's Client ID and Secret", Tags: tags,
		Description: "Returns a short-lived access token. Send it as Authorization: Bearer <token> to the operations that accept machine identities. " +
			"Fails when the client address is outside the IP allowlist, the AppRole has expired, or it has used up its renewals.",
	}, s.loginAppRole)
	huma.Register(api.V1, huma.Operation{
		OperationID: "machineLoginOIDC", Method: http.MethodPost, Path: "/auth/machine/oidc",
		Summary: "Exchange a CI pipeline's OIDC token for an access token", Tags: tags,
		Description: "Verifies the token's signature against the issuer's keys, its issuer, audience and expiry, and matches its repository, branch and environment against the organization's trust rules.",
	}, s.loginOIDC)
	huma.Register(api.V1, huma.Operation{
		OperationID: "machineRenewToken", Method: http.MethodPost, Path: "/auth/machine/renew",
		Summary: "Extend the caller's access token", Tags: tags, Security: httpapi.MachineAuth,
		Description: "AppRole tokens only. Each renewal counts against the AppRole's renewal limit.",
	}, s.renew)
	huma.Register(api.V1, huma.Operation{
		OperationID: "machineGetToken", Method: http.MethodGet, Path: "/auth/machine/token",
		Summary: "Describe the caller's access token", Tags: tags, Security: httpapi.MachineAuth,
	}, s.tokenInfo)
	huma.Register(api.V1, huma.Operation{
		OperationID: "machineRevokeToken", Method: http.MethodDelete, Path: "/auth/machine/token",
		Summary: "End the caller's access token", Tags: tags, Security: httpapi.MachineAuth, DefaultStatus: http.StatusNoContent,
	}, s.revoke)
}

// tokenRecord is what Redis keeps for an access token.
type tokenRecord struct {
	MachineID  uuid.UUID `json:"mid"`
	OrgID      uuid.UUID `json:"org"`
	Kind       string    `json:"kind"`
	Generation int32     `json:"gen"`
	IssuedAt   time.Time `json:"iat"`
	ExpiresAt  time.Time `json:"exp"`
}

var errNoToken = errors.New("machine: no such token")

func tokenKey(id string) string { return "envark:machine-token:" + id }

func (s *Service) saveToken(ctx context.Context, id string, rec tokenRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	ttl := time.Until(rec.ExpiresAt)
	if ttl <= 0 {
		return errNoToken
	}
	return s.Redis.Set(ctx, tokenKey(id), b, ttl).Err()
}

func (s *Service) loadToken(ctx context.Context, id string) (tokenRecord, error) {
	var rec tokenRecord
	b, err := s.Redis.Get(ctx, tokenKey(id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return rec, errNoToken
	}
	if err != nil {
		return rec, err
	}
	if json.Unmarshal(b, &rec) != nil {
		return rec, errNoToken
	}
	return rec, nil
}

// issue creates an access token for m. It never outlives an AppRole.
func (s *Service) issue(ctx context.Context, m gen.MachineIdentity, now time.Time) (string, tokenRecord, error) {
	exp := now.Add(s.ttl())
	if m.ExpiresAt != nil && m.ExpiresAt.Before(exp) {
		exp = *m.ExpiresAt
	}
	token := randomToken(tokenPrefix)
	id, _ := tokenID(token)
	rec := tokenRecord{MachineID: m.ID, OrgID: m.OrgID, Kind: m.Kind, Generation: m.TokenGeneration, IssuedAt: now, ExpiresAt: exp}
	if err := s.saveToken(ctx, id, rec); err != nil {
		return "", rec, err
	}
	return token, rec, nil
}

// Resolve implements httpapi.MachineTokens: the token must be known and
// unexpired, its identity must still exist with the same credentials, and an
// AppRole must still be valid and reached from an allowed address.
func (s *Service) Resolve(ctx context.Context, token, clientIP string) (*auth.Principal, error) {
	id, ok := tokenID(token)
	if !ok {
		return nil, apierr.Unauthenticated()
	}
	rec, err := s.loadToken(ctx, id)
	if errors.Is(err, errNoToken) {
		return nil, apierr.Unauthenticated()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	m, err := s.DB.GetMachineIdentityByID(ctx, rec.MachineID)
	if db.IsNotFound(err) {
		return nil, apierr.Unauthenticated()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	now := time.Now()
	if m.TokenGeneration != rec.Generation || !now.Before(rec.ExpiresAt) {
		return nil, apierr.Unauthenticated()
	}
	if m.Kind == auth.MachineAppRole {
		if p := checkAppRole(m, now, clientIP, false); p != nil {
			return nil, p
		}
	}
	return principalOf(m, id), nil
}

func principalOf(m gen.MachineIdentity, tokenID string) *auth.Principal {
	return &auth.Principal{Machine: &auth.Machine{ID: m.ID, OrgID: m.OrgID, Name: m.Name, Kind: m.Kind, TokenID: tokenID}}
}

// MachineRef names a machine identity.
type MachineRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind" enum:"approle,oidc"`
}

// MachineToken is an access token and what it stands for.
type MachineToken struct {
	AccessToken string     `json:"access_token" doc:"Send as Authorization: Bearer <token>"`
	TokenType   string     `json:"token_type" enum:"Bearer"`
	ExpiresAt   time.Time  `json:"expires_at"`
	ExpiresIn   int        `json:"expires_in" doc:"Seconds until the token expires"`
	Org         string     `json:"org" doc:"Slug of the organization the identity belongs to"`
	Identity    MachineRef `json:"identity"`
	Renewable   bool       `json:"renewable" doc:"Whether machineRenewToken can extend it (AppRole tokens)"`
}

// MachineTokenOutput returns a new access token.
type MachineTokenOutput struct {
	Body MachineToken
}

func (s *Service) tokenOutput(ctx context.Context, m gen.MachineIdentity, token string, rec tokenRecord) (*MachineTokenOutput, error) {
	org, err := s.DB.GetOrgByID(ctx, m.OrgID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &MachineTokenOutput{Body: MachineToken{
		AccessToken: token, TokenType: "Bearer", ExpiresAt: rec.ExpiresAt,
		ExpiresIn: int(time.Until(rec.ExpiresAt).Seconds()), Org: org.Slug,
		Identity:  MachineRef{ID: m.ID.String(), Name: m.Name, Kind: m.Kind},
		Renewable: m.Kind == auth.MachineAppRole,
	}}, nil
}

// AppRoleLoginInput carries AppRole credentials.
type AppRoleLoginInput struct {
	Body struct {
		ClientID string `json:"client_id" minLength:"1" maxLength:"64"`
		Secret   string `json:"secret" minLength:"1" maxLength:"128"`
	}
}

func (s *Service) loginAppRole(ctx context.Context, in *AppRoleLoginInput) (*MachineTokenOutput, error) {
	clientID := strings.TrimSpace(in.Body.ClientID)
	m, err := s.DB.GetAppRoleByClientID(ctx, &clientID)
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	found := err == nil
	if !found || !verifySecret(m.SecretHash, in.Body.Secret) {
		ev := audit.Event{
			Action: audit.ActionMachineLoginFailed, ResourceType: "machine", Resource: clientID, Result: audit.ResultFailure,
			ActorName: clientID, ActorType: "machine", Detail: map[string]any{"method": auth.MachineAppRole, "reason": apierr.CodeInvalidCredentials},
		}
		if found {
			ev.OrgID, ev.Resource, ev.ActorName = &m.OrgID, m.Name, m.Name
		}
		audit.RecordBestEffort(ctx, s.DB.Queries, s.Log, ev)
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "wrong Client ID or Secret")
	}
	now := time.Now()
	if p := checkAppRole(m, now, audit.ClientIP(ctx), true); p != nil {
		s.loginFailed(ctx, m, p.Code)
		return nil, p
	}
	token, rec, err := s.issue(ctx, m, now)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.loggedIn(ctx, m, rec, map[string]any{"method": auth.MachineAppRole})
	return s.tokenOutput(ctx, m, token, rec)
}

// loginFailed records a refused login of a known identity.
func (s *Service) loginFailed(ctx context.Context, m gen.MachineIdentity, reason string, extra ...map[string]any) {
	detail := map[string]any{"method": m.Kind, "reason": reason}
	for _, e := range extra {
		for k, v := range e {
			detail[k] = v
		}
	}
	audit.RecordBestEffort(ctx, s.DB.Queries, s.Log, audit.Event{
		OrgID: &m.OrgID, Action: audit.ActionMachineLoginFailed, ResourceType: "machine", Resource: m.Name,
		Result: audit.ResultFailure, ActorName: m.Name, ActorType: "machine", Detail: detail,
	})
}

// loggedIn records a login and when it happened.
func (s *Service) loggedIn(ctx context.Context, m gen.MachineIdentity, rec tokenRecord, detail map[string]any) {
	if err := s.DB.TouchMachineAuth(ctx, m.ID); err != nil {
		s.Log.WarnContext(ctx, "record machine login", "err", err)
	}
	detail["expires_at"] = rec.ExpiresAt
	actx := auth.WithPrincipal(ctx, principalOf(m, ""))
	audit.RecordBestEffort(actx, s.DB.Queries, s.Log, audit.Event{
		OrgID: &m.OrgID, Action: audit.ActionMachineLogin, ResourceType: "machine", Resource: m.Name, Detail: detail,
	})
}

// OIDCLoginInput carries a pipeline's OIDC token.
type OIDCLoginInput struct {
	Body struct {
		Org   string `json:"org" minLength:"1" maxLength:"64" doc:"Slug of the organization whose trust rules apply"`
		Token string `json:"token" minLength:"1" maxLength:"16384" doc:"The JWT issued by the CI platform"`
		Rule  string `json:"rule,omitempty" maxLength:"63" doc:"Name of the trust rule to use; needed only when several rules match"`
	}
}

func (s *Service) loginOIDC(ctx context.Context, in *OIDCLoginInput) (*MachineTokenOutput, error) {
	invalid := apierr.New(http.StatusUnauthorized, CodeOIDCTokenInvalid, "the OIDC token is not valid")
	org, err := s.DB.GetOrgBySlug(ctx, strings.TrimSpace(in.Body.Org))
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("organization")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// The token is signed by the issuer exactly as it names itself, which is
	// what discovery must confirm; rules store it without a trailing slash.
	rawIss, err := unverifiedIssuer(in.Body.Token)
	if err != nil {
		return nil, invalid
	}
	iss := strings.TrimSuffix(rawIss, "/")
	rows, err := s.DB.ListTrustRulesByIssuer(ctx, gen.ListTrustRulesByIssuerParams{OrgID: org.ID, Issuer: &iss})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	byID := map[uuid.UUID]gen.MachineIdentity{}
	var rules []trustRule
	for _, m := range rows {
		if in.Body.Rule != "" && !strings.EqualFold(m.Name, in.Body.Rule) {
			continue
		}
		byID[m.ID] = m
		rules = append(rules, ruleOf(m))
	}
	// Tokens of issuers no rule trusts are refused without contacting the issuer.
	if len(rules) == 0 {
		return nil, invalid
	}
	fed := s.Federation
	if fed == nil {
		fed = NewFederation()
		s.Federation = fed
	}
	claims, err := fed.Verify(ctx, rawIss, in.Body.Token)
	if errors.Is(err, errIssuerUnreachable) {
		s.Log.WarnContext(ctx, "reach OIDC issuer", "issuer", iss, "err", err)
		return nil, apierr.New(http.StatusBadGateway, CodeOIDCIssuerOffline, "the OIDC issuer could not be reached")
	}
	if err != nil {
		return nil, invalid
	}
	rule, err := matchRules(rules, claims)
	seen := map[string]any{"repository": claims.Repository, "ref": claims.Ref, "environment": claims.Environment}
	switch {
	case errors.Is(err, errAmbiguousRules):
		return nil, apierr.Conflict(CodeOIDCAmbiguous, "several trust rules match the token; name one in rule")
	case err != nil:
		// No single identity was refused: the pipeline itself is named after the token's subject.
		seen["method"], seen["reason"] = auth.MachineOIDC, CodeOIDCClaims
		actor := cmpOr(claims.Subject, claims.Repository)
		audit.RecordBestEffort(ctx, s.DB.Queries, s.Log, audit.Event{
			OrgID: &org.ID, Action: audit.ActionMachineLoginFailed, ResourceType: "machine",
			Resource: cmpOr(in.Body.Rule, claims.Repository), Result: audit.ResultFailure,
			ActorName: cmpOr(actor, "oidc"), ActorType: "machine", Detail: seen,
		})
		return nil, apierr.New(http.StatusForbidden, CodeOIDCClaims, "the token's repository, branch or environment does not match a trust rule")
	}
	m := byID[rule.ID]
	token, rec, err := s.issue(ctx, m, time.Now())
	if err != nil {
		return nil, apierr.Internal(err)
	}
	seen["method"] = auth.MachineOIDC
	s.loggedIn(ctx, m, rec, seen)
	return s.tokenOutput(ctx, m, token, rec)
}

// RenewOutput reports a renewed access token.
type RenewOutput struct {
	Body struct {
		ExpiresAt   time.Time `json:"expires_at"`
		ExpiresIn   int       `json:"expires_in" doc:"Seconds until the token expires"`
		Renewals    int       `json:"renewals" doc:"Renewals used, including this one"`
		MaxRenewals int       `json:"max_renewals"`
	}
}

func (s *Service) renew(ctx context.Context, _ *struct{}) (*RenewOutput, error) {
	p := auth.FromContext(ctx)
	if !p.IsMachine() {
		return nil, apierr.Unauthenticated()
	}
	if p.Machine.Kind != auth.MachineAppRole {
		return nil, apierr.Conflict(CodeNotRenewable, "only AppRole tokens can be renewed; exchange a new OIDC token instead")
	}
	rec, err := s.loadToken(ctx, p.Machine.TokenID)
	if errors.Is(err, errNoToken) {
		return nil, apierr.Unauthenticated()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &RenewOutput{}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		row, err := q.RenewAppRole(ctx, p.Machine.ID)
		if db.IsNotFound(err) {
			m, err := q.GetMachineIdentityByID(ctx, p.Machine.ID)
			if err != nil {
				return err
			}
			if pr := checkAppRole(m, time.Now(), audit.ClientIP(ctx), true); pr != nil {
				return pr
			}
			return apierr.New(http.StatusForbidden, CodeRenewalLimit, "the AppRole has used up its renewals")
		}
		if err != nil {
			return err
		}
		// Each renewal adds the token lifetime to the current expiry.
		rec.ExpiresAt = rec.ExpiresAt.Add(s.ttl())
		if row.ExpiresAt != nil && row.ExpiresAt.Before(rec.ExpiresAt) {
			rec.ExpiresAt = *row.ExpiresAt
		}
		out.Body.ExpiresAt, out.Body.Renewals, out.Body.MaxRenewals = rec.ExpiresAt, int(row.Renewals), int(deref(row.MaxRenewals))
		return audit.Record(ctx, q, audit.Event{
			OrgID: &p.Machine.OrgID, Action: audit.ActionMachineRenew, ResourceType: "machine", Resource: p.Machine.Name,
			Detail: map[string]any{"renewals": row.Renewals, "max_renewals": deref(row.MaxRenewals), "expires_at": rec.ExpiresAt},
		})
	})
	if err != nil {
		var prob *apierr.Problem
		if errors.As(err, &prob) && prob.Status < 500 {
			if m, gerr := s.DB.GetMachineIdentityByID(ctx, p.Machine.ID); gerr == nil {
				s.loginFailed(ctx, m, prob.Code, map[string]any{"renewal": true})
			}
		}
		return nil, fail(err)
	}
	if err := s.saveToken(ctx, p.Machine.TokenID, rec); err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.ExpiresIn = int(time.Until(rec.ExpiresAt).Seconds())
	return out, nil
}

// TokenInfoOutput describes the caller's access token.
type TokenInfoOutput struct {
	Body struct {
		Identity    MachineRef `json:"identity"`
		Org         string     `json:"org"`
		IssuedAt    time.Time  `json:"issued_at"`
		ExpiresAt   time.Time  `json:"expires_at"`
		Renewable   bool       `json:"renewable"`
		Renewals    *int       `json:"renewals,omitempty" doc:"AppRole only: renewals used"`
		MaxRenewals *int       `json:"max_renewals,omitempty" doc:"AppRole only"`
	}
}

func (s *Service) tokenInfo(ctx context.Context, _ *struct{}) (*TokenInfoOutput, error) {
	p := auth.FromContext(ctx)
	if !p.IsMachine() {
		return nil, apierr.Unauthenticated()
	}
	rec, err := s.loadToken(ctx, p.Machine.TokenID)
	if errors.Is(err, errNoToken) {
		return nil, apierr.Unauthenticated()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	m, err := s.DB.GetMachineIdentityByID(ctx, p.Machine.ID)
	if err != nil {
		return nil, apierr.Unauthenticated()
	}
	org, err := s.DB.GetOrgByID(ctx, m.OrgID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &TokenInfoOutput{}
	out.Body.Identity = MachineRef{ID: m.ID.String(), Name: m.Name, Kind: m.Kind}
	out.Body.Org, out.Body.IssuedAt, out.Body.ExpiresAt = org.Slug, rec.IssuedAt, rec.ExpiresAt
	if m.Kind == auth.MachineAppRole {
		out.Body.Renewable = true
		out.Body.Renewals, out.Body.MaxRenewals = ptr(int(m.Renewals)), ptr(int(deref(m.MaxRenewals)))
	}
	return out, nil
}

func (s *Service) revoke(ctx context.Context, _ *struct{}) (*struct{}, error) {
	p := auth.FromContext(ctx)
	if !p.IsMachine() {
		return nil, apierr.Unauthenticated()
	}
	if err := s.Redis.Del(ctx, tokenKey(p.Machine.TokenID)).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
