package instance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// While the server is sealed, the second factors of users cannot be checked:
// their seeds are encrypted under the root key. An instance administrator
// signs in to the unseal page with the password alone, and that sign-in is
// good for entering and dropping shares only; it is no session of the Web
// console.
const (
	unsealCookie     = "envark_unseal"
	unsealSessionTTL = 30 * time.Minute
	// The failed password count is shared with the login page.
	maxUnsealFailures = 10
	unsealFailWindow  = 15 * time.Minute
)

// Codes of the unseal sign-in.
const CodeUnsealLoginRequired = "unseal_login_required"

func unsealSessionKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "envark:unseal-session:" + hex.EncodeToString(sum[:])
}

func loginFailKey(username string) string { return "envark:login-fail:" + strings.ToLower(username) }

type unsealSession struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
}

func registerUnsealLogin(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "unsealLogin", Method: http.MethodPost, Path: "/unseal/login", Tags: []string{"instance"},
		Summary: "Sign in to the unseal page as an instance administrator",
		Description: "Password only: second factors cannot be checked while the server is sealed. " +
			"The sign-in lets the administrator enter and drop shares, nothing else.",
	}, s.unsealLogin)
}

// UnsealLoginInput is an instance administrator's username and password.
type UnsealLoginInput struct {
	Body struct {
		Username string `json:"username" minLength:"1" maxLength:"64"`
		Password string `json:"password" minLength:"1" maxLength:"256"`
	}
}

// UnsealLoginOutput sets the cookie of the unseal page.
type UnsealLoginOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      UnsealStatus
}

func (s *Service) unsealCookie(token string, maxAge int) http.Cookie {
	return http.Cookie{
		Name: unsealCookie, Value: token, Path: httpapi.Prefix, HttpOnly: true, Secure: s.CookieSecure,
		SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	}
}

func (s *Service) unsealLogin(ctx context.Context, in *UnsealLoginInput) (*UnsealLoginOutput, error) {
	if !s.Keys.Sealed() {
		return nil, apierr.Conflict(CodeNotSealed, "the server is not sealed")
	}
	username := strings.TrimSpace(in.Body.Username)
	if fails, _ := s.Redis.Get(ctx, loginFailKey(username)).Int(); fails >= maxUnsealFailures {
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed attempts")
	}
	user, err := s.DB.GetUserByUsername(ctx, username)
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	ok := false
	if err == nil && user.PasswordHash != nil && user.DisabledAt == nil && user.IsInstanceAdmin {
		if ok, err = auth.VerifyPassword(*user.PasswordHash, in.Body.Password); err != nil {
			return nil, apierr.Internal(err)
		}
	} else {
		_, _ = auth.VerifyPassword(auth.DummyHash(), in.Body.Password)
	}
	if !ok {
		pipe := s.Redis.TxPipeline()
		pipe.Incr(ctx, loginFailKey(username))
		pipe.Expire(ctx, loginFailKey(username), unsealFailWindow)
		_, _ = pipe.Exec(ctx)
		s.refused(ctx, "login", username)
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "wrong username or password, or not an instance administrator")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, apierr.Internal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	b, _ := json.Marshal(unsealSession{UserID: user.ID, Username: user.Username})
	if err := s.Redis.Set(ctx, unsealSessionKey(token), b, unsealSessionTTL).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	s.Redis.Del(ctx, loginFailKey(username))
	st, err := s.status(ctx, user.Username)
	if err != nil {
		return nil, err
	}
	return &UnsealLoginOutput{SetCookie: s.unsealCookie(token, int(unsealSessionTTL/time.Second)), Body: st.Body}, nil
}

// unsealAdmin is the instance administrator signed in to the unseal page,
// nil when nobody is.
func (s *Service) unsealAdmin(ctx context.Context, token string) (*unsealSession, error) {
	if token == "" {
		return nil, nil
	}
	b, err := s.Redis.Get(ctx, unsealSessionKey(token)).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var us unsealSession
	if json.Unmarshal(b, &us) != nil {
		return nil, nil
	}
	// The administrator may have been disabled or demoted since.
	user, err := s.DB.GetUserByID(ctx, us.UserID)
	if err != nil || user.DisabledAt != nil || !user.IsInstanceAdmin {
		s.Redis.Del(ctx, unsealSessionKey(token))
		return nil, nil
	}
	return &us, nil
}

// requireUnsealAdmin refuses callers not signed in to the unseal page.
func (s *Service) requireUnsealAdmin(ctx context.Context, token string) (*unsealSession, error) {
	us, err := s.unsealAdmin(ctx, token)
	if err != nil {
		return nil, err
	}
	if us == nil {
		return nil, apierr.New(http.StatusUnauthorized, CodeUnsealLoginRequired, "sign in as an instance administrator first")
	}
	return us, nil
}

// recordUnseal writes an unseal event to the instance audit log.
func (s *Service) recordUnseal(ctx context.Context, ev audit.Event) {
	if err := audit.Record(ctx, s.DB.Queries, ev); err != nil {
		s.Log.Error("audit unseal", "err", err)
	}
}
