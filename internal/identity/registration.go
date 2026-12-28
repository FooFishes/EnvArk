package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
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
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/notify"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Error codes of registration.
const (
	CodeRegistrationClosed = "registration_closed"
	CodeMailNotConfigured  = "mail_not_configured"
	CodePublicURLMissing   = "public_url_missing"
)

// registerTTL is how long the link of a registration mail works.
const registerTTL = 24 * time.Hour

// Mails with a link to register or to log in: one of each a minute to an address, and a bounded number an
// hour from one client address.
const (
	linkMailEvery  = time.Minute
	linkMailPerIP  = 20
	linkMailWindow = time.Hour
)

func registerRegistration(api *httpapi.API, s *Service) {
	tags := []string{"auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "startRegistration", Method: http.MethodPost, Path: "/auth/register",
		Summary:     "Mail a link to register an account with",
		Description: "Only while registration is open. The answer is the same whether or not an account with the address exists.",
		Tags:        tags, DefaultStatus: http.StatusNoContent,
	}, s.startRegistration)
	huma.Register(api.V1, huma.Operation{
		OperationID: "checkRegistration", Method: http.MethodPost, Path: "/auth/register/check",
		Summary: "The address a registration link was mailed to", Tags: tags,
	}, s.checkRegistration)
	huma.Register(api.V1, huma.Operation{
		OperationID: "completeRegistration", Method: http.MethodPost, Path: "/auth/register/complete",
		Summary: "Create the account of a registration link and log in", Tags: tags, DefaultStatus: http.StatusNoContent,
	}, s.completeRegistration)

	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"instance"}
		return op
	}
	const p = "/instance/registration"
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "getRegistrationSettings", Method: http.MethodGet, Path: p, Summary: "Whether anyone may register an account",
	}), s.getRegistrationSettings)
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "updateRegistrationSettings", Method: http.MethodPut, Path: p, Summary: "Open or close registration",
	}), s.updateRegistrationSettings)
}

// NewLinkToken returns the token of a mailed link and what is stored of it.
func NewLinkToken() (token string, hash []byte) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, HashLinkToken(token)
}

// HashLinkToken returns what is stored of a link's token.
func HashLinkToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// ValidMailAddress tells whether a mail can be addressed to s: stricter than
// instance.ValidEmail, which accepts addresses nothing is sent to.
func ValidMailAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && instance.ValidEmail(s)
}

// NewAccount is the local account a person creates for themselves from a
// mailed link.
type NewAccount struct {
	Username string `json:"username" minLength:"1" maxLength:"64"`
	Password string `json:"password" minLength:"1" maxLength:"256"`
}

// Check validates the username and the password.
func (a NewAccount) Check() error {
	var fields []apierr.FieldError
	if !instance.ValidUsername(strings.TrimSpace(a.Username)) {
		fields = append(fields, apierr.Field("body.username", "invalid_username", "letters, digits, '.', '_' and '-'"))
	}
	if utf8.RuneCountInString(a.Password) < auth.MinPasswordLength {
		fields = append(fields, apierr.Field("body.password", "password_too_short", fmt.Sprintf("at least %d characters", auth.MinPasswordLength)))
	}
	if len(fields) > 0 {
		return apierr.Invalid(fields...)
	}
	return nil
}

// Create stores the account with the email its link was mailed to, which is
// thereby verified. hash is
// the password's, computed before the transaction. The context returned acts
// as the new user.
func (a NewAccount) Create(ctx context.Context, q *gen.Queries, email, hash string) (context.Context, gen.User, error) {
	id := uuid.NewV7()
	err := q.CreateUser(ctx, gen.CreateUserParams{ID: id, Username: strings.TrimSpace(a.Username), Email: &email, EmailVerified: true, PasswordHash: &hash})
	if err != nil {
		return ctx, gen.User{}, err
	}
	user, err := q.GetUserByID(ctx, id)
	return auth.WithPrincipal(ctx, &auth.Principal{UserID: user.ID, Username: user.Username}), user, err
}

func registerKey(hash []byte) string { return "envark:register:" + hex.EncodeToString(hash) }

// registrationOpen refuses while registration is closed.
func (s *Service) registrationOpen(ctx context.Context) error {
	settings, err := s.DB.GetInstanceSettings(ctx)
	if err != nil && !db.IsNotFound(err) {
		return apierr.Internal(err)
	}
	if err != nil || s.PublicURL == "" || !instance.RegistrationOpen(settings) {
		return apierr.New(http.StatusForbidden, CodeRegistrationClosed, "registration is closed; ask for an invitation")
	}
	return nil
}

