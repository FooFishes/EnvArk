// Package devicelogin lets envark log in as a user, in the style of the OAuth
// 2.0 device authorization grant (RFC 8628).
//
// envark login starts a request and gets a secret device code, a short user
// code and the address of the Web console's confirmation page. The developer
// opens the page in a browser, logs in if needed, checks that the code matches
// the terminal and allows or denies the device. Meanwhile envark polls; once
// allowed it receives a command-line login token. The token is opaque, starts
// with evc_, is stored only as its SHA-256 and acts as the user, within the
// user's path policies, on the operations the command-line tools need.
//
// Pending requests live in Redis next to the sessions, so every replica sees
// them and they disappear by themselves. Tokens live in PostgreSQL: they last
// until the device logs out, the user revokes it in 个人设置, changes the
// password or is disabled.
package devicelogin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// Timing of the flow.
const (
	// RequestTTL is how long a user code can be confirmed.
	RequestTTL = 10 * time.Minute
	// PollInterval is the slowest pace envark polls at.
	PollInterval = 5 * time.Second
	// keepAfterExpiry keeps an expired request around so the confirmation
	// page can say it expired instead of not knowing the code.
	keepAfterExpiry = 10 * time.Minute
	// IdleLimit ends a command-line login not used for this long.
	IdleLimit = 90 * 24 * time.Hour
)

// Throttling.
const (
	// maxStarts limits new requests per client address and window.
	maxStarts   = 30
	startWindow = 10 * time.Minute
	// maxCodeFailures limits wrong user codes a user may enter per window.
	maxCodeFailures  = 10
	codeFailWindow   = 15 * time.Minute
	maxDeviceNameLen = 64
)

// Error codes of the device polling endpoint, as in RFC 8628.
const (
	CodePending      = "authorization_pending"
	CodeSlowDown     = "slow_down"
	CodeAccessDenied = "access_denied"
	CodeExpired      = "expired_token"
	CodeInvalidGrant = "invalid_grant"
)

// Error codes of the confirmation page.
const (
	CodeUserCodeInvalid = "cli_code_invalid"
	CodeUserCodeExpired = "cli_code_expired"
	CodeUserCodeUsed    = "cli_code_used"
)

// Request statuses shown on the confirmation page.
const (
	StatusPending = "pending"
	StatusAllowed = "allowed"
	StatusDenied  = "denied"
	StatusExpired = "expired"
)

var (
	errNoRequest = errors.New("devicelogin: no such request")
	errCodeTaken = errors.New("devicelogin: user code in use")
	errNoToken   = errors.New("devicelogin: no such token")
)

// Request is a device authorization that envark login started.
type Request struct {
	DeviceHash string    `json:"dh"`
	UserCode   string    `json:"uc"`
	DeviceName string    `json:"dn"`
	ClientIP   string    `json:"ip,omitempty"`
	CreatedAt  time.Time `json:"c"`
	ExpiresAt  time.Time `json:"e"`
	// Decision is the browser's answer, once given.
	Decision *Decision `json:"-"`
}

// keepUntil is when the request is forgotten.
func (r Request) keepUntil() time.Time { return r.ExpiresAt.Add(keepAfterExpiry) }

// status is what the confirmation page shows at now.
func (r Request) status(now time.Time) string {
	switch {
	case r.Decision != nil && r.Decision.Allowed:
		return StatusAllowed
	case r.Decision != nil:
		return StatusDenied
	case !now.Before(r.ExpiresAt):
		return StatusExpired
	default:
		return StatusPending
	}
}

// Decision is how a user answered a request in the browser.
type Decision struct {
	Allowed bool      `json:"allowed"`
	UserID  uuid.UUID `json:"uid"`
	At      time.Time `json:"at"`
}

// Requests keeps device authorization requests and the counters that
// throttle the flow. All of it is shared by the replicas.
type Requests interface {
	// Add stores r under its device hash and its user code until
	// r.keepUntil(). It fails with errCodeTaken when the user code is in use.
	Add(ctx context.Context, r Request) error
	// ByDevice and ByUserCode find a request with its decision, else errNoRequest.
	ByDevice(ctx context.Context, deviceHash string) (Request, error)
	ByUserCode(ctx context.Context, userCode string) (Request, error)
	// Decide records the first answer to r; it reports false when r was
	// answered already.
	Decide(ctx context.Context, r Request, d Decision) (bool, error)
	// Claim marks an allowed request as exchanged for a token; exactly one
	// caller gets true.
	Claim(ctx context.Context, r Request) (bool, error)
	// PollDue reports whether the device may poll now: at most once per interval.
	PollDue(ctx context.Context, deviceHash string, interval time.Duration) (bool, error)
	// Hit counts an attempt under key and returns the count in the current
	// window, which starts with the first attempt.
	Hit(ctx context.Context, key string, window time.Duration) (int, error)
	// Count returns the attempts under key in the current window.
	Count(ctx context.Context, key string) (int, error)
}

