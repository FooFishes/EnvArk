package devicelogin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/identity"
)

// ConfirmPath is the Web console page where developers confirm a user code.
const ConfirmPath = "/cli/confirm"

// StartCLILoginInput names the device.
type StartCLILoginInput struct {
	Body struct {
		DeviceName string `json:"device_name" minLength:"1" maxLength:"256" doc:"Shown on the confirmation page and in the personal settings; envark sends the host name. At most 64 characters."`
	}
}

// StartCLILoginOutput is a new request.
type StartCLILoginOutput struct {
	Body struct {
		DeviceCode              string `json:"device_code" doc:"Secret to poll cliLoginToken with; never shown to people"`
		UserCode                string `json:"user_code" doc:"Short code shown in the terminal and on the confirmation page, e.g. WDJB-MJHT"`
		VerificationURI         string `json:"verification_uri" doc:"Confirmation page to type the user code into; a path when the server has no public address"`
		VerificationURIComplete string `json:"verification_uri_complete" doc:"The confirmation page with the user code filled in, for opening in a browser"`
		ExpiresIn               int    `json:"expires_in" doc:"Seconds until the user code expires"`
		Interval                int    `json:"interval" doc:"Seconds to wait between polls"`
	}
}

func (s *Service) verificationURI() string { return s.PublicURL + ConfirmPath }

func (s *Service) start(ctx context.Context, in *StartCLILoginInput) (*StartCLILoginOutput, error) {
	name, ok := cleanDeviceName(in.Body.DeviceName)
	if !ok {
		return nil, apierr.Invalid(apierr.Field("body.device_name", "invalid_device_name", "1 to 64 characters, no control characters"))
	}
	ip := audit.ClientIP(ctx)
	n, err := s.Requests.Hit(ctx, "start:"+ip, startWindow)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if n > maxStarts {
		return nil, rateLimited()
	}
	now := s.clock()
	code := newDeviceCode()
	dh, _ := deviceHash(code)
	r := Request{DeviceHash: dh, DeviceName: name, ClientIP: ip, CreatedAt: now, ExpiresAt: now.Add(RequestTTL)}
	// A clash of user codes is rare; try a few fresh ones.
	for range 5 {
		r.UserCode = newUserCode()
		err = s.Requests.Add(ctx, r)
		if !errors.Is(err, errCodeTaken) {
			break
		}
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &StartCLILoginOutput{}
	out.Body.DeviceCode, out.Body.UserCode = code, r.UserCode
	out.Body.VerificationURI = s.verificationURI()
	out.Body.VerificationURIComplete = s.verificationURI() + "?code=" + url.QueryEscape(r.UserCode)
	out.Body.ExpiresIn, out.Body.Interval = int(RequestTTL.Seconds()), int(PollInterval.Seconds())
	return out, nil
}

// CLILoginTokenInput carries the device code.
type CLILoginTokenInput struct {
	Body struct {
		DeviceCode string `json:"device_code" minLength:"1" maxLength:"128"`
	}
}

// CLIUser is the account a command-line login acts as.
type CLIUser struct {
	ID          string `json:"id" format:"uuid"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

// CLIDevice is one command-line login.
type CLIDevice struct {
	ID         string    `json:"id" format:"uuid"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"created_at" doc:"When the device logged in"`
	LastUsedAt time.Time `json:"last_used_at" doc:"Last request made with the login, to the minute"`
}

// CLILoginTokenOutput hands the token over, once.
type CLILoginTokenOutput struct {
	Body struct {
		AccessToken string            `json:"access_token" doc:"Send as Authorization: Bearer <token>; keep it in the system keychain"`
		TokenType   string            `json:"token_type" enum:"Bearer"`
		User        CLIUser           `json:"user"`
		Orgs        []identity.OrgRef `json:"orgs" doc:"Organizations the user belongs to"`
		Device      CLIDevice         `json:"device"`
	}
}

func (s *Service) poll(ctx context.Context, in *CLILoginTokenInput) (*CLILoginTokenOutput, error) {
	invalid := apierr.New(http.StatusBadRequest, CodeInvalidGrant, "unknown or used device code")
	dh, ok := deviceHash(in.Body.DeviceCode)
	if !ok {
		return nil, invalid
	}
	r, err := s.Requests.ByDevice(ctx, dh)
	if errors.Is(err, errNoRequest) {
		return nil, apierr.New(http.StatusGone, CodeExpired, "the user code expired; start again")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// A little slack, so a device polling at the interval is not slowed down by network jitter.
	due, err := s.Requests.PollDue(ctx, dh, PollInterval-time.Second)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !due {
		return nil, apierr.New(http.StatusTooManyRequests, CodeSlowDown, "poll at most once per interval")
	}
	now := s.clock()
	switch r.status(now) {
	case StatusPending:
		return nil, apierr.New(http.StatusBadRequest, CodePending, "the user code has not been confirmed yet")
	case StatusExpired:
		return nil, apierr.New(http.StatusGone, CodeExpired, "the user code expired; start again")
	case StatusDenied:
		return nil, apierr.New(http.StatusForbidden, CodeAccessDenied, "the login was denied")
	}
	won, err := s.Requests.Claim(ctx, r)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !won {
		return nil, invalid
	}
	user, err := s.Accounts.User(ctx, r.Decision.UserID)
	if err != nil || user.Disabled {
		// The user was removed or disabled between allowing and polling.
		return nil, apierr.New(http.StatusForbidden, CodeAccessDenied, "the account cannot log in")
	}
	orgs, err := s.Accounts.Orgs(ctx, user.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	token := newToken()
	hash, _ := tokenHash(token)
	t := Token{ID: uuid.NewV7(), UserID: user.ID, DeviceName: r.DeviceName, CreatedAt: now, LastUsedAt: now}
	if err := s.Accounts.CreateToken(ctx, t, hash); err != nil {
		return nil, apierr.Internal(err)
	}
	actx := auth.WithPrincipal(ctx, &auth.Principal{UserID: user.ID, Username: user.Username, CLI: &auth.CLILogin{ID: t.ID, Device: t.DeviceName}})
	s.record(actx, audit.Event{
		Action: audit.ActionCLILogin, ResourceType: "cli", Resource: r.DeviceName,
		Detail: map[string]any{"user_code": r.UserCode},
	})
	out := &CLILoginTokenOutput{}
	out.Body.AccessToken, out.Body.TokenType = token, "Bearer"
	out.Body.User = CLIUser{ID: user.ID.String(), Username: user.Username, DisplayName: user.DisplayName}
	out.Body.Orgs = orgs
	out.Body.Device = deviceView(t)
	return out, nil
}

// CLICodePath selects a request by its user code.
type CLICodePath struct {
	Code string `path:"code" maxLength:"32" doc:"The user code, in any case, with or without the hyphen"`
}

// CLILoginRequest is a request as the confirmation page shows it.
type CLILoginRequest struct {
	UserCode   string    `json:"user_code"`
	DeviceName string    `json:"device_name"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Status     string    `json:"status" enum:"pending,allowed,denied,expired"`
}

// CLILoginRequestOutput returns one request.
type CLILoginRequestOutput struct {
	Body CLILoginRequest
}

func (s *Service) view(r Request) *CLILoginRequestOutput {
	return &CLILoginRequestOutput{Body: CLILoginRequest{
		UserCode: r.UserCode, DeviceName: r.DeviceName, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, Status: r.status(s.clock()),
	}}
}

// find looks a user code up for the logged-in caller. Wrong codes count
// against a limit per user, so codes cannot be guessed from one account.
func (s *Service) find(ctx context.Context, code string) (Request, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return Request{}, apierr.Unauthenticated()
	}
	key := "code:" + p.UserID.String()
	n, err := s.Requests.Count(ctx, key)
	if err != nil {
		return Request{}, apierr.Internal(err)
	}
	if n >= maxCodeFailures {
		return Request{}, rateLimited()
	}
	notFound := apierr.New(http.StatusNotFound, CodeUserCodeInvalid, "no device is waiting for this code")
	uc, ok := normalizeUserCode(code)
	var r Request
	if ok {
		r, err = s.Requests.ByUserCode(ctx, uc)
	}
	if !ok || errors.Is(err, errNoRequest) {
		if _, err := s.Requests.Hit(ctx, key, codeFailWindow); err != nil {
			return Request{}, apierr.Internal(err)
		}
		return Request{}, notFound
	}
	if err != nil {
		return Request{}, apierr.Internal(err)
	}
	return r, nil
}