// StartRegistrationInput is the address to mail the link to.
type StartRegistrationInput struct {
	Body struct {
		Email string `json:"email" minLength:"1" maxLength:"254"`
	}
}

func (s *Service) startRegistration(ctx context.Context, in *StartRegistrationInput) (*struct{}, error) {
	if err := s.registrationOpen(ctx); err != nil {
		return nil, err
	}
	email := strings.TrimSpace(in.Body.Email)
	if !ValidMailAddress(email) {
		return nil, apierr.Invalid(apierr.Field("body.email", "invalid_email", "not an email address"))
	}
	if err := s.throttleMail(ctx, "register", email); err != nil {
		return nil, err
	}
	cfg, err := notify.LoadMail(ctx, s.DB.Queries, s.Keys)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if cfg == nil {
		return nil, apierr.Conflict(CodeMailNotConfigured, "no mail server is configured")
	}
	token, hash := NewLinkToken()
	if err := s.Redis.Set(ctx, registerKey(hash), email, registerTTL).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	subject, text := registrationMail(i18n.FromContext(ctx), s.PublicURL+"/register/"+url.PathEscape(token))
	if err := cfg.Send(ctx, notify.Mail{To: []string{email}, Subject: subject, Text: text}); err != nil {
		s.Log.WarnContext(ctx, "registration mail failed", "host", cfg.Host, "err", err)
		s.Redis.Del(ctx, registerKey(hash), throttledMailKey("register", email))
		return nil, apierr.New(http.StatusBadGateway, notify.CodeMailSendFailed, "the mail server did not take the mail")
	}
	return nil, nil
}

func registrationMail(l i18n.Lang, link string) (subject, text string) {
	return i18n.In(l, "Finish registering with EnvArk", "完成 EnvArk 注册"),
		i18n.In(l,
			"Open this link to choose a username and a password. It works once, within 24 hours:\n\n"+link+"\n\nIf you did not ask to register, ignore this mail.\n",
			"打开下面的链接，设置用户名与密码。链接 24 小时内有效，只能使用一次：\n\n"+link+"\n\n如果不是你在注册，忽略这封邮件即可。\n")
}

// throttledMailKey remembers that a mail of a kind just went to an address.
func throttledMailKey(kind, email string) string {
	return "envark:" + kind + "-mail:" + hex.EncodeToString(HashLinkToken(strings.ToLower(email)))
}

// throttleMail keeps a form that anyone can send from being used to flood an
// address, or many addresses from one place.
func (s *Service) throttleMail(ctx context.Context, kind, email string) error {
	limited := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many mails")
	if ip := audit.ClientIP(ctx); ip != "" {
		key := "envark:" + kind + "-ip:" + ip
		pipe := s.Redis.TxPipeline()
		n := pipe.Incr(ctx, key)
		pipe.ExpireNX(ctx, key, linkMailWindow)
		if _, err := pipe.Exec(ctx); err != nil {
			return apierr.Internal(err)
		}
		if n.Val() > linkMailPerIP {
			return limited
		}
	}
	first, err := s.Redis.SetNX(ctx, throttledMailKey(kind, email), 1, linkMailEvery).Result()
	if err != nil {
		return apierr.Internal(err)
	}
	if !first {
		return limited
	}
	return nil
}

// LinkTokenInput carries the token of a mailed link: in the body, so that it
// stays out of request logs.
type LinkTokenInput struct {
	Body struct {
		Token string `json:"token" minLength:"1" maxLength:"100"`
	}
}

// CheckRegistrationOutput names the address of a link.
type CheckRegistrationOutput struct {
	Body struct {
		Email string `json:"email"`
	}
}

