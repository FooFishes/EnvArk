// Package identity serves login, logout, second factors and the caller's own
// account.
package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// ReauthWindow is how long a login or reauthentication counts as recent for
// operations that require proof of identity.
const ReauthWindow = auth.ReauthWindow

// Login throttling.
const (
	maxLoginFailures = 10
	loginFailWindow  = 15 * time.Minute
)

// Service implements the identity endpoints.
type Service struct {
	DB           *db.DB
	Keys         *seal.Keyring
	Sessions     *auth.Sessions
	Redis        *redis.Client
	Access       *policy.Loader
	Log          *slog.Logger
	CookieSecure bool
	// Passkeys is nil when the server has no public address configured.
	Passkeys *Passkeys
	// SSO is whether single sign-on can be offered (the public address is configured).
	SSO bool
	// PublicURL is the Web console address mailed links open, without a
	// trailing slash; empty when not configured.
	PublicURL string
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	tags := []string{"auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "login", Method: http.MethodPost, Path: "/auth/login",
		Summary: "Log in with a password", Tags: tags,
		Description: "The username, or the verified email instead. While the instance does not allow passwords, only its administrators can use theirs: others get login_method_disabled.",
	}, s.login)
	huma.Register(api.V1, huma.Operation{
		OperationID: "loginTOTP", Method: http.MethodPost, Path: "/auth/login/totp",
		Summary: "Complete login with an authenticator code", Tags: tags,
		Security: httpapi.BrowserAuth, Metadata: map[string]any{httpapi.MetaAllowMFAPending: true},
	}, s.loginTOTP)
	huma.Register(api.V1, huma.Operation{
		OperationID: "logout", Method: http.MethodPost, Path: "/auth/logout",
		Summary: "Log out", Tags: tags, DefaultStatus: http.StatusNoContent,
		Security: httpapi.BrowserAuth, Metadata: map[string]any{httpapi.MetaAllowMFAPending: true},
	}, s.logout)
	huma.Register(api.V1, huma.Operation{
		OperationID: "reauth", Method: http.MethodPost, Path: "/auth/reauth",
		Summary: "Confirm identity before a dangerous operation", Tags: tags, DefaultStatus: http.StatusNoContent,
		Description: "Wrong answers count towards the limit of failed logins. While the account is locked the answer is " +
			"rate_limited; the wrong answer that reaches the limit is account_locked, and the session has ended.",
		Security: httpapi.BrowserAuth,
	}, s.reauth)
	huma.Register(api.V1, huma.Operation{
		OperationID: "listLoginProviders", Method: http.MethodGet, Path: "/auth/providers",
		Summary: "Identity providers offered on the login page", Tags: tags,
	}, s.providers)

	me := []string{"me"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "getMe", Method: http.MethodGet, Path: "/me",
		Summary: "The logged-in user and their organizations", Tags: me, Security: httpapi.SessionAuth,
	}, s.me)
	huma.Register(api.V1, huma.Operation{
		OperationID: "changePassword", Method: http.MethodPost, Path: "/me/password",
		Summary:     "Set or change the password",
		Description: "A first password needs a recent verification, a change the current password.",
		Tags:        me, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.changePassword)
	huma.Register(api.V1, huma.Operation{
		OperationID: "startTOTP", Method: http.MethodPost, Path: "/me/totp",
		Summary: "Start setting up an authenticator app", Tags: me, Security: httpapi.BrowserAuth,
	}, s.startTOTP)
	huma.Register(api.V1, huma.Operation{
		OperationID: "confirmTOTP", Method: http.MethodPost, Path: "/me/totp/confirm",
		Summary: "Finish setting up an authenticator app", Tags: me, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.confirmTOTP)
	huma.Register(api.V1, huma.Operation{
		OperationID: "disableTOTP", Method: http.MethodDelete, Path: "/me/totp",
		Summary: "Remove the authenticator app", Tags: me, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.disableTOTP)
	huma.Register(api.V1, huma.Operation{
		OperationID: "getOrgAccess", Method: http.MethodGet, Path: "/orgs/{org}",
		Summary: "The organization and the caller's permissions in it", Tags: []string{"orgs"}, Security: httpapi.SessionAuth,
	}, s.orgAccess)
	registerOrgs(api, s)
	registerOrgSettings(api, s)
	registerInstanceLimits(api, s)
	registerPasskeys(api, s)
	registerEmail(api, s)
	registerLanguage(api, s)
	registerRegistration(api, s)
	registerLoginMethods(api, s)
	registerLoginSettings(api, s)
	registerPasskeyLogin(api, s)
	registerEmailLogin(api, s)
}

// SessionCookieOutput sets or clears the session cookie.
type SessionCookieOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
}

// LoginInput is the password step.
type LoginInput struct {
	Body struct {
		Username string `json:"username" minLength:"1" maxLength:"254" doc:"The username or the verified email"`
		Password string `json:"password" minLength:"1" maxLength:"256"`
	}
}

// LoginResult tells the client whether a second factor is due.
type LoginResult struct {
	MFARequired bool     `json:"mfa_required" doc:"A second factor must be completed before the session is usable"`
	MFAMethods  []string `json:"mfa_methods" doc:"Second factors the user has set up" enum:"totp,passkey"`
}

// LoginOutput tells the client whether a second factor is due.
type LoginOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      LoginResult
}

