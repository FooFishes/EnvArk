package sso

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/instance"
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
		Summary:     "Confirm identity again through a bound identity provider",
		Description: "The provider authenticates the user again and finishSSOLogin then counts as a recent verification of the current session.",
		Tags:        tags, Security: httpapi.BrowserAuth,
	}, s.startReauth)
	huma.Register(api.V1, huma.Operation{
		OperationID: "startIdentityBinding", Method: http.MethodPost, Path: "/me/identities/{provider}/start",
		Summary:     "Start binding an identity provider as a login method",
		Description: "Needs a recent verification. finishSSOLogin binds the identity the provider confirms to the user of the current session; its email need not be the account's.",
		Tags:        []string{"me"}, Security: httpapi.BrowserAuth,
	}, s.startBinding)
	huma.Register(api.V1, huma.Operation{
		OperationID: "finishSSOLogin", Method: http.MethodPost, Path: "/auth/oidc/callback",
		Summary: "Finish logging in, confirming identity or binding through an identity provider", Tags: tags,
	}, s.callback)
}

// bindingCookie sets (or with maxAge < 0 clears) the browser binding.
func (s *Service) bindingCookie(value string, maxAge int) http.Cookie {
	return http.Cookie{
		Name: BindingCookie, Value: value, Path: bindingPath, HttpOnly: true,
		Secure: s.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	}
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
	cfg, err := s.offered(ctx, in.Provider)
	if err != nil {
		return nil, err
	}
	return s.begin(ctx, cfg, in.Body.Redirect, purpose{})
}

// offered loads a provider to log in through, while the instance allows it.
func (s *Service) offered(ctx context.Context, provider string) (providerConfig, error) {
	var none providerConfig
	if err := s.requireSSO(); err != nil {
		return none, err
	}
	allowed, err := s.Identity.LoginPolicy(ctx)
	if err != nil {
		return none, apierr.Internal(err)
	}
	if !allowed.SSO {
		return none, identity.ErrMethodDisabled()
	}
	id, err := uuid.Parse(provider)
	if err != nil {
		return none, apierr.NotFound("identity provider")
	}
	cfg, err := s.providerConfig(ctx, id)
	if db.IsNotFound(err) {
		return none, apierr.NotFound("identity provider")
	}
	if err != nil {
		return none, apierr.Internal(err)
	}
	return cfg, nil
}

