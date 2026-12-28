package identity

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// PasskeyCookie ties a started Passkey login to the browser that started it.
const PasskeyCookie = "envark_passkey"

const passkeyLoginPath = "/auth/passkey"

func registerPasskeyLogin(api *httpapi.API, s *Service) {
	tags := []string{"auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "startPasskeyOnlyLogin", Method: http.MethodPost, Path: passkeyLoginPath + "/start",
		Summary: "Start logging in with a Passkey alone", Tags: tags,
		Description: "The device offers the Passkeys it holds for this server, so no account is named.",
	}, s.startPasskeyOnlyLogin)
	huma.Register(api.V1, huma.Operation{
		OperationID: "loginPasskeyOnly", Method: http.MethodPost, Path: passkeyLoginPath,
		Summary: "Log in with a Passkey alone", Tags: tags, DefaultStatus: http.StatusNoContent,
		Description: "The device must have verified the user, with a PIN or biometrics. That makes two factors, so no other one is asked for.",
	}, s.loginPasskeyOnly)
}

// beginPasskeyLogin starts an assertion by whichever Passkey the device
// holds, with the user verified by the device.
func (p *Passkeys) beginPasskeyLogin() (*protocol.CredentialAssertion, *webauthn.SessionData, error) {
	return p.WA.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
}

// finishPasskeyLogin verifies the assertion; load finds the user the Passkey
// names.
func (p *Passkeys) finishPasskeyLogin(sess webauthn.SessionData, response []byte, load func(uuid.UUID) (*passkeyUser, error)) (*passkeyUser, gen.UpdatePasskeyUseParams, error) {
	var none gen.UpdatePasskeyUseParams
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return nil, none, err
	}
	var u *passkeyUser
	cred, err := p.WA.ValidateDiscoverableLogin(func(_, handle []byte) (webauthn.User, error) {
		var id uuid.UUID
		if len(handle) != len(id) {
			return nil, errors.New("not a user handle of this server")
		}
		copy(id[:], handle)
		var err error
		if u, err = load(id); err != nil {
			return nil, err
		}
		return u, nil
	}, sess, parsed)
	if err != nil {
		return u, none, err
	}
	use, err := passkeyUse(u, cred)
	return u, use, err
}

func passkeyLoginKey(cookie string) string {
	return "envark:passkey-login:" + hex.EncodeToString(HashLinkToken(cookie))
}

func (s *Service) passkeyCookie(value string, maxAge int) http.Cookie {
	return http.Cookie{
		Name: PasskeyCookie, Value: value, Path: httpapi.Prefix + passkeyLoginPath, HttpOnly: true,
		Secure: s.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	}
}

func (s *Service) requirePasskeyLogin(ctx context.Context) error {
	if err := s.requirePasskeys(); err != nil {
		return err
	}
	allowed, err := s.LoginPolicy(ctx)
	if err != nil {
		return apierr.Internal(err)
	}
	if !allowed.Passkey {
		return ErrMethodDisabled()
	}
	return nil
}

// PasskeyLoginOptionsOutput carries the options for navigator.credentials.get.
type PasskeyLoginOptionsOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		Options json.RawMessage `json:"options" doc:"PublicKeyCredentialRequestOptionsJSON"`
	}
}

func (s *Service) startPasskeyOnlyLogin(ctx context.Context, _ *struct{}) (*PasskeyLoginOptionsOutput, error) {
	if err := s.requirePasskeyLogin(ctx); err != nil {
		return nil, err
	}
	assertion, sess, err := s.Passkeys.beginPasskeyLogin()
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cookie, _ := NewLinkToken()
	if err := s.putCeremony(ctx, passkeyLoginKey(cookie), sess); err != nil {
		return nil, apierr.Internal(err)
	}
	options, err := json.Marshal(assertion.Response)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &PasskeyLoginOptionsOutput{SetCookie: s.passkeyCookie(cookie, int(ceremonyTTL.Seconds()))}
	out.Body.Options = options
	return out, nil
}

// PasskeyLoginInput is the device's answer.
type PasskeyLoginInput struct {
	Binding string `cookie:"envark_passkey" doc:"Set by startPasskeyOnlyLogin"`
	Body    struct {
		Credential json.RawMessage `json:"credential" doc:"AuthenticationResponseJSON from navigator.credentials.get"`
	}
}

// PasskeyLoginOutput sets the session cookie.
type PasskeyLoginOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

func (s *Service) loginPasskeyOnly(ctx context.Context, in *PasskeyLoginInput) (*PasskeyLoginOutput, error) {
	if err := s.requirePasskeyLogin(ctx); err != nil {
		return nil, err
	}
	expired := apierr.Conflict(CodeChallengeExpired, "start the passkey login again")
	if in.Binding == "" {
		return nil, expired
	}
	sess, found, err := s.takeCeremony(ctx, passkeyLoginKey(in.Binding))
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !found {
		return nil, expired
	}
	rejected := apierr.New(http.StatusUnauthorized, CodeInvalidPasskey, "passkey not accepted")
	u, use, err := s.Passkeys.finishPasskeyLogin(sess, in.Body.Credential, func(id uuid.UUID) (*passkeyUser, error) {
		return s.loadPasskeyUser(ctx, id)
	})
	if err != nil {
		// A signature cannot be guessed, so failures do not count towards
		// locking the account the answer names.
		s.Log.InfoContext(ctx, "passkey login rejected", "err", err)
		if u != nil {
			s.recordPasskeyFailure(ctx, u.user, "invalid_passkey")
		}
		return nil, rejected
	}
	if u.user.DisabledAt != nil {
		s.recordPasskeyFailure(ctx, u.user, "disabled")
		return nil, rejected
	}
	if s.Locked(ctx, u.user.Username) {
		return nil, ErrLocked()
	}
	n, err := s.DB.UpdatePasskeyUse(ctx, use)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if n != 1 {
		return nil, rejected
	}
	cookie, err := s.startSession(ctx, u.user, false, false)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.ClearFailures(ctx, u.user.Username)
	return &PasskeyLoginOutput{SetCookie: []http.Cookie{cookie, s.passkeyCookie("", -1)}}, nil
}

func (s *Service) recordPasskeyFailure(ctx context.Context, user gen.User, reason string) {
	audit.RecordForUserBestEffort(ctx, s.DB.Queries, s.Log, &user.ID, audit.Event{
		Action: audit.ActionLoginFailed, ResourceType: "user", Resource: user.Username, Result: audit.ResultFailure,
		ActorName: user.Username, Detail: map[string]any{"passkey": true, "reason": reason},
	})
}