func failKey(username string) string { return "envark:login-fail:" + strings.ToLower(username) }

// loginUser finds the account a person names at login: by username, or by
// verified email, which an '@' tells apart as usernames have none.
func (s *Service) loginUser(ctx context.Context, name string) (gen.User, error) {
	if strings.Contains(name, "@") {
		return s.DB.GetUserByVerifiedEmail(ctx, name)
	}
	return s.DB.GetUserByUsername(ctx, name)
}

func (s *Service) login(ctx context.Context, in *LoginInput) (*LoginOutput, error) {
	user, err := s.loginUser(ctx, strings.TrimSpace(in.Body.Username))
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	// The username and the email of an account share one count.
	username := strings.TrimSpace(in.Body.Username)
	if err == nil {
		username = user.Username
	}
	fails, _ := s.Redis.Get(ctx, failKey(username)).Int()
	if fails >= maxLoginFailures {
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed attempts")
	}
	var known *uuid.UUID
	if err == nil {
		known = &user.ID
	}
	ok := false
	if err == nil && user.PasswordHash != nil && user.DisabledAt == nil {
		ok, err = auth.VerifyPassword(*user.PasswordHash, in.Body.Password)
		if err != nil {
			return nil, apierr.Internal(err)
		}
	} else {
		_, _ = auth.VerifyPassword(auth.DummyHash(), in.Body.Password)
	}
	if !ok {
		s.recordFailure(ctx, username, known)
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "wrong username or password")
	}
	allowed, err := s.LoginPolicy(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// Unsealing takes the password of an instance administrator, and a broken
	// identity provider is repaired by one: theirs always works.
	if !allowed.Password && !user.IsInstanceAdmin {
		return nil, ErrMethodDisabled()
	}
	cookie, res, err := s.BeginSession(ctx, user)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// The count starts over only when the login is complete: with a second
	// factor due, the password alone must not give the code new attempts.
	if !res.MFARequired {
		s.Redis.Del(ctx, failKey(username))
	}
	return &LoginOutput{SetCookie: cookie, Body: res}, nil
}

// mfaMethods lists the second factors a user has bound.
func (s *Service) mfaMethods(ctx context.Context, user gen.User) ([]string, error) {
	methods := []string{}
	if user.TotpEnabledAt != nil {
		methods = append(methods, "totp")
	}
	n, err := s.DB.CountUserPasskeys(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		methods = append(methods, "passkey")
	}
	return methods, nil
}

// BeginSession starts the session of a user who passed the first factor (a
// password, an identity provider or a mailed link). With a second factor
// bound, the session waits for it; otherwise the login is complete and
// recorded.
func (s *Service) BeginSession(ctx context.Context, user gen.User) (http.Cookie, LoginResult, error) {
	return s.beginSession(ctx, user, false)
}

func (s *Service) beginSession(ctx context.Context, user gen.User, byEmail bool) (http.Cookie, LoginResult, error) {
	methods, err := s.mfaMethods(ctx, user)
	if err != nil {
		return http.Cookie{}, LoginResult{}, err
	}
	mfa := len(methods) > 0
	cookie, err := s.startSession(ctx, user, mfa, byEmail)
	return cookie, LoginResult{MFARequired: mfa, MFAMethods: methods}, err
}

