package notify

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"

	gomail "github.com/wneessen/go-mail"
)

// Connection security of an SMTP server.
const (
	SecurityStartTLS = "starttls"
	SecurityTLS      = "tls"
	SecurityNone     = "none"
)

// MailTimeout bounds one SMTP session.
const MailTimeout = 20 * time.Second

// MailConfig is an SMTP server to send through.
type MailConfig struct {
	Host     string
	Port     int
	Security string
	Username string
	Password string
	// From is the sender address, optionally with a name: EnvArk <envark@example.com>.
	From string
}

// DefaultPort is the usual port of a security mode.
func DefaultPort(security string) int {
	switch security {
	case SecurityTLS:
		return 465
	case SecurityNone:
		return 25
	default:
		return 587
	}
}

// Validate checks the configuration without connecting.
func (c MailConfig) Validate() error {
	if strings.TrimSpace(c.Host) == "" {
		return errors.New("host is required")
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("port must be 1 to 65535")
	}
	switch c.Security {
	case SecurityStartTLS, SecurityTLS, SecurityNone:
	default:
		return errors.New("security must be starttls, tls or none")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return errors.New("from is not an email address")
	}
	return nil
}

// Mail is one plain-text message.
type Mail struct {
	To      []string
	Subject string
	Text    string
}

// Send delivers the message in one SMTP session.
func (c MailConfig) Send(ctx context.Context, m Mail) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if len(m.To) == 0 {
		return errors.New("no recipients")
	}
	msg := gomail.NewMsg()
	if err := msg.From(c.From); err != nil {
		return err
	}
	if err := msg.To(m.To...); err != nil {
		return err
	}
	msg.Subject(m.Subject)
	msg.SetDate()
	msg.SetBodyString(gomail.TypeTextPlain, m.Text)

	opts := []gomail.Option{gomail.WithPort(c.Port), gomail.WithTimeout(MailTimeout)}
	switch c.Security {
	case SecurityTLS:
		opts = append(opts, gomail.WithSSL())
	case SecurityNone:
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	default:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}
	if c.Username != "" {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover), gomail.WithUsername(c.Username), gomail.WithPassword(c.Password))
	}
	client, err := gomail.NewClient(strings.TrimSpace(c.Host), opts...)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, MailTimeout)
	defer cancel()
	return client.DialAndSendWithContext(ctx, msg)
}
