package sso

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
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
		OperationID: "startSSOReauth", Method: http.MethodPost, Path: "/auth/oidc/reauth",
		Summary:     "Confirm identity again through the user's identity provider",
		Description: "For users without a password: the provider authenticates them again and finishSSOLogin then counts as a recent verification of the current session.",
		Tags:        tags, Security: httpapi.BrowserAuth,
	}, s.startReauth)
	huma.Register(api.V1, huma.Operation{
		OperationID: "finishSSOLogin", Method: http.MethodPost, Path: "/auth/oidc/callback",
		Summary: "Finish logging in (or confirming identity) through an identity provider", Tags: tags,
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

// SSOStartInput selects the provider and where to land after login.
type SSOStartInput struct {
	Provider string `path:"provider" format:"uuid"`
	Body     struct {
		Redirect string `json:"redirect,omitempty" maxLength:"2048" doc:"Console path to open after login"`
	}
}

// SSOStartOutput sends the browser to the provider.
type SSOStartOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		AuthorizationURL string `json:"authorization_url" doc:"Open this URL in the browser"`
	}
}

func (s *Service) start(ctx context.Context, in *SSOStartInput) (*SSOStartOutput, error) {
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
	return s.begin(ctx, cfg, in.Body.Redirect, nil)
}

func (s *Service) begin(ctx context.Context, cfg providerConfig, redirect string, reauth *uuid.UUID) (*SSOStartOutput, error) {
	authURL, binding, err := s.flow.begin(ctx, cfg, localPath(redirect), reauth)
	if err != nil {
		s.Log.WarnContext(ctx, "start single sign-on", "provider", cfg.Name, "err", err)
		return nil, apierr.New(http.StatusBadGateway, CodeSSOFailed, "the identity provider cannot be reached")
	}
	out := &SSOStartOutput{SetCookie: s.bindingCookie(binding, int(loginTTL.Seconds()))}
	out.Body.AuthorizationURL = authURL
	return out, nil
}

// SSOReauthInput says where to return after the provider confirmed the user.
type SSOReauthInput struct {
	Body struct {
		Redirect string `json:"redirect,omitempty" maxLength:"2048" doc:"Console path to open afterwards"`
	}
}

// startReauth sends a user who logs in through an identity provider back to
// it to confirm their identity, for operations that need a recent
// verification. The provider is asked to authenticate them again.
func (s *Service) startReauth(ctx context.Context, in *SSOReauthInput) (*SSOStartOutput, error) {
	if err := s.requireSSO(); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	user, err := s.DB.GetUserByID(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if user.IdpID == nil {
		return nil, apierr.Conflict(apierr.CodeConflict, "the user does not log in through an identity provider")
	}
	if s.Identity.Locked(ctx, user.Username) {
		return nil, identity.ErrLocked()
	}
	cfg, err := s.providerConfig(ctx, *user.IdpID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.begin(ctx, cfg, in.Body.Redirect, &user.ID)
}

// SSOCallbackInput is what the provider passed back through the browser.
type SSOCallbackInput struct {
	Binding string `cookie:"envark_sso" doc:"Set by startSSOLogin"`
	Session string `cookie:"envark_session" doc:"The session to confirm, after startSSOReauth"`
	Body    struct {
		State string `json:"state" minLength:"1" maxLength:"512"`
		Code  string `json:"code" minLength:"1" maxLength:"4096"`
	}
}

// SSOCallbackOutput completes the login like a password login does.
type SSOCallbackOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      struct {
		identity.LoginResult
		Username string `json:"username" doc:"The EnvArk user the identity logged in as"`
		Redirect string `json:"redirect,omitempty" doc:"Console path to open, as passed to startSSOLogin"`
		Reauth   bool   `json:"reauth,omitempty" doc:"The current session was confirmed again; no new session was created"`
	}
}

// reauthMaxAge bounds how long ago the provider may have authenticated the
// person for a re-verification to count.
const reauthMaxAge = 5 * time.Minute

func (s *Service) callback(ctx context.Context, in *SSOCallbackInput) (*SSOCallbackOutput, error) {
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
	if pending.Reauth {
		return s.finishReauth(ctx, in.Session, pending, cfg, id, clear)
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
	// Failed attempts lock the account for every way of logging in.
	if s.Identity.Locked(ctx, user.Username) {
		s.recordFailure(ctx, cfg, id, "locked")
		return nil, identity.ErrLocked()
	}
	cookie, res, err := s.Identity.BeginSession(ctx, user)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// As with a password, the count starts over only once the login is complete.
	if !res.MFARequired {
		s.Identity.ClearFailures(ctx, user.Username)
	}
	out := &SSOCallbackOutput{SetCookie: []http.Cookie{cookie, clear}}
	out.Body.LoginResult = res
	out.Body.Username = user.Username
	out.Body.Redirect = pending.Redirect
	return out, nil
}

// finishReauth marks the session as recently verified when the provider
// authenticated the same person again just now.
func (s *Service) finishReauth(ctx context.Context, token string, pending pendingLogin, cfg providerConfig, id Identity, clear http.Cookie) (*SSOCallbackOutput, error) {
	sess, err := s.Identity.Sessions.Lookup(ctx, token)
	switch {
	case errors.Is(err, auth.ErrNoSession):
		return nil, apierr.Unauthenticated()
	case err != nil:
		return nil, apierr.Internal(err)
	case sess.MFAPending || sess.UserID != pending.User:
		return nil, apierr.Unauthenticated()
	}
	user, err := s.DB.GetUserByIdentity(ctx, gen.GetUserByIdentityParams{IdpID: &cfg.ID, Subject: id.Subject})
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	if err != nil || user.ID != pending.User {
		s.Log.InfoContext(ctx, "single sign-on reauth by another identity", "provider", cfg.Name)
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "the provider confirmed another identity")
	}
	if user.DisabledAt != nil {
		return nil, apierr.New(http.StatusForbidden, CodeAccountOff, "the user is disabled")
	}
	if s.Identity.Locked(ctx, user.Username) {
		return nil, identity.ErrLocked()
	}
	if id.AuthTime.IsZero() || time.Since(id.AuthTime) > reauthMaxAge {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "the provider did not authenticate the user again")
	}
	sess.VerifiedAt = time.Now()
	if err := s.Identity.Sessions.Update(ctx, sess); err != nil {
		return nil, apierr.Internal(err)
	}
	s.Identity.ClearFailures(ctx, user.Username)
	out := &SSOCallbackOutput{SetCookie: []http.Cookie{clear}}
	out.Body.Username = user.Username
	out.Body.Redirect = pending.Redirect
	out.Body.Reauth = true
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