// startSession starts a session and, unless a second factor is due, records
// the login as complete.
func (s *Service) startSession(ctx context.Context, user gen.User, mfaPending, byEmail bool) (http.Cookie, error) {
	token, err := s.createSession(ctx, user.ID, mfaPending, byEmail)
	if err != nil {
		return http.Cookie{}, err
	}
	if !mfaPending {
		s.recordLogin(auth.WithPrincipal(ctx, &auth.Principal{UserID: user.ID, Username: user.Username}), user)
	}
	return httpapi.SessionCookie(token, s.CookieSecure, 0), nil
}

// createSession starts a session and returns its token. byEmail says that the
// login came through a mailed link.
func (s *Service) createSession(ctx context.Context, user uuid.UUID, mfaPending, byEmail bool) (string, error) {
	token, sess, err := s.Sessions.Create(ctx, user, mfaPending)
	if err != nil || !byEmail {
		return token, err
	}
	sess.ByEmail = true
	return token, s.Sessions.Update(ctx, sess)
}

// recordFailure counts a failed login and records it for the account's
// organizations; a username that names no account is recorded for the
// instance.
func (s *Service) recordFailure(ctx context.Context, username string, user *uuid.UUID) {
	s.countFailure(ctx, username)
	audit.RecordForUserBestEffort(ctx, s.DB.Queries, s.Log, user, audit.Event{
		Action: audit.ActionLoginFailed, ResourceType: "user", Resource: username, Result: audit.ResultFailure, ActorName: username,
	})
}

// countFailure adds a failed attempt to the account's count and returns the
// new count; 0 when Redis could not be reached. The window is fixed from the
// first failure: later failures do not extend it.
func (s *Service) countFailure(ctx context.Context, username string) int64 {
	pipe := s.Redis.TxPipeline()
	n := pipe.Incr(ctx, failKey(username))
	pipe.ExpireNX(ctx, failKey(username), loginFailWindow)
	_, _ = pipe.Exec(ctx)
	return n.Val()
}

func (s *Service) recordLogin(ctx context.Context, user gen.User) {
	if err := s.DB.SetUserLastLogin(ctx, user.ID); err != nil {
		s.Log.WarnContext(ctx, "record last login", "err", err)
	}
	audit.RecordForUserBestEffort(ctx, s.DB.Queries, s.Log, &user.ID, audit.Event{
		Action: audit.ActionLogin, ResourceType: "user", Resource: user.Username,
	})
}

// TOTPInput carries a six-digit code.
type TOTPInput struct {
	Body struct {
		Code string `json:"code" pattern:"^[0-9]{6}$"`
	}
}

func (s *Service) loginTOTP(ctx context.Context, in *TOTPInput) (*SessionCookieOutput, error) {
	p := auth.FromContext(ctx)
	if !p.Session.MFAPending {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "no second factor pending")
	}
	user, err := s.DB.GetUserByID(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	fk := failKey(user.Username)
	if fails, _ := s.Redis.Get(ctx, fk).Int(); fails >= maxLoginFailures {
		_ = s.Sessions.Delete(ctx, p.Session)
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed attempts")
	}
	ok, err := s.checkTOTP(ctx, user, in.Body.Code)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !ok {
		return nil, s.secondFactorFailed(ctx, p, user.Username, &user.ID,
			apierr.Invalid(apierr.Field("body.code", apierr.CodeInvalidMFACode, "wrong code")))
	}
	s.Redis.Del(ctx, fk)
	// Issue a fresh token so the pre-MFA token cannot be reused.
	_ = s.Sessions.Delete(ctx, p.Session)
	token, err := s.createSession(ctx, user.ID, false, p.Session.ByEmail)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.recordLogin(ctx, user)
	return &SessionCookieOutput{SetCookie: httpapi.SessionCookie(token, s.CookieSecure, 0)}, nil
}

