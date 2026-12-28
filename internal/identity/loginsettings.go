package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/version"
)

const (
	// CodeLoginMethodRequired: at least one way of logging in stays allowed.
	CodeLoginMethodRequired = "login_method_required"
	// CodeNoAdminLogin: no instance administrator could log in any more.
	CodeNoAdminLogin = "last_instance_admin"
)

func registerLoginSettings(api *httpapi.API, s *Service) {
	const p = "/instance/login"
	tags := []string{"instance"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "getLoginSettings", Method: http.MethodGet, Path: p, Tags: tags, Security: httpapi.SessionAuth,
		Summary: "The allowed ways of logging in",
	}, s.getLoginSettings)
	huma.Register(api.V1, huma.Operation{
		OperationID: "updateLoginSettings", Method: http.MethodPut, Path: p, Tags: tags, Security: httpapi.SessionAuth,
		Summary:     "Choose the allowed ways of logging in",
		Description: "Takes effect at the next login: sessions, passwords and bound identities stay. Refused with last_instance_admin when no instance administrator could log in any more.",
	}, s.updateLoginSettings)
}

// LoginSettingsOutput is the login policy of the instance.
type LoginSettingsOutput struct {
	Body struct {
		instance.LoginPolicy
		Missing string `json:"missing,omitempty" enum:"mail_not_configured,public_url_missing" doc:"What the server lacks to mail links; they are not offered without it"`
		version.Field
	}
}

func (s *Service) loginSettings(raw json.RawMessage) (*LoginSettingsOutput, error) {
	policy, err := instance.LoginPolicyOf(raw)
	if err != nil {
		return nil, err
	}
	out := &LoginSettingsOutput{}
	out.Body.LoginPolicy = policy
	out.Body.Missing = s.mailMissing(raw)
	out.Body.Version = version.Of(policy)
	return out, nil
}

func (s *Service) getLoginSettings(ctx context.Context, _ *struct{}) (*LoginSettingsOutput, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	raw, err := s.DB.GetInstanceSettings(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out, err := s.loginSettings(raw)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}

// UpdateLoginSettingsInput replaces the login policy.
type UpdateLoginSettingsInput struct {
	Body struct {
		instance.LoginPolicy
		version.Given
	}
}

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// checkLoginPolicy validates a policy and returns it with its domains in
// lower case, sorted and without repeats.
func checkLoginPolicy(p instance.LoginPolicy) (instance.LoginPolicy, error) {
	var fields []apierr.FieldError
	domains := []string{}
	for i, d := range p.AllowedDomains {
		d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
		if len(d) > 253 || !domainPattern.MatchString(d) {
			fields = append(fields, apierr.Field("body.allowed_domains["+strconv.Itoa(i)+"]", "invalid_domain", "not a domain"))
			continue
		}
		domains = append(domains, d)
	}
	if len(fields) > 0 {
		return p, apierr.Invalid(fields...)
	}
	if !p.Password && !p.SSO && !p.Passkey && !p.EmailLink {
		return p, apierr.Conflict(CodeLoginMethodRequired, "allow at least one way of logging in")
	}
	slices.Sort(domains)
	p.AllowedDomains = slices.Compact(domains)
	return p, nil
}

func (s *Service) updateLoginSettings(ctx context.Context, in *UpdateLoginSettingsInput) (*LoginSettingsOutput, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	// Whoever decides how people log in, and whose domain gets accounts,
	// proves who they are first.
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	next, err := checkLoginPolicy(in.Body.LoginPolicy)
	if err != nil {
		return nil, err
	}
	var out *LoginSettingsOutput
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		// Locks the instance administrators, as revoking one does.
		if _, err := q.ListInstanceAdmins(ctx); err != nil {
			return err
		}
		raw, err := q.GetInstanceSettings(ctx)
		if err != nil {
			return err
		}
		if out, err = s.loginSettings(raw); err != nil {
			return err
		}
		if err := version.Check(in.Body.Version, out.Body.Version); err != nil {
			return err
		}
		if next.EmailLink && !out.Body.EmailLink && out.Body.Missing != "" {
			return apierr.Conflict(out.Body.Missing, "login links cannot be mailed")
		}
		if version.Of(next) == out.Body.Version {
			return nil
		}
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err := q.SetInstanceLogin(ctx, b); err != nil {
			return err
		}
		n, err := q.CountActiveInstanceAdmins(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.Conflict(CodeNoAdminLogin, "no instance administrator could log in")
		}
		out.Body.LoginPolicy, out.Body.Version = next, version.Of(next)
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionInstanceLogin, ResourceType: "instance", Resource: "login", Detail: map[string]any{
				"password": next.Password, "sso": next.SSO, "passkey": next.Passkey, "email_link": next.EmailLink,
				"allowed_domains": next.AllowedDomains,
			},
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}

// notFound turns a missing row into the not_found answer.
func notFound(err error, what string) error {
	if db.IsNotFound(err) {
		return apierr.NotFound(what)
	}
	return err
}
