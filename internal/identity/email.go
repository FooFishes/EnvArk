package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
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
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/notify"
)

// Error codes of the own email.
const (
	// CodeEmailFromIdP: users of an identity provider cannot change their own
	// email; an organization administrator changes it on the user detail page.
	CodeEmailFromIdP = "email_managed_by_idp"
	// CodeEmailInUse: another account has verified the email.
	CodeEmailInUse = "email_in_use"
	// CodeInvalidEmailCode: the code is not the one mailed.
	CodeInvalidEmailCode = "invalid_email_code"
	// CodeEmailCodeExpired: no code waits, as it is too old, was used, or was
	// guessed at too often.
	CodeEmailCodeExpired = "email_code_expired"
)

// A mailed code: six digits, so it is good for a few guesses within a short
// time only, and new ones are handed out slowly.
const (
	emailCodeTTL     = 10 * time.Minute
	emailCodeTries   = 5
	emailCodeEvery   = time.Minute
	emailCodesPerWin = 10
	emailCodeWindow  = time.Hour
)

func registerEmail(api *httpapi.API, s *Service) {
	tags := []string{"me"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "startEmailChange", Method: http.MethodPost, Path: "/me/email/code",
		Summary:     "Mail a code to the email to fill in or change to",
		Description: "Needs a recent verification. The email stays as it is until confirmEmailChange. Users of an identity provider cannot change their own email.",
		Tags:        tags, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.startEmailChange)
	huma.Register(api.V1, huma.Operation{
		OperationID: "confirmEmailChange", Method: http.MethodPut, Path: "/me/email",
		Summary: "Set the email with the code mailed to it",
		Tags:    tags, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.confirmEmailChange)
	huma.Register(api.V1, huma.Operation{
		OperationID: "removeEmail", Method: http.MethodDelete, Path: "/me/email",
		Summary:     "Remove the email",
		Description: "Needs a recent verification. Users of an identity provider cannot remove their own email.",
		Tags:        tags, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.removeEmail)
}

// emailChange is a change that waits for its code, kept in Redis.
type emailChange struct {
	Email string `json:"email"`
	// Hash is of the code together with the user and the email.
	Hash []byte `json:"hash"`
}

func emailChangeKey(uid uuid.UUID) string { return "envark:email-code:" + uid.String() }
func emailTriesKey(uid uuid.UUID) string  { return "envark:email-code-tries:" + uid.String() }
func emailCountKey(uid uuid.UUID) string  { return "envark:email-code-count:" + uid.String() }
func emailMailKey(email string) string {
	return "envark:email-code-mail:" + fmt.Sprintf("%x", HashLinkToken(strings.ToLower(email)))
}

func hashEmailCode(uid uuid.UUID, email, code string) []byte {
	return HashLinkToken(uid.String() + "\n" + email + "\n" + code)
}

// newEmailCode returns six random digits.
func newEmailCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// ownEmailUser loads the caller, who must log in with a password rather than
// through an identity provider.
func (s *Service) ownEmailUser(ctx context.Context) (gen.User, error) {
	user, err := s.DB.GetUserByID(ctx, auth.FromContext(ctx).UserID)
	if err != nil {
		return gen.User{}, apierr.Internal(err)
	}
	if user.IdpID != nil {
		return gen.User{}, apierr.Conflict(CodeEmailFromIdP, "users of an identity provider cannot change their own email")
	}
	return user, nil
}

// StartEmailChangeInput is the address to mail the code to.
type StartEmailChangeInput struct {
	Body struct {
		Email string `json:"email" minLength:"1" maxLength:"254"`
	}
}

func (s *Service) startEmailChange(ctx context.Context, in *StartEmailChangeInput) (*struct{}, error) {
	user, err := s.ownEmailUser(ctx)
	if err != nil {
		return nil, err
	}
	email := strings.TrimSpace(in.Body.Email)
	if !ValidMailAddress(email) {
		return nil, apierr.Invalid(apierr.Field("body.email", "invalid_email", "not an email address"))
	}
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	cfg, err := notify.LoadMail(ctx, s.DB.Queries, s.Keys)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if cfg == nil {
		return nil, apierr.Conflict(CodeMailNotConfigured, "no mail server is configured")
	}
	if err := s.throttleEmailCode(ctx, user.ID, email); err != nil {
		return nil, err
	}
	// That another account has the email is told only to who proves to read
	// its mail, on confirming.
	code := newEmailCode()
	b, _ := json.Marshal(emailChange{Email: email, Hash: hashEmailCode(user.ID, email, code)})
	pipe := s.Redis.TxPipeline()
	pipe.Set(ctx, emailChangeKey(user.ID), b, emailCodeTTL)
	pipe.Del(ctx, emailTriesKey(user.ID))
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, apierr.Internal(err)
	}
	subject, text := emailCodeMail(i18n.FromContext(ctx), user.Username, code)
	if err := cfg.Send(ctx, notify.Mail{To: []string{email}, Subject: subject, Text: text}); err != nil {
		s.Log.WarnContext(ctx, "email code mail failed", "host", cfg.Host, "err", err)
		s.Redis.Del(ctx, emailChangeKey(user.ID), emailMailKey(email))
		return nil, apierr.New(http.StatusBadGateway, notify.CodeMailSendFailed, "the mail server did not take the mail")
	}
	return nil, nil
}

// throttleEmailCode bounds the codes a user asks for, and with them the
// guesses they get, and the mails an address receives.
func (s *Service) throttleEmailCode(ctx context.Context, uid uuid.UUID, email string) error {
	limited := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many codes")
	first, err := s.Redis.SetNX(ctx, emailMailKey(email), 1, emailCodeEvery).Result()
	if err != nil {
		return apierr.Internal(err)
	}
	if !first {
		return limited
	}
	pipe := s.Redis.TxPipeline()
	n := pipe.Incr(ctx, emailCountKey(uid))
	pipe.ExpireNX(ctx, emailCountKey(uid), emailCodeWindow)
	if _, err := pipe.Exec(ctx); err != nil {
		return apierr.Internal(err)
	}
	if n.Val() > emailCodesPerWin {
		return limited
	}
	return nil
}

func emailCodeMail(l i18n.Lang, username, code string) (subject, text string) {
	return i18n.In(l, "Your EnvArk code: "+code, "EnvArk 验证码："+code),
		i18n.In(l,
			"Enter this code to use this address for the EnvArk account "+username+":\n\n"+code+"\n\nIt works for 10 minutes. If you did not ask for it, ignore this mail.\n",
			"输入下面的验证码，将此邮箱用于 EnvArk 账号 "+username+"：\n\n"+code+"\n\n验证码 10 分钟内有效。如果不是你在操作，忽略这封邮件即可。\n")
}

// ConfirmEmailChangeInput is the code of the mail.
type ConfirmEmailChangeInput struct {
	Body struct {
		Code string `json:"code" pattern:"^[0-9]{6}$"`
	}
}

func (s *Service) confirmEmailChange(ctx context.Context, in *ConfirmEmailChangeInput) (*struct{}, error) {
	user, err := s.ownEmailUser(ctx)
	if err != nil {
		return nil, err
	}
	expired := apierr.Conflict(CodeEmailCodeExpired, "no code waits; ask for a new one")
	key, triesKey := emailChangeKey(user.ID), emailTriesKey(user.ID)
	raw, err := s.Redis.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, expired
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var change emailChange
	if err := json.Unmarshal(raw, &change); err != nil {
		return nil, apierr.Internal(err)
	}
	// Each guess is counted before it is looked at, so guesses sent at the
	// same time do not get past the limit.
	pipe := s.Redis.TxPipeline()
	tries := pipe.Incr(ctx, triesKey)
	pipe.Expire(ctx, triesKey, emailCodeTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, apierr.Internal(err)
	}
	if tries.Val() > emailCodeTries {
		s.Redis.Del(ctx, key)
		return nil, expired
	}
	if subtle.ConstantTimeCompare(change.Hash, hashEmailCode(user.ID, change.Email, in.Body.Code)) != 1 {
		return nil, apierr.Invalid(apierr.Field("body.code", CodeInvalidEmailCode, "wrong code"))
	}
	if err := s.setOwnEmail(ctx, user, &change.Email); err != nil {
		return nil, err
	}
	s.Redis.Del(ctx, key, triesKey)
	s.tellFormerEmail(ctx, user, change.Email)
	return nil, nil
}

func (s *Service) removeEmail(ctx context.Context, _ *struct{}) (*struct{}, error) {
	user, err := s.ownEmailUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	// A code still on its way must not bring an email back.
	if err := s.Redis.Del(ctx, emailChangeKey(user.ID)).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	if user.Email == nil {
		return nil, nil
	}
	return nil, s.setOwnEmail(ctx, user, nil)
}

// setOwnEmail stores the verified email of a user, or none. Their logins stay
// as they are.
func (s *Service) setOwnEmail(ctx context.Context, user gen.User, email *string) error {
	before, after := "", ""
	if user.Email != nil {
		before = *user.Email
	}
	if email != nil {
		after = *email
	}
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.SetUserEmail(ctx, gen.SetUserEmailParams{ID: user.ID, Email: email, Verified: email != nil}); err != nil {
			return err
		}
		// The account belongs to no single organization: every organization
		// of the user sees the change, as with logins.
		return audit.RecordForUser(ctx, q, &user.ID, audit.Event{
			Action: audit.ActionMemberEmailChange, ResourceType: "user", Resource: user.Username,
			Detail: map[string]any{"from_email": before, "to_email": after},
		})
	})
	var prob *apierr.Problem
	if errors.As(AccountTaken(err), &prob) {
		return prob
	}
	if err != nil {
		return apierr.Internal(err)
	}
	return nil
}