// Token is a command-line login as the device list shows it.
type Token struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	DeviceName string
	CreatedAt  time.Time
	LastUsedAt time.Time
}

// TokenOwner is a token together with the account it acts for.
type TokenOwner struct {
	Token
	Username          string
	DisplayName       string
	IsInstanceAdmin   bool
	DisabledAt        *time.Time
	PasswordChangedAt *time.Time
}

// Account is a user as the flow needs it.
type Account struct {
	ID          uuid.UUID
	Username    string
	DisplayName string
	Disabled    bool
}

// OrgRef names an organization.
type OrgRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Accounts reads users and stores command-line login tokens.
type Accounts interface {
	User(ctx context.Context, id uuid.UUID) (Account, error)
	Orgs(ctx context.Context, userID uuid.UUID) ([]OrgRef, error)
	CreateToken(ctx context.Context, t Token, hash []byte) error
	// TokenByHash fails with errNoToken for unknown tokens.
	TokenByHash(ctx context.Context, hash []byte) (TokenOwner, error)
	TouchToken(ctx context.Context, id uuid.UUID) error
	Tokens(ctx context.Context, userID uuid.UUID) ([]Token, error)
	// DeleteToken removes a token of the user and returns its device name,
	// else errNoToken.
	DeleteToken(ctx context.Context, id, userID uuid.UUID) (string, error)
}

// Service implements the flow, the token resolution and the device list.
type Service struct {
	Requests Requests
	Accounts Accounts
	// Audit records an event; failures are logged by the implementation.
	Audit func(ctx context.Context, e audit.Event)
	Log   *slog.Logger
	// PublicURL is ENVARK_PUBLIC_URL without a trailing slash. When empty the
	// confirmation address is relative and envark puts its server in front.
	PublicURL string
	now       func() time.Time
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Service) record(ctx context.Context, e audit.Event) {
	if s.Audit != nil {
		s.Audit(ctx, e)
	}
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	tags := []string{"cli-auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "startCliLogin", Method: http.MethodPost, Path: "/auth/cli/device",
		Summary: "Start logging a command-line device in", Tags: tags,
		Description: "Returns a device code to poll cliLoginToken with, and a short user code the developer confirms on verification_uri. " +
			"Requests expire after 10 minutes.",
	}, s.start)
	huma.Register(api.V1, huma.Operation{
		OperationID: "cliLoginToken", Method: http.MethodPost, Path: "/auth/cli/token",
		Summary: "Poll for the command-line login token", Tags: tags,
		Description: "Fails with authorization_pending until the user code is confirmed, slow_down when polled faster than the interval, " +
			"access_denied when the user denied the device and expired_token when the code expired. Returns the token once.",
	}, s.poll)
	huma.Register(api.V1, huma.Operation{
		OperationID: "getCliLoginRequest", Method: http.MethodGet, Path: "/auth/cli/requests/{code}",
		Summary: "The device waiting for a user code", Tags: tags, Security: httpapi.SessionAuth,
		Description: "For the confirmation page. Wrong codes count against a limit per user.",
	}, s.lookup)
	huma.Register(api.V1, huma.Operation{
		OperationID: "allowCliLogin", Method: http.MethodPost, Path: "/auth/cli/requests/{code}/allow",
		Summary: "Let the device log in as the caller", Tags: tags, Security: httpapi.SessionAuth,
	}, s.allow)
	huma.Register(api.V1, huma.Operation{
		OperationID: "denyCliLogin", Method: http.MethodPost, Path: "/auth/cli/requests/{code}/deny",
		Summary: "Refuse the device", Tags: tags, Security: httpapi.SessionAuth,
	}, s.deny)
	huma.Register(api.V1, huma.Operation{
		OperationID: "cliWhoami", Method: http.MethodGet, Path: "/auth/cli/whoami",
		Summary: "The user and device of the caller's command-line login", Tags: tags, Security: httpapi.CLIAuth,
	}, s.whoami)
	huma.Register(api.V1, huma.Operation{
		OperationID: "cliLogout", Method: http.MethodDelete, Path: "/auth/cli/token",
		Summary: "End the caller's command-line login", Tags: tags, Security: httpapi.CLIAuth, DefaultStatus: http.StatusNoContent,
	}, s.logout)

	me := []string{"me"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "listCliLogins", Method: http.MethodGet, Path: "/me/cli-logins",
		Summary: "The caller's command-line logins, one per device", Tags: me, Security: httpapi.SessionAuth,
	}, s.list)
	huma.Register(api.V1, huma.Operation{
		OperationID: "revokeCliLogin", Method: http.MethodDelete, Path: "/me/cli-logins/{id}",
		Summary: "End a command-line login of the caller", Tags: me, Security: httpapi.SessionAuth, DefaultStatus: http.StatusNoContent,
	}, s.revoke)
}

func rateLimited() *apierr.Problem {
	return apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many attempts")
}
