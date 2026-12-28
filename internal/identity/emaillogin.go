package identity

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/notify"
)

// CodeLoginLinkInvalid: the link is unknown, too old or used.
const CodeLoginLinkInvalid = "login_link_invalid"

// emailLoginTTL is how long a mailed link logs in.
const emailLoginTTL = 15 * time.Minute

func registerEmailLogin(api *httpapi.API, s *Service) {
	tags := []string{"auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "sendLoginLink", Method: http.MethodPost, Path: "/auth/email",
		Summary:     "Mail a link to log in with",
		Description: "The answer is the same whether or not an account has the address; only an existing account gets a mail.",
		Tags:        tags, DefaultStatus: http.StatusNoContent,
	}, s.sendLoginLink)
	huma.Register(api.V1, huma.Operation{
		OperationID: "loginEmailLink", Method: http.MethodPost, Path: "/auth/email/login",
		Summary: "Log in with a mailed link", Tags: tags,
	}, s.loginEmailLink)
}

// emailLogin is a mailed link, kept in Redis under the hash of its token.
type emailLogin struct {
	User     uuid.UUID `json:"u"`
	Email    string    `json:"e"`
	Redirect string    `json:"r,omitempty"`
}

func emailLoginKey(token string) string {
	return "envark:email-login:" + hex.EncodeToString(HashLinkToken(token))
}

// emailLoginAllowed refuses unless links to log in can be mailed.
func (s *Service) emailLoginAllowed(ctx context.Context) error {
	raw, err := s.DB.GetInstanceSettings(ctx)
	if err != nil {
		return apierr.Internal(err)
	}
	allowed, err := instance.LoginPolicyOf(raw)
	if err != nil {
		return apierr.Internal(err)
	}
	if !allowed.EmailLink || s.mailMissing(raw) != "" {
		return ErrMethodDisabled()
	}
	return nil
}

// SendLoginLinkInput is the address to mail the link to.
type SendLoginLinkInput struct {
	Body struct {
		Email    string `json:"email" minLength:"1" maxLength:"254"`
		Redirect string `json:"redirect,omitempty" maxLength:"2048" doc:"Console path to open after login"`
	}
}

func (s *Service) sendLoginLink(ctx context.Context, in *SendLoginLinkInput) (*struct{}, error) {
	if err := s.emailLoginAllowed(ctx); err != nil {
		return nil, err
	}
	email := strings.TrimSpace(in.Body.Email)
	if !instance.ValidEmail(email) {
		return nil, apierr.Invalid(apierr.Field("body.email", "invalid_email", "not an email address"))
	}
	if err := s.throttleMail(ctx, "email-login", email); err != nil {
		return nil, err
	}
	// Whether there is an account shows neither in the answer nor in the time
	// it takes: the rest happens after answering.
	go s.mailLoginLink(context.WithoutCancel(ctx), email, LocalPath(in.Body.Redirect))
	return nil, nil
}

// mailTimeout bounds mailing a login link after the request was answered.
const mailTimeout = time.Minute

func (s *Service) mailLoginLink(ctx context.Context, email, redirect string) {
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	if err := s.trySendLoginLink(ctx, email, redirect); err != nil {
		s.Log.WarnContext(ctx, "login link mail failed", "err", err)
	}
}

func (s *Service) trySendLoginLink(ctx context.Context, email, redirect string) error {
	rows, err := s.DB.ListUsersByEmail(ctx, email)
	if err != nil {
		return err
	}
	user := OwnerOfEmail(rows).User
	if user == nil || user.DisabledAt != nil {
		return nil
	}
	cfg, err := notify.LoadMail(ctx, s.DB.Queries, s.Keys)
	if err != nil || cfg == nil {
		return err
	}
	token, _ := NewLinkToken()
	b, err := json.Marshal(emailLogin{User: user.ID, Email: *user.Email, Redirect: redirect})
	if err != nil {
		return err
	}
	if err := s.Redis.Set(ctx, emailLoginKey(token), b, emailLoginTTL).Err(); err != nil {
		return err
	}
	subject, text := loginLinkMail(i18n.FromContext(ctx), user.Username, s.PublicURL+"/login/email/"+url.PathEscape(token))
	return cfg.Send(ctx, notify.Mail{To: []string{*user.Email}, Subject: subject, Text: text})
}

func loginLinkMail(l i18n.Lang, username, link string) (subject, text string) {
	return i18n.In(l, "Log in to EnvArk", "登录 EnvArk"),
		i18n.In(l,
			"Open this link to log in to the EnvArk account "+username+". It works once, within 15 minutes:\n\n"+link+"\n\nIf you did not ask to log in, ignore this mail and do not pass the link on.\n",
			"打开下面的链接，登录 EnvArk 账号 "+username+"。链接 15 分钟内有效，只能使用一次：\n\n"+link+"\n\n如果不是你在登录，忽略这封邮件，也不要将链接转发给他人。\n")
}

// EmailLoginOutput completes the login like a password login does.
type EmailLoginOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		LoginResult
		Username string `json:"username" doc:"The user the link logged in"`
		Redirect string `json:"redirect,omitempty" doc:"Console path to open, as passed to sendLoginLink"`
	}
}

func (s *Service) loginEmailLink(ctx context.Context, in *LinkTokenInput) (*EmailLoginOutput, error) {
	if err := s.emailLoginAllowed(ctx); err != nil {
		return nil, err
	}
	invalid := apierr.New(http.StatusUnauthorized, CodeLoginLinkInvalid, "the link is too old or was used")
	raw, err := s.Redis.GetDel(ctx, emailLoginKey(in.Body.Token)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, invalid
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var link emailLogin
	if err := json.Unmarshal(raw, &link); err != nil {
		return nil, apierr.Internal(err)
	}
	// The account may have changed since the mail: the email must still be
	// its own.
	rows, err := s.DB.ListUsersByEmail(ctx, link.Email)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	owner := OwnerOfEmail(rows)
	if owner.User == nil || owner.User.ID != link.User || owner.User.DisabledAt != nil {
		return nil, invalid
	}
	user := *owner.User
	if s.Locked(ctx, user.Username) {
		return nil, ErrLocked()
	}
	if owner.Claim {
		if err := s.DB.MarkUserEmailVerified(ctx, user.ID); db.IsUniqueViolation(err, "") {
			return nil, invalid
		} else if err != nil {
			return nil, apierr.Internal(err)
		}
	}
	cookie, res, err := s.beginSession(ctx, user, true)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !res.MFARequired {
		s.ClearFailures(ctx, user.Username)
	}
	out := &EmailLoginOutput{SetCookie: cookie}
	out.Body.LoginResult = res
	out.Body.Username = user.Username
	out.Body.Redirect = link.Redirect
	return out, nil
}

// LocalPath keeps only paths on this site as the place to return to after a
// login.
func LocalPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return ""
	}
	return p
}
