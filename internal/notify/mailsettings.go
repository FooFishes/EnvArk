package notify

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/version"
)

// The SMTP server is an instance setting, kept under "mail" in the instance
// settings. The password is sealed with the system key.

// Error codes of the mail settings.
const (
	CodeMailSendFailed = "mail_send_failed"
	CodeNoEmail        = "no_email"
	// CodePasswordRequired: a test against another server or account must
	// carry its own password, so the stored one never goes elsewhere.
	CodePasswordRequired = "password_required"
)

type storedMail struct {
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	Security  string    `json:"security"`
	Username  string    `json:"username,omitempty"`
	Password  []byte    `json:"password,omitempty"`
	From      string    `json:"from"`
	UpdatedAt time.Time `json:"updated_at"`
}

var mailPasswordAAD = []byte("envark/smtp-password/v1")

// otherTarget reports whether b points at another server, port or account
// than the stored settings, where the stored password must not be sent.
func (st *storedMail) otherTarget(b MailSettingsBody) bool {
	return strings.TrimSpace(b.Host) != st.Host || b.Port != st.Port || strings.TrimSpace(b.Username) != st.Username
}

func readStored(inst gen.Instance) (*storedMail, error) {
	var all struct {
		Mail *storedMail `json:"mail"`
	}
	if len(inst.Settings) > 0 {
		if err := json.Unmarshal(inst.Settings, &all); err != nil {
			return nil, err
		}
	}
	return all.Mail, nil
}

// LoadMail returns the configured SMTP server, or nil while none is configured.
func LoadMail(ctx context.Context, q *gen.Queries, keys *seal.Keyring) (*MailConfig, error) {
	inst, err := q.GetInstance(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st, err := readStored(inst)
	if err != nil || st == nil {
		return nil, err
	}
	return st.config(inst, keys)
}

func (st *storedMail) config(inst gen.Instance, keys *seal.Keyring) (*MailConfig, error) {
	c := &MailConfig{Host: st.Host, Port: st.Port, Security: st.Security, Username: st.Username, From: st.From}
	if len(st.Password) > 0 {
		sys, err := keys.UnwrapSystemKey(inst.SystemKey)
		if err != nil {
			return nil, err
		}
		pw, err := crypto.Open(sys, st.Password, mailPasswordAAD)
		if err != nil {
			return nil, err
		}
		c.Password = string(pw)
	}
	return c, nil
}

// MailService serves the Email page of the instance settings.
type MailService struct {
	DB   *db.DB
	Keys *seal.Keyring
	Log  *slog.Logger
}

// RegisterMail adds the mail settings operations to api.
func RegisterMail(api *httpapi.API, s *MailService) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"instance"}
		return op
	}
	const p = "/instance/mail"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getMailSettings", Method: http.MethodGet, Path: p, Summary: "The SMTP server that sends notification email"}), s.get)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateMailSettings", Method: http.MethodPut, Path: p, Summary: "Set the SMTP server"}), s.update)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteMailSettings", Method: http.MethodDelete, Path: p, Summary: "Stop sending email", DefaultStatus: http.StatusNoContent}), s.clear)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "testMailSettings", Method: http.MethodPost, Path: p + "/test", Summary: "Send a test email to the caller", DefaultStatus: http.StatusNoContent}), s.test)
}

