package sso

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"uuid"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
)

// BindingCookie ties a started login to the browser that started it.
const BindingCookie = "envark_sso"

const bindingPath = httpapi.Prefix + "/auth/oidc"

func registerLogin(api *httpapi.API, s *Service) {
	tags := []string{"auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "startSSOLogin", Method: http.MethodPost, Path: "/auth/oidc/{provider}/start",
		Summary:     "Start logging in through an identity provider",
		Description: "Returns the provider's authorization URL for the browser to open. The provider sends the browser back to the Web console's /auth/oidc/callback, which passes state and code to finishSSOLogin.",
		Tags:        tags,
	}, s.start)
	huma.Register(api.V1, huma.Operation{
		OperationID: "finishSSOLogin", Method: http.MethodPost, Path: "/auth/oidc/callback",
		Summary: "Finish logging in through an identity provider", Tags: tags,
	}, s.callback)
}

// bindingCookie sets (or with maxAge < 0 clears) the browser binding.
func (s *Service) bindingCookie(value string, maxAge int) http.Cookie {
	return http.Cookie{
		Name: BindingCookie, Value: value, Path: bindingPath, HttpOnly: true,
		Secure: s.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	}
}

// localPath keeps only paths on this site as the place to return to.
func localPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return ""
	}
	return p
}

// StartInput selects the provider and where to land after login.
type StartInput struct {
	Provider string `path:"provider" format:"uuid"`
	Body     struct {
		Redirect string `json:"redirect,omitempty" maxLength:"2048" doc:"Console path to open after login"`
	}
}

// StartOutput sends the browser to the provider.
type StartOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		AuthorizationURL string `json:"authorization_url" doc:"Open this URL in the browser"`
	}
}

func (s *Service) start(ctx context.Context, in *StartInput) (*StartOutput, error) {
	if err := s.requireSSO(); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(in.Provider)
	if err != nil {
		return nil, apierr.NotFound("identity provider")
	}
	cfg, err := s.providerConfig(ctx, id)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("identity provider")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	authURL, binding, err := s.flow.begin(ctx, cfg, localPath(in.Body.Redirect))
	if err != nil {
		s.Log.WarnContext(ctx, "start single sign-on", "provider", cfg.Name, "err", err)
		return nil, apierr.New(http.StatusBadGateway, CodeSSOFailed, "the identity provider cannot be reached")
	}
	out := &StartOutput{SetCookie: s.bindingCookie(binding, int(loginTTL.Seconds()))}
	out.Body.AuthorizationURL = authURL
	return out, nil
}

// CallbackInput is what the provider passed back through the browser.
type CallbackInput struct {
	Binding string `cookie:"envark_sso" doc:"Set by startSSOLogin"`
	Body    struct {
		State string `json:"state" minLength:"1" maxLength:"512"`
		Code  string `json:"code" minLength:"1" maxLength:"4096"`
	}
}

// CallbackOutput completes the login like a password login does.
type CallbackOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      struct {
		identity.LoginResult
		Username string `json:"username" doc:"The EnvArk user the identity logged in as"`
		Redirect string `json:"redirect,omitempty" doc:"Console path to open, as passed to startSSOLogin"`
	}
}

func (s *Service) callback(ctx context.Context, in *CallbackInput) (*CallbackOutput, error) {
	if err := s.requireSSO(); err != nil {
		return nil, err
	}
	clear := s.bindingCookie("", -1)
	pending, cfg, id, err := s.flow.finish(ctx, in.Body.State, in.Body.Code, in.Binding)
	switch {
	case errors.Is(err, errState):
		s.Log.InfoContext(ctx, "single sign-on state rejected", "err", err)
		return nil, apierr.New(http.StatusBadRequest, CodeSSOState, "the login expired or was started in another browser")
	case errors.Is(err, errProvider):
		s.Log.WarnContext(ctx, "single sign-on rejected", "provider", cfg.Name, "err", err)
		s.recordFailure(ctx, cfg, Identity{}, "provider_rejected")
		return nil, apierr.New(http.StatusUnauthorized, CodeSSOFailed, "the identity provider did not complete the login")
	case err != nil:
		return nil, apierr.Internal(err)
	}
	user, err := s.account(ctx, cfg.ID, id)
	switch {
	case errors.Is(err, errNoAccount):
		s.recordFailure(ctx, cfg, id, "no_account")
		return nil, apierr.New(http.StatusForbidden, CodeSSONoAccount, "no EnvArk user for this identity")
	case errors.Is(err, errDisabled):
		s.recordFailure(ctx, cfg, id, "disabled")
		return nil, apierr.New(http.StatusForbidden, CodeAccountOff, "the user is disabled")
	case err != nil:
		return nil, apierr.Internal(err)
	}
	cookie, res, err := s.Identity.BeginSession(ctx, user)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &CallbackOutput{SetCookie: []http.Cookie{cookie, clear}}
	out.Body.LoginResult = res
	out.Body.Username = user.Username
	out.Body.Redirect = pending.Redirect
	return out, nil
}

// account finds the user for an identity and binds the subject on a first login.
func (s *Service) account(ctx context.Context, idp uuid.UUID, id Identity) (gen.User, error) {
	var bound *gen.User
	u, err := s.DB.GetUserByIdentity(ctx, gen.GetUserByIdentityParams{IdpID: &idp, Subject: id.Subject})
	switch {
	case err == nil:
		bound = &u
	case !db.IsNotFound(err):
		return gen.User{}, err
	}
	var byEmail []gen.User
	if bound == nil && id.Email != "" && id.EmailVerified {
		if byEmail, err = s.DB.ListUsersByEmail(ctx, id.Email); err != nil {
			return gen.User{}, err
		}
	}
	user, bind, err := resolveAccount(idp, id, bound, byEmail)
	if err != nil || !bind {
		return user, err
	}
	n, err := s.DB.BindUserIdentity(ctx, gen.BindUserIdentityParams{ID: user.ID, IdpID: &idp, Subject: id.Subject})
	if db.IsUniqueViolation(err, "") || (err == nil && n == 0) {
		// Another identity claimed the user, or this one is bound elsewhere, meanwhile.
		return gen.User{}, errNoAccount
	}
	if err != nil {
		return gen.User{}, err
	}
	user.IdpSubject = &id.Subject
	return user, nil
}

func (s *Service) recordFailure(ctx context.Context, cfg providerConfig, id Identity, reason string) {
	actor := id.Email
	if actor == "" {
		actor = id.Subject
	}
	if actor == "" {
		actor = cfg.Name
	}
	audit.RecordBestEffort(ctx, s.DB.Queries, s.Log, audit.Event{
		Action: audit.ActionLoginFailed, ResourceType: "idp", Resource: cfg.Name, Result: audit.ResultFailure,
		ActorName: actor, Detail: map[string]any{"reason": reason, "subject": id.Subject},
	})
}