// startBinding sends the caller to a provider to add their identity there as
// a login method.
func (s *Service) startBinding(ctx context.Context, in *SSOStartInput) (*SSOStartOutput, error) {
	cfg, err := s.offered(ctx, in.Provider)
	if err != nil {
		return nil, err
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	bound, err := s.DB.ListUserIdentities(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if slices.ContainsFunc(bound, func(b gen.ListUserIdentitiesRow) bool { return b.IdpID == cfg.ID }) {
		return nil, errBound()
	}
	return s.begin(ctx, cfg, in.Body.Redirect, purpose{Mode: modeBind, User: p.UserID})
}

func errBound() error {
	return apierr.Conflict(CodeIdentityBound, "the account has an identity at this provider")
}

func (s *Service) begin(ctx context.Context, cfg providerConfig, redirect string, why purpose) (*SSOStartOutput, error) {
	authURL, binding, err := s.flow.begin(ctx, cfg, identity.LocalPath(redirect), why)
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
		Provider string `json:"provider,omitempty" format:"uuid" doc:"One of the user's bound identity providers; left out, the first one"`
		Redirect string `json:"redirect,omitempty" maxLength:"2048" doc:"Console path to open afterwards"`
	}
}

// startReauth sends a user to an identity provider they have bound to confirm their identity, for operations that need a recent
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
	bound, err := s.DB.ListUserIdentities(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	i := slices.IndexFunc(bound, func(b gen.ListUserIdentitiesRow) bool {
		return in.Body.Provider == "" || b.IdpID.String() == in.Body.Provider
	})
	if i < 0 {
		return nil, apierr.Conflict(apierr.CodeConflict, "the user has not bound this identity provider")
	}
	if s.Identity.Locked(ctx, user.Username) {
		return nil, identity.ErrLocked()
	}
	cfg, err := s.providerConfig(ctx, bound[i].IdpID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.begin(ctx, cfg, in.Body.Redirect, purpose{Mode: modeReauth, User: user.ID})
}

// SSOCallbackInput is what the provider passed back through the browser.
type SSOCallbackInput struct {
	Binding string `cookie:"envark_sso" doc:"Set by startSSOLogin"`
	Session string `cookie:"envark_session" doc:"The session of the user, after startSSOReauth or startIdentityBinding"`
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
		Bound    bool   `json:"bound,omitempty" doc:"The identity was bound to the user of the current session; no new session was created"`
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
	switch pending.Mode {
	case modeReauth:
		return s.finishReauth(ctx, in.Session, pending, cfg, id, clear)
	case modeBind:
		return s.finishBinding(ctx, in.Session, pending, cfg, id, clear)
	}
	allowed, err := s.Identity.LoginPolicy(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !allowed.SSO {
		return nil, identity.ErrMethodDisabled()
	}
	user, err := s.account(ctx, cfg, id, allowed)
	switch {
	case errors.Is(err, errBindRequired):
		s.recordFailure(ctx, cfg, id, "bind_required")
		return nil, apierr.New(http.StatusForbidden, CodeSSOBindRequired, "log in to the account with this email another way and bind the identity")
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

// session is the browser's session, which must belong to the user who set
// out to the provider.
func (s *Service) session(ctx context.Context, token string, user uuid.UUID) (*auth.Session, error) {
	sess, err := s.Identity.Sessions.Lookup(ctx, token)
	if err != nil && !errors.Is(err, auth.ErrNoSession) {
		return nil, apierr.Internal(err)
	}
	if err != nil || sess.MFAPending || sess.UserID != user {
		return nil, apierr.Unauthenticated()
	}
	return sess, nil
}

// finishBinding adds the identity to the account of the current session.
func (s *Service) finishBinding(ctx context.Context, token string, pending pendingLogin, cfg providerConfig, id Identity, clear http.Cookie) (*SSOCallbackOutput, error) {
	if _, err := s.session(ctx, token, pending.User); err != nil {
		return nil, err
	}
	user, err := s.DB.GetUserByID(ctx, pending.User)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if user.DisabledAt != nil {
		return nil, apierr.New(http.StatusForbidden, CodeAccountOff, "the user is disabled")
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error { return bind(ctx, q, user, cfg, id, false) })
	switch {
	case db.IsUniqueViolation(err, "user_identities_subject_key"):
		if owner, oerr := s.DB.GetUserByIdentity(ctx, gen.GetUserByIdentityParams{IdpID: cfg.ID, Subject: id.Subject}); oerr == nil && owner.ID == user.ID {
			return nil, errBound()
		}
		return nil, apierr.Conflict(CodeIdentityInUse, "the identity logs another account in")
	case db.IsUniqueViolation(err, "user_identities_pkey"):
		return nil, errBound()
	case err != nil:
		return nil, apierr.Internal(err)
	}
	out := &SSOCallbackOutput{SetCookie: []http.Cookie{clear}}
	out.Body.MFAMethods = []string{}
	out.Body.Username = user.Username
	out.Body.Redirect = pending.Redirect
	out.Body.Bound = true
	return out, nil
}

// bind stores an identity as a login method of user, in whose name the audit
// log records it. used is whether the user logs in with it right now.
func bind(ctx context.Context, q *gen.Queries, user gen.User, cfg providerConfig, id Identity, used bool) error {
	var at *time.Time
	if used {
		now := time.Now()
		at = &now
	}
	if err := q.CreateUserIdentity(ctx, gen.CreateUserIdentityParams{
		UserID: user.ID, IdpID: cfg.ID, Subject: id.Subject, Email: id.Email, LastUsedAt: at,
	}); err != nil {
		return err
	}
	ctx = auth.WithPrincipal(ctx, &auth.Principal{UserID: user.ID, Username: user.Username})
	return audit.RecordForUser(ctx, q, &user.ID, audit.Event{
		Action: audit.ActionIdentityBind, ResourceType: "user", Resource: user.Username,
		Detail: map[string]any{"idp": cfg.Name, "email": id.Email},
	})
}

// finishReauth marks the session as recently verified when the provider
// authenticated the same person again just now.
func (s *Service) finishReauth(ctx context.Context, token string, pending pendingLogin, cfg providerConfig, id Identity, clear http.Cookie) (*SSOCallbackOutput, error) {
	sess, err := s.session(ctx, token, pending.User)
	if err != nil {
		return nil, err
	}
	user, err := s.DB.GetUserByIdentity(ctx, gen.GetUserByIdentityParams{IdpID: cfg.ID, Subject: id.Subject})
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

// account finds the user an identity logs in as. A first login binds the
// identity to the account of its email, or creates one.
func (s *Service) account(ctx context.Context, cfg providerConfig, id Identity, allowed instance.LoginPolicy) (gen.User, error) {
	u, err := s.DB.GetUserByIdentity(ctx, gen.GetUserByIdentityParams{IdpID: cfg.ID, Subject: id.Subject})
	switch {
	case err == nil && u.DisabledAt != nil:
		return gen.User{}, errDisabled
	case err == nil:
		return u, s.DB.UseUserIdentity(ctx, gen.UseUserIdentityParams{IdpID: cfg.ID, Subject: id.Subject, Email: id.Email})
	case !db.IsNotFound(err):
		return gen.User{}, err
	}
	id.Email = strings.TrimSpace(id.Email)
	if id.Email == "" || !id.EmailVerified {
		return gen.User{}, errNoAccount
	}
	rows, err := s.DB.ListUsersByEmail(ctx, id.Email)
	if err != nil {
		return gen.User{}, err
	}
	found, err := resolveAccount(rows, id.Email, allowed)
	if err != nil {
		return gen.User{}, err
	}
	if found.create {
		return s.createAccount(ctx, cfg, id)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if found.claim {
			if err := q.MarkUserEmailVerified(ctx, found.user.ID); err != nil {
				return err
			}
		}
		return bind(ctx, q, found.user, cfg, id, true)
	})
	if db.IsUniqueViolation(err, "") {
		// The account has another identity at this provider, or a login at the
		// same time was first.
		return gen.User{}, errBindRequired
	}
	return found.user, err
}

// createAccount makes an account for a person whose email domain is allowed.
// It belongs to no organization and has no password.
func (s *Service) createAccount(ctx context.Context, cfg providerConfig, id Identity) (gen.User, error) {
	base := identity.UsernameFrom(id.PreferredUsername, id.Email)
	name := []rune(strings.TrimSpace(id.Name))
	var user gen.User
	for try := 1; ; try++ {
		username := base
		if try > 1 {
			username += "-" + strconv.Itoa(try)
		}
		uid := uuid.NewV7()
		err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
			if err := q.CreateUser(ctx, gen.CreateUserParams{
				ID: uid, Username: username, Email: &id.Email, EmailVerified: true, DisplayName: string(name[:min(len(name), 64)]),
			}); err != nil {
				return err
			}
			var err error
			if user, err = q.GetUserByID(ctx, uid); err != nil {
				return err
			}
			if err := bind(ctx, q, user, cfg, id, true); err != nil {
				return err
			}
			return audit.Record(auth.WithPrincipal(ctx, &auth.Principal{UserID: uid, Username: username}), q, audit.Event{
				Action: audit.ActionUserRegister, ResourceType: "user", Resource: username, Detail: map[string]any{"email": id.Email, "idp": cfg.Name},
			})
		})
		if db.IsUniqueViolation(err, "users_username_key") && try < 100 {
			continue
		}
		if db.IsUniqueViolation(err, "") {
			// The same person logged in twice at once.
			return gen.User{}, errNoAccount
		}
		return user, err
	}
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