func (s *Service) lookup(ctx context.Context, in *CLICodePath) (*CLILoginRequestOutput, error) {
	r, err := s.find(ctx, in.Code)
	if err != nil {
		return nil, err
	}
	return s.view(r), nil
}

func (s *Service) allow(ctx context.Context, in *CLICodePath) (*CLILoginRequestOutput, error) {
	return s.decide(ctx, in.Code, true)
}

func (s *Service) deny(ctx context.Context, in *CLICodePath) (*CLILoginRequestOutput, error) {
	return s.decide(ctx, in.Code, false)
}

func (s *Service) decide(ctx context.Context, code string, allow bool) (*CLILoginRequestOutput, error) {
	r, err := s.find(ctx, code)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	switch r.status(now) {
	case StatusExpired:
		return nil, apierr.New(http.StatusGone, CodeUserCodeExpired, "the user code expired")
	case StatusAllowed, StatusDenied:
		return nil, apierr.Conflict(CodeUserCodeUsed, "the request was answered already")
	}
	p := auth.FromContext(ctx)
	d := Decision{Allowed: allow, UserID: p.UserID, At: now}
	first, err := s.Requests.Decide(ctx, r, d)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !first {
		return nil, apierr.Conflict(CodeUserCodeUsed, "the request was answered already")
	}
	r.Decision = &d
	if !allow {
		s.record(ctx, audit.Event{
			Action: audit.ActionCLILoginDenied, ResourceType: "cli", Resource: r.DeviceName, Result: audit.ResultDenied,
			Detail: map[string]any{"user_code": r.UserCode},
		})
	}
	return s.view(r), nil
}