func (s *Service) checkRegistration(ctx context.Context, in *LinkTokenInput) (*CheckRegistrationOutput, error) {
	if err := s.registrationOpen(ctx); err != nil {
		return nil, err
	}
	email, err := s.Redis.Get(ctx, registerKey(HashLinkToken(in.Body.Token))).Result()
	if errors.Is(err, redis.Nil) {
		return nil, apierr.NotFound("registration link")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &CheckRegistrationOutput{}
	out.Body.Email = email
	return out, nil
}

// CompleteRegistrationInput creates the account of a link.
type CompleteRegistrationInput struct {
	Body struct {
		Token string `json:"token" minLength:"1" maxLength:"100"`
		NewAccount
	}
}

func (s *Service) completeRegistration(ctx context.Context, in *CompleteRegistrationInput) (*SessionCookieOutput, error) {
	if err := s.registrationOpen(ctx); err != nil {
		return nil, err
	}
	if err := in.Body.Check(); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(in.Body.Password)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	key := registerKey(HashLinkToken(in.Body.Token))
	left, err := s.Redis.PTTL(ctx, key).Result()
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// Taking the link away first lets it make one account only.
	email, err := s.Redis.GetDel(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, apierr.NotFound("registration link")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var user gen.User
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		ctx, u, err := in.Body.Create(ctx, q, email, hash)
		if err != nil {
			return err
		}
		user = u
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionUserRegister, ResourceType: "user", Resource: u.Username, Detail: map[string]any{"email": email},
		})
	})
	if err != nil {
		// Nothing was made, e.g. the username is taken: the link still works.
		if left > 0 {
			if rerr := s.Redis.Set(context.WithoutCancel(ctx), key, email, left).Err(); rerr != nil {
				s.Log.WarnContext(ctx, "keep a registration link", "err", rerr)
			}
		}
		var prob *apierr.Problem
		if errors.As(AccountTaken(err), &prob) {
			return nil, prob
		}
		return nil, apierr.Internal(err)
	}
	cookie, _, err := s.BeginSession(ctx, user)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &SessionCookieOutput{SetCookie: cookie}, nil
}

// registrationSetting is what the instance settings hold.
type registrationSetting struct {
	Open bool `json:"open"`
}

// RegistrationSettingsOutput is the registration setting.
type RegistrationSettingsOutput struct {
	Body struct {
		Open    bool   `json:"open" doc:"Anyone may register an account; otherwise accounts come from invitations and administrators"`
		Missing string `json:"missing,omitempty" enum:"mail_not_configured,public_url_missing" doc:"What the server lacks to mail registration links; registration stays closed without it"`
		version.Field
	}
}

// mailMissing is the code of what the server lacks to mail links, or empty.
func (s *Service) mailMissing(settings json.RawMessage) string {
	var all struct {
		Mail json.RawMessage `json:"mail"`
	}
	switch err := json.Unmarshal(settings, &all); {
	case s.PublicURL == "":
		return CodePublicURLMissing
	case err != nil || len(all.Mail) == 0:
		return CodeMailNotConfigured
	}
	return ""
}

// registrationView describes the setting and what it still needs.
func (s *Service) registrationView(raw json.RawMessage) (*RegistrationSettingsOutput, error) {
	var all struct {
		Registration registrationSetting `json:"registration"`
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := &RegistrationSettingsOutput{}
	out.Body.Open = all.Registration.Open
	out.Body.Missing = s.mailMissing(raw)
	out.Body.Version = version.Of(all.Registration)
	return out, nil
}

func (s *Service) getRegistrationSettings(ctx context.Context, _ *struct{}) (*RegistrationSettingsOutput, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	raw, err := s.DB.GetInstanceSettings(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out, err := s.registrationView(raw)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}

// UpdateRegistrationSettingsInput opens or closes registration.
type UpdateRegistrationSettingsInput struct {
	Body struct {
		Open bool `json:"open"`
		version.Given
	}
}

func (s *Service) updateRegistrationSettings(ctx context.Context, in *UpdateRegistrationSettingsInput) (*RegistrationSettingsOutput, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	var out *RegistrationSettingsOutput
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		raw, err := q.GetInstanceSettings(ctx)
		if err != nil {
			return err
		}
		if out, err = s.registrationView(raw); err != nil {
			return err
		}
		if err := version.Check(in.Body.Version, out.Body.Version); err != nil {
			return err
		}
		if in.Body.Open && out.Body.Missing != "" {
			return apierr.Conflict(out.Body.Missing, "registration links cannot be mailed")
		}
		if in.Body.Open == out.Body.Open {
			return nil
		}
		next := registrationSetting{Open: in.Body.Open}
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err := q.SetInstanceRegistration(ctx, b); err != nil {
			return err
		}
		out.Body.Open, out.Body.Version = next.Open, version.Of(next)
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionInstanceRegistration, ResourceType: "instance", Resource: "registration", Detail: map[string]any{"open": next.Open},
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