// MailSettings is the SMTP server without its password.
type MailSettings struct {
	Configured  bool       `json:"configured"`
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	Security    string     `json:"security" enum:"starttls,tls,none"`
	Username    string     `json:"username"`
	HasPassword bool       `json:"has_password"`
	From        string     `json:"from"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
	version.Field
}

// mailVersion changes with every save and with removing the settings.
func mailVersion(st *storedMail) string {
	if st == nil {
		return version.Of(nil)
	}
	return version.Of(st.UpdatedAt)
}

// MailSettingsOutput answers the mail settings operations.
type MailSettingsOutput struct {
	Body MailSettings
}

// requireAdmin allows instance administrators only.
func requireAdmin(ctx context.Context) (*auth.Principal, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	if !p.IsInstanceAdmin {
		return nil, apierr.Forbidden()
	}
	return p, nil
}

func (s *MailService) load(ctx context.Context) (gen.Instance, *storedMail, error) {
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return inst, nil, err
	}
	st, err := readStored(inst)
	return inst, st, err
}

func view(st *storedMail) *MailSettingsOutput {
	out := &MailSettingsOutput{}
	out.Body.Security = SecurityStartTLS
	out.Body.Port = DefaultPort(SecurityStartTLS)
	if st != nil {
		at := st.UpdatedAt
		out.Body = MailSettings{
			Configured: true, Host: st.Host, Port: st.Port, Security: st.Security, Username: st.Username,
			HasPassword: len(st.Password) > 0, From: st.From, UpdatedAt: &at,
		}
	}
	out.Body.Version = mailVersion(st)
	return out
}

func (s *MailService) get(ctx context.Context, _ *struct{}) (*MailSettingsOutput, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	_, st, err := s.load(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return view(st), nil
}

// MailSettingsBody sets the SMTP server.
type MailSettingsBody struct {
	Host     string `json:"host" minLength:"1" maxLength:"253"`
	Port     int    `json:"port" doc:"1 to 65535; others fail with invalid_port"`
	Security string `json:"security" enum:"starttls,tls,none"`
	Username string `json:"username,omitempty" maxLength:"256"`
	// Password nil keeps the stored one; "" removes it.
	Password *string `json:"password,omitempty" maxLength:"1024" doc:"Absent keeps the stored password; empty removes it"`
	From     string  `json:"from" minLength:"3" maxLength:"320" doc:"Sender address, optionally with a name"`
}

func (b MailSettingsBody) validate() error {
	var fields []apierr.FieldError
	if strings.ContainsAny(b.Host, " /:") {
		fields = append(fields, apierr.Field("body.host", "invalid_host", "a host name or IP address"))
	}
	if b.Port < 1 || b.Port > 65535 {
		fields = append(fields, apierr.Field("body.port", "invalid_port", "1 to 65535"))
	}
	if _, err := mail.ParseAddress(b.From); err != nil {
		fields = append(fields, apierr.Field("body.from", "invalid_email", "not an email address"))
	}
	if len(fields) > 0 {
		return apierr.Invalid(fields...)
	}
	return nil
}

// UpdateMailInput sets the SMTP server.
type UpdateMailInput struct {
	Body struct {
		MailSettingsBody
		version.Given
	}
}

// merge applies the body to the stored settings, sealing a new password.
func (s *MailService) merge(inst gen.Instance, old *storedMail, b MailSettingsBody) (*storedMail, error) {
	st := &storedMail{
		Host: strings.TrimSpace(b.Host), Port: b.Port, Security: b.Security, Username: strings.TrimSpace(b.Username),
		From: strings.TrimSpace(b.From), UpdatedAt: time.Now().UTC(),
	}
	switch {
	case b.Password == nil && old != nil:
		st.Password = old.Password
	case b.Password != nil && *b.Password != "":
		sys, err := s.Keys.UnwrapSystemKey(inst.SystemKey)
		if err != nil {
			return nil, err
		}
		st.Password = crypto.Seal(sys, []byte(*b.Password), mailPasswordAAD)
	}
	return st, nil
}

func (s *MailService) update(ctx context.Context, in *UpdateMailInput) (*MailSettingsOutput, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := in.Body.validate(); err != nil {
		return nil, err
	}
	inst, old, err := s.load(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := version.Check(in.Body.Version, mailVersion(old)); err != nil {
		return nil, err
	}
	st, err := s.merge(inst, old, in.Body.MailSettingsBody)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.SetInstanceMail(ctx, raw); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionMailUpdate, ResourceType: "instance", Resource: "mail", Detail: map[string]any{"host": st.Host}})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return view(st), nil
}

func (s *MailService) clear(ctx context.Context, _ *struct{}) (*struct{}, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.ClearInstanceMail(ctx); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionMailUpdate, ResourceType: "instance", Resource: "mail", Detail: map[string]any{"cleared": true}})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// TestMailInput sends a test message with the given settings, which need not be saved yet.
type TestMailInput struct {
	Body MailSettingsBody
}

func (s *MailService) test(ctx context.Context, in *TestMailInput) (*struct{}, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := in.Body.validate(); err != nil {
		return nil, err
	}
	user, err := s.DB.GetUserByID(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if user.Email == nil || *user.Email == "" {
		return nil, apierr.Invalid(apierr.Field("body", CodeNoEmail, "your account has no email address"))
	}
	inst, old, err := s.load(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if in.Body.Password == nil && old != nil && len(old.Password) > 0 && old.otherTarget(in.Body) {
		return nil, apierr.Invalid(apierr.Field("body.password", CodePasswordRequired,
			"enter the password again to test another server, port or user name"))
	}
	st, err := s.merge(inst, old, in.Body)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cfg, err := st.config(inst, s.Keys)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	lang := i18n.FromContext(ctx)
	err = cfg.Send(ctx, Mail{
		To:      []string{*user.Email},
		Subject: i18n.In(lang, "EnvArk test email", "EnvArk 测试邮件"),
		Text: i18n.In(lang,
			"This is a test email. If you can read it, EnvArk can send mail through "+cfg.Host+".\n",
			"这是一封测试邮件。收到这封邮件说明 EnvArk 可以通过 "+cfg.Host+" 发信。\n"),
	})
	if err != nil {
		if s.Log != nil {
			s.Log.WarnContext(ctx, "test mail failed", "host", cfg.Host, "err", err)
		}
		return nil, apierr.Invalid(apierr.Field("body", CodeMailSendFailed, err.Error()))
	}
	return nil, nil
}