func (s *Service) logout(ctx context.Context, _ *struct{}) (*SessionCookieOutput, error) {
	p := auth.FromContext(ctx)
	if err := s.Sessions.Delete(ctx, p.Session); err != nil {
		return nil, apierr.Internal(err)
	}
	if !p.Session.MFAPending {
		audit.RecordForUserBestEffort(ctx, s.DB.Queries, s.Log, &p.UserID, audit.Event{Action: audit.ActionLogout, ResourceType: "user", Resource: p.Username})
	}
	return &SessionCookieOutput{SetCookie: httpapi.SessionCookie("", s.CookieSecure, -1)}, nil
}

// ReauthInput proves identity again with the password or a second factor.
type ReauthInput struct {
	Body struct {
		Password string          `json:"password,omitempty" maxLength:"256"`
		Code     string          `json:"code,omitempty" pattern:"^[0-9]{6}$" doc:"Authenticator code, instead of the password"`
		Passkey  json.RawMessage `json:"passkey,omitempty" doc:"AuthenticationResponseJSON answering startPasskeyReauth, instead of the password"`
	}
}

// reauth confirms the caller's identity again. Wrong passwords, codes and
// Passkeys count towards the same limit as failed logins: while the account
// is locked, reauth is refused like a login; the failure that reaches the
// limit also ends the session that tried. A right answer starts the count
// over, as a completed login does.
func (s *Service) reauth(ctx context.Context, in *ReauthInput) (*struct{}, error) {
	p := auth.FromContext(ctx)
	user, err := s.DB.GetUserByID(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	fk := failKey(user.Username)
	if fails, _ := s.Redis.Get(ctx, fk).Int64(); lockedAt(fails) {
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed attempts")
	}
	ok := false
	switch {
	case in.Body.Password != "" && user.PasswordHash != nil:
		ok, err = auth.VerifyPassword(*user.PasswordHash, in.Body.Password)
	case in.Body.Code != "" && user.TotpEnabledAt != nil:
		ok, err = s.checkTOTP(ctx, user, in.Body.Code)
	case len(in.Body.Passkey) > 0:
		ok, err = s.reauthPasskey(ctx, p, in.Body.Passkey)
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return nil, prob
		}
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !ok {
		return nil, s.reauthFailed(ctx, p, user.Username)
	}
	s.Redis.Del(ctx, fk)
	p.Session.VerifiedAt = time.Now()
	if err := s.Sessions.Update(ctx, p.Session); err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// CodeAccountLocked: a wrong answer to reauth reached the limit of failed
// attempts. The account is locked like after failed logins, and the session
// that tried has ended.
const CodeAccountLocked = "account_locked"

// reauthFailed counts a wrong answer to reauth as a failed login and returns
// the error to answer with. At the limit the caller's session ends and its
// cookie is cleared.
func (s *Service) reauthFailed(ctx context.Context, p *auth.Principal, username string) error {
	locked := lockedAt(s.countFailure(ctx, username))
	detail := map[string]any{"reauth": true}
	if locked {
		detail["locked"] = true
	}
	audit.RecordForUserBestEffort(ctx, s.DB.Queries, s.Log, &p.UserID, audit.Event{
		Action: audit.ActionLoginFailed, ResourceType: "user", Resource: username, Result: audit.ResultFailure,
		ActorName: username, Detail: detail,
	})
	if !locked {
		return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "wrong password or code")
	}
	if err := s.Sessions.Delete(ctx, p.Session); err != nil {
		s.Log.ErrorContext(ctx, "end the session of a locked account", "user", username, "err", err)
	}
	gone := httpapi.SessionCookie("", s.CookieSecure, -1)
	return huma.ErrorWithHeaders(
		apierr.New(http.StatusTooManyRequests, CodeAccountLocked, "too many failed attempts; this login has ended"),
		http.Header{"Set-Cookie": {gone.String()}},
	)
}

// secondFactorFailed counts a wrong code or Passkey at the second step of a
// login and returns wrong, or account_locked once the count reaches the
// limit: then the waiting session ends at once.
func (s *Service) secondFactorFailed(ctx context.Context, p *auth.Principal, username string, user *uuid.UUID, wrong error) error {
	locked := lockedAt(s.countFailure(ctx, username))
	detail := map[string]any{"second_factor": true}
	if locked {
		detail["locked"] = true
	}
	audit.RecordForUserBestEffort(ctx, s.DB.Queries, s.Log, user, audit.Event{
		Action: audit.ActionLoginFailed, ResourceType: "user", Resource: username, Result: audit.ResultFailure,
		ActorName: username, Detail: detail,
	})
	if !locked {
		return wrong
	}
	if err := s.Sessions.Delete(ctx, p.Session); err != nil {
		s.Log.ErrorContext(ctx, "end the session of a locked account", "user", username, "err", err)
	}
	gone := httpapi.SessionCookie("", s.CookieSecure, -1)
	return huma.ErrorWithHeaders(
		apierr.New(http.StatusTooManyRequests, CodeAccountLocked, "too many failed attempts; this login has ended"),
		http.Header{"Set-Cookie": {gone.String()}},
	)
}

// lockedAt reports whether an account with n failed attempts is locked.
func lockedAt(n int64) bool { return n >= maxLoginFailures }

// Locked reports whether too many failed attempts lock the account, for
// logins that do not go through a password (single sign-on).
func (s *Service) Locked(ctx context.Context, username string) bool {
	fails, _ := s.Redis.Get(ctx, failKey(username)).Int64()
	return lockedAt(fails)
}

// ErrLocked is the answer to a login or reauth of a locked account.
func ErrLocked() error {
	return apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed attempts")
}

// ClearFailures starts the count of failed attempts over, after a completed
// login or reauth.
func (s *Service) ClearFailures(ctx context.Context, username string) {
	s.Redis.Del(ctx, failKey(username))
}

// RequireRecentAuth returns reauth_required unless the caller proved their
// identity within ReauthWindow.
func RequireRecentAuth(ctx context.Context) error {
	p := auth.FromContext(ctx)
	if p == nil {
		return apierr.Unauthenticated()
	}
	if !p.RecentlyVerified(time.Now(), ReauthWindow) {
		return apierr.New(http.StatusForbidden, apierr.CodeReauthRequired, "confirm your identity first")
	}
	return nil
}

// ProvidersOutput lists login options.
type ProvidersOutput struct {
	Body struct {
		Password     bool       `json:"password" doc:"Everyone may log in with a password; otherwise only instance administrators"`
		Passkey      bool       `json:"passkey" doc:"Passkeys can be bound and used as a second factor"`
		PasskeyLogin bool       `json:"passkey_login" doc:"A Passkey alone logs in"`
		EmailLink    bool       `json:"email_link" doc:"A link to log in can be mailed"`
		Providers    []Provider `json:"providers"`
	}
}

// Provider is an external identity provider (OIDC).
type Provider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Service) providers(ctx context.Context, _ *struct{}) (*ProvidersOutput, error) {
	raw, err := s.DB.GetInstanceSettings(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	if err != nil {
		raw = json.RawMessage(`{}`) // not initialized yet
	}
	allowed, err := instance.LoginPolicyOf(raw)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ProvidersOutput{}
	out.Body.Password = allowed.Password
	out.Body.Passkey = s.Passkeys != nil
	out.Body.PasskeyLogin = allowed.Passkey && s.Passkeys != nil
	out.Body.EmailLink = allowed.EmailLink && s.mailMissing(raw) == ""
	out.Body.Providers = []Provider{}
	if !s.SSO || !allowed.SSO {
		return out, nil
	}
	rows, err := s.DB.ListIdentityProviders(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	for _, r := range rows {
		out.Body.Providers = append(out.Body.Providers, Provider{ID: r.ID.String(), Name: r.Name})
	}
	return out, nil
}

// MeOutput describes the caller.
type MeOutput struct {
	Body struct {
		User User     `json:"user"`
		Orgs []OrgRef `json:"orgs"`
	}
}

// User is the caller's account.
type User struct {
	ID              string          `json:"id" format:"uuid"`
	Username        string          `json:"username"`
	DisplayName     string          `json:"display_name"`
	Email           *string         `json:"email"`
	EmailVerified   bool            `json:"email_verified" doc:"The user proved with a mailed code or link that the email is theirs"`
	IsInstanceAdmin bool            `json:"is_instance_admin"`
	TOTPEnabled     bool            `json:"totp_enabled"`
	PasskeyEnabled  bool            `json:"passkey_enabled" doc:"At least one Passkey is bound"`
	HasPassword     bool            `json:"has_password"`
	NeedsCurrent    bool            `json:"current_password_required" doc:"A new password takes the current one; not without one, nor right after a login through a mailed link"`
	NeedsReauth     bool            `json:"reauth_required" doc:"Changes that want a recent proof of identity are refused until POST /auth/reauth"`
	Language        *string         `json:"language,omitempty" enum:"en,zh-CN" doc:"The language of the console and of mails; absent until one is set"`
	Identities      []BoundIdentity `json:"identities" doc:"The identity providers the user can log in through"`
}

// OrgRef names an organization.
type OrgRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func (s *Service) me(ctx context.Context, _ *struct{}) (*MeOutput, error) {
	p := auth.FromContext(ctx)
	user, err := s.DB.GetUserByID(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	orgs, err := s.DB.ListUserOrgs(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	passkeys, err := s.DB.CountUserPasskeys(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	identities, err := s.boundIdentities(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &MeOutput{}
	out.Body.User = User{
		ID: user.ID.String(), Username: user.Username, DisplayName: user.DisplayName, Email: user.Email, EmailVerified: user.EmailVerifiedAt != nil,
		IsInstanceAdmin: user.IsInstanceAdmin, TOTPEnabled: user.TotpEnabledAt != nil, PasskeyEnabled: passkeys > 0,
		HasPassword: user.PasswordHash != nil, NeedsCurrent: needsCurrentPassword(p, user), NeedsReauth: !p.RecentlyVerified(time.Now(), ReauthWindow),
		Language: user.Language, Identities: identities,
	}
	out.Body.Orgs = make([]OrgRef, 0, len(orgs))
	for _, o := range orgs {
		out.Body.Orgs = append(out.Body.Orgs, OrgRef{Slug: o.Slug, Name: o.Name})
	}
	return out, nil
}

// ChangePasswordInput sets or replaces the password.
type ChangePasswordInput struct {
	Body struct {
		Current string `json:"current,omitempty" maxLength:"256" doc:"Left out while current_password_required is false"`
		New     string `json:"new" minLength:"1" maxLength:"256"`
	}
}

// needsCurrentPassword tells whether a new password takes the current one:
// not without one, and not right after a login through a mailed link, the way
// back for whoever forgot it.
func needsCurrentPassword(p *auth.Principal, user gen.User) bool {
	forgot := p.Session != nil && p.Session.ByEmail && p.RecentlyVerified(time.Now(), ReauthWindow)
	return user.PasswordHash != nil && !forgot
}

func (s *Service) changePassword(ctx context.Context, in *ChangePasswordInput) (*struct{}, error) {
	p := auth.FromContext(ctx)
	user, err := s.DB.GetUserByID(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !needsCurrentPassword(p, user) {
		if err := RequireRecentAuth(ctx); err != nil {
			return nil, err
		}
	} else {
		ok, err := auth.VerifyPassword(*user.PasswordHash, in.Body.Current)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		if !ok {
			return nil, apierr.Invalid(apierr.Field("body.current", apierr.CodeInvalidCredentials, "wrong password"))
		}
	}
	if utf8.RuneCountInString(in.Body.New) < auth.MinPasswordLength {
		return nil, apierr.Invalid(apierr.Field("body.new", "password_too_short", fmt.Sprintf("at least %d characters", auth.MinPasswordLength)))
	}
	hash, err := auth.HashPassword(in.Body.New)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := s.DB.SetUserPassword(ctx, gen.SetUserPasswordParams{ID: user.ID, PasswordHash: &hash}); err != nil {
		return nil, apierr.Internal(err)
	}
	if p.Session.ByEmail {
		p.Session.ByEmail = false
		if err := s.Sessions.Update(ctx, p.Session); err != nil {
			return nil, apierr.Internal(err)
		}
	}
	// Log out every other browser that knew the old password.
	if err := s.Sessions.DeleteAllForUser(ctx, user.ID, p.Session.ID); err != nil {
		s.Log.ErrorContext(ctx, "end other sessions", "err", err)
	}
	return nil, nil
}

// StartTOTPOutput is a new, unconfirmed authenticator secret.
type StartTOTPOutput struct {
	Body struct {
		Secret string `json:"secret" doc:"Base32 secret for manual entry"`
		URI    string `json:"uri" doc:"otpauth:// URI for the QR code"`
	}
}

func pendingTOTPKey(uid string) string { return "envark:totp-pending:" + uid }

func (s *Service) startTOTP(ctx context.Context, _ *struct{}) (*StartTOTPOutput, error) {
	p := auth.FromContext(ctx)
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "EnvArk", AccountName: p.Username})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := s.Redis.Set(ctx, pendingTOTPKey(p.UserID.String()), key.Secret(), 10*time.Minute).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	out := &StartTOTPOutput{}
	out.Body.Secret = key.Secret()
	out.Body.URI = key.URL()
	return out, nil
}

func (s *Service) confirmTOTP(ctx context.Context, in *TOTPInput) (*struct{}, error) {
	p := auth.FromContext(ctx)
	secret, err := s.Redis.Get(ctx, pendingTOTPKey(p.UserID.String())).Result()
	if errors.Is(err, redis.Nil) {
		return nil, apierr.Conflict(apierr.CodeSetupExpired, "start setup again")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !totp.Validate(in.Body.Code, secret) {
		return nil, apierr.Invalid(apierr.Field("body.code", apierr.CodeInvalidMFACode, "wrong code"))
	}
	// The code that confirms the setup is used up, like one given at login.
	if _, err := s.useTOTPCode(ctx, p.UserID.String(), in.Body.Code); err != nil {
		return nil, apierr.Internal(err)
	}
	sys, err := s.systemKey(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	now := time.Now()
	sealed := crypto.Seal(sys, []byte(secret), totpAAD(p.UserID.String()))
	if err := s.DB.SetUserTOTP(ctx, gen.SetUserTOTPParams{ID: p.UserID, TotpSecret: sealed, TotpEnabledAt: &now}); err != nil {
		return nil, apierr.Internal(err)
	}
	s.Redis.Del(ctx, pendingTOTPKey(p.UserID.String()))
	return nil, nil
}

func (s *Service) disableTOTP(ctx context.Context, _ *struct{}) (*struct{}, error) {
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	if err := s.DB.SetUserTOTP(ctx, gen.SetUserTOTPParams{ID: p.UserID}); err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

func totpAAD(uid string) []byte { return []byte("envark/totp/v1:" + uid) }

func (s *Service) systemKey(ctx context.Context) (crypto.Key, error) {
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return crypto.Key{}, err
	}
	return s.Keys.UnwrapSystemKey(inst.SystemKey)
}

func (s *Service) checkTOTP(ctx context.Context, user gen.User, code string) (bool, error) {
	if user.TotpEnabledAt == nil || len(user.TotpSecret) == 0 {
		return false, nil
	}
	sys, err := s.systemKey(ctx)
	if err != nil {
		return false, err
	}
	secret, err := crypto.Open(sys, user.TotpSecret, totpAAD(user.ID.String()))
	if err != nil {
		return false, err
	}
	if !totp.Validate(code, string(secret)) {
		return false, nil
	}
	return s.useTOTPCode(ctx, user.ID.String(), code)
}

// useTOTPCode records that a user gave a valid code. It reports false when
// the code was given before: each code is accepted once. Codes stay valid
// for at most three 30-second steps, so two minutes cover them.
func (s *Service) useTOTPCode(ctx context.Context, uid, code string) (bool, error) {
	return s.Redis.SetNX(ctx, "envark:totp-used:"+uid+":"+code, 1, 2*time.Minute).Result()
}

// OrgAccessOutput describes an organization from the caller's point of view.
type OrgAccessOutput struct {
	Body struct {
		Slug        string            `json:"slug"`
		Name        string            `json:"name"`
		Permissions map[string]string `json:"permissions" doc:"Settings items the caller can view or edit, keyed group.item"`
	}
}

// OrgPath identifies an organization.
type OrgPath struct {
	Org string `path:"org" doc:"Organization slug"`
}

func (s *Service) orgAccess(ctx context.Context, in *OrgPath) (*OrgAccessOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	out := &OrgAccessOutput{}
	out.Body.Slug = acc.Org.Slug
	out.Body.Name = acc.Org.Name
	out.Body.Permissions = acc.Settings.Snapshot()
	return out, nil
}