// tellFormerEmail lets the reader of the verified email a user had know that
// it was replaced, in case it was not them.
func (s *Service) tellFormerEmail(ctx context.Context, user gen.User, email string) {
	if user.Email == nil || user.EmailVerifiedAt == nil || strings.EqualFold(*user.Email, email) {
		return
	}
	cfg, err := notify.LoadMail(ctx, s.DB.Queries, s.Keys)
	if err == nil && cfg != nil {
		l := i18n.FromContext(ctx)
		err = cfg.Send(ctx, notify.Mail{
			To:      []string{*user.Email},
			Subject: i18n.In(l, "The email of your EnvArk account was changed", "你的 EnvArk 账号已更换邮箱"),
			Text: i18n.In(l,
				"The EnvArk account "+user.Username+" now uses another email. If this was not you, tell your administrator right away.\n",
				"EnvArk 账号 "+user.Username+" 已改用其他邮箱。如果不是你在操作，请立即联系管理员。\n"),
		})
	}
	if err != nil {
		s.Log.WarnContext(ctx, "tell the former email", "err", err)
	}
}

// AccountTaken turns the failure to store an account whose username or
// verified email exists into its error; other errors pass through.
func AccountTaken(err error) error {
	switch {
	case db.IsUniqueViolation(err, "users_username_key"):
		return apierr.Conflict(apierr.CodeNameTaken, "username taken", apierr.Field("body.username", apierr.CodeNameTaken, "username taken"))
	case db.IsUniqueViolation(err, "users_verified_email_key"):
		return apierr.Conflict(CodeEmailInUse, "another account uses this email")
	}
	return err
}
