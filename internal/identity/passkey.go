package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// Error codes of the Passkey endpoints.
const (
	CodePasskeyUnavailable = "passkey_unavailable"
	CodeInvalidPasskey     = "invalid_passkey"
	CodeChallengeExpired   = "challenge_expired"
	CodePasskeyLimit       = "passkey_limit"
)

// MaxPasskeys is how many Passkeys one user may bind.
const MaxPasskeys = 10

// ceremonyTTL is how long a started Passkey ceremony may take.
const ceremonyTTL = 5 * time.Minute

// Passkeys runs WebAuthn ceremonies for one relying party.
type Passkeys struct {
	WA   *webauthn.WebAuthn
	RPID string
}

// NewPasskeys configures the relying party from the public address. It
// returns nil when the address is not configured: Passkeys are then off.
func NewPasskeys(pub config.Public) (*Passkeys, error) {
	if pub.URL == "" {
		return nil, nil
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          pub.RPID,
		RPDisplayName: "EnvArk",
		RPOrigins:     pub.Origins,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			// A Passkey alone logs in only when the device can find it without
			// being told the account.
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationPreferred,
		},
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: ceremonyTTL, TimeoutUVD: ceremonyTTL},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: ceremonyTTL, TimeoutUVD: ceremonyTTL},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("passkey relying party: %w", err)
	}
	return &Passkeys{WA: wa, RPID: pub.RPID}, nil
}

// passkeyUser is a user with their stored credentials, as the WebAuthn
// library sees them. The user handle is the user id.
type passkeyUser struct {
	user  gen.User
	rows  []gen.Passkey
	creds []webauthn.Credential
}

func newPasskeyUser(user gen.User, rows []gen.Passkey) (*passkeyUser, error) {
	u := &passkeyUser{user: user, rows: rows, creds: make([]webauthn.Credential, 0, len(rows))}
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal(r.Credential, &c); err != nil {
			return nil, fmt.Errorf("decode passkey %s: %w", r.ID, err)
		}
		u.creds = append(u.creds, c)
	}
	return u, nil
}

func (u *passkeyUser) WebAuthnID() []byte { id := u.user.ID; return id[:] }
func (u *passkeyUser) WebAuthnName() string {
	return u.user.Username
}
func (u *passkeyUser) WebAuthnDisplayName() string {
	if u.user.DisplayName != "" {
		return u.user.DisplayName
	}
	return u.user.Username
}
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// row returns the stored passkey a credential came from.
func (u *passkeyUser) row(credID []byte) (gen.Passkey, bool) {
	for _, r := range u.rows {
		if string(r.CredentialID) == string(credID) {
			return r, true
		}
	}
	return gen.Passkey{}, false
}

// beginRegistration starts binding a new Passkey; authenticators that already
// hold one of the user's credentials are excluded.
func (p *Passkeys) beginRegistration(u *passkeyUser) (*protocol.CredentialCreation, *webauthn.SessionData, error) {
	return p.WA.BeginRegistration(u, webauthn.WithExclusions(webauthn.Credentials(u.creds).CredentialDescriptors()))
}

// finishRegistration verifies the authenticator's answer and returns the row to store.
func (p *Passkeys) finishRegistration(u *passkeyUser, sess webauthn.SessionData, name string, response []byte) (gen.CreatePasskeyParams, error) {
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return gen.CreatePasskeyParams{}, err
	}
	cred, err := p.WA.CreateCredential(u, sess, parsed)
	if err != nil {
		return gen.CreatePasskeyParams{}, err
	}
	if _, dup := u.row(cred.ID); dup {
		return gen.CreatePasskeyParams{}, errors.New("credential already bound")
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return gen.CreatePasskeyParams{}, err
	}
	return gen.CreatePasskeyParams{
		ID: uuid.NewV7(), UserID: u.user.ID, RpID: p.RPID, CredentialID: cred.ID,
		Credential: raw, SignCount: int64(cred.Authenticator.SignCount), Name: name,
	}, nil
}

// beginAssertion starts proving possession of one of the user's Passkeys.
func (p *Passkeys) beginAssertion(u *passkeyUser) (*protocol.CredentialAssertion, *webauthn.SessionData, error) {
	return p.WA.BeginLogin(u)
}

// errPasskeyClone means the signature counter did not move forward: the
// assertion was replayed or the authenticator was cloned.
var errPasskeyClone = errors.New("passkey signature counter did not increase")

// finishAssertion verifies an assertion and returns what to write back to the
// stored passkey. A counter that does not move forward fails.
func (p *Passkeys) finishAssertion(u *passkeyUser, sess webauthn.SessionData, response []byte) (gen.UpdatePasskeyUseParams, error) {
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return gen.UpdatePasskeyUseParams{}, err
	}
	cred, err := p.WA.ValidateLogin(u, sess, parsed)
	if err != nil {
		return gen.UpdatePasskeyUseParams{}, err
	}
	return passkeyUse(u, cred)
}

// passkeyUse returns what a verified assertion writes back.
func passkeyUse(u *passkeyUser, cred *webauthn.Credential) (gen.UpdatePasskeyUseParams, error) {
	if cred.Authenticator.CloneWarning {
		return gen.UpdatePasskeyUseParams{}, errPasskeyClone
	}
	row, ok := u.row(cred.ID)
	if !ok {
		return gen.UpdatePasskeyUseParams{}, errors.New("unknown credential")
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return gen.UpdatePasskeyUseParams{}, err
	}
	return gen.UpdatePasskeyUseParams{ID: row.ID, Credential: raw, SignCount: int64(cred.Authenticator.SignCount)}, nil
}

// Ceremony state is kept in Redis between the two steps and taken out once.

func passkeyRegKey(uid uuid.UUID) string     { return "envark:passkey-reg:" + uid.String() }
func passkeyAssertKey(session string) string { return "envark:passkey-assert:" + session }
func passkeyReauthKey(session string) string { return "envark:passkey-reauth:" + session }

func (s *Service) putCeremony(ctx context.Context, key string, sess *webauthn.SessionData) error {
	b, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	return s.Redis.Set(ctx, key, b, ceremonyTTL).Err()
}

// takeCeremony returns the stored ceremony once; a second call finds nothing.
func (s *Service) takeCeremony(ctx context.Context, key string) (webauthn.SessionData, bool, error) {
	b, err := s.Redis.GetDel(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return webauthn.SessionData{}, false, nil
	}
	if err != nil {
		return webauthn.SessionData{}, false, err
	}
	var sess webauthn.SessionData
	if err := json.Unmarshal(b, &sess); err != nil {
		return webauthn.SessionData{}, false, nil
	}
	return sess, true, nil
}

func (s *Service) loadPasskeyUser(ctx context.Context, uid uuid.UUID) (*passkeyUser, error) {
	user, err := s.DB.GetUserByID(ctx, uid)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListUserPasskeys(ctx, uid)
	if err != nil {
		return nil, err
	}
	return newPasskeyUser(user, rows)
}

func (s *Service) requirePasskeys() error {
	if s.Passkeys == nil {
		return apierr.Conflict(CodePasskeyUnavailable, "passkeys are not configured on this server")
	}
	return nil
}

func registerPasskeys(api *httpapi.API, s *Service) {
	tags := []string{"auth"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "startPasskeyLogin", Method: http.MethodPost, Path: "/auth/login/passkey/start",
		Summary: "Start the Passkey step of a login", Tags: tags,
		Security: httpapi.BrowserAuth, Metadata: map[string]any{httpapi.MetaAllowMFAPending: true},
	}, s.startPasskeyLogin)
	huma.Register(api.V1, huma.Operation{
		OperationID: "loginPasskey", Method: http.MethodPost, Path: "/auth/login/passkey",
		Summary: "Complete login with a Passkey", Tags: tags,
		Security: httpapi.BrowserAuth, Metadata: map[string]any{httpapi.MetaAllowMFAPending: true},
	}, s.loginPasskey)
	huma.Register(api.V1, huma.Operation{
		OperationID: "startPasskeyReauth", Method: http.MethodPost, Path: "/auth/reauth/passkey/start",
		Summary: "Start confirming identity with a Passkey", Description: "Pass the answer as passkey to reauth.",
		Tags: tags, Security: httpapi.BrowserAuth,
	}, s.startPasskeyReauth)

	me := []string{"me"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "listPasskeys", Method: http.MethodGet, Path: "/me/passkeys",
		Summary: "List the bound Passkeys", Tags: me, Security: httpapi.BrowserAuth,
	}, s.listPasskeys)
	huma.Register(api.V1, huma.Operation{
		OperationID: "startPasskeyRegistration", Method: http.MethodPost, Path: "/me/passkeys/start",
		Summary: "Start binding a Passkey", Tags: me, Security: httpapi.BrowserAuth,
	}, s.startPasskeyRegistration)
	huma.Register(api.V1, huma.Operation{
		OperationID: "createPasskey", Method: http.MethodPost, Path: "/me/passkeys",
		Summary: "Finish binding a Passkey", Tags: me, Security: httpapi.BrowserAuth, DefaultStatus: http.StatusCreated,
	}, s.createPasskey)
	huma.Register(api.V1, huma.Operation{
		OperationID: "deletePasskey", Method: http.MethodDelete, Path: "/me/passkeys/{id}",
		Summary: "Remove a Passkey", Tags: me, Security: httpapi.BrowserAuth, DefaultStatus: http.StatusNoContent,
	}, s.deletePasskey)
}

// PasskeyOptionsOutput carries the options for navigator.credentials.
type PasskeyOptionsOutput struct {
	Body struct {
		Options json.RawMessage `json:"options" doc:"PublicKeyCredentialCreationOptionsJSON or PublicKeyCredentialRequestOptionsJSON"`
	}
}

func optionsOutput(v any) (*PasskeyOptionsOutput, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &PasskeyOptionsOutput{}
	out.Body.Options = b
	return out, nil
}

// PasskeyAssertionInput is the authenticator's answer to an assertion.
type PasskeyAssertionInput struct {
	Body struct {
		Credential json.RawMessage `json:"credential" doc:"AuthenticationResponseJSON from navigator.credentials.get"`
	}
}

func (s *Service) startPasskeyLogin(ctx context.Context, _ *struct{}) (*PasskeyOptionsOutput, error) {
	p := auth.FromContext(ctx)
	if !p.Session.MFAPending {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "no second factor pending")
	}
	if err := s.requirePasskeys(); err != nil {
		return nil, err
	}
	u, err := s.loadPasskeyUser(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if len(u.creds) == 0 {
		return nil, apierr.Conflict(apierr.CodeConflict, "no passkey bound")
	}
	assertion, sess, err := s.Passkeys.beginAssertion(u)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := s.putCeremony(ctx, passkeyAssertKey(p.Session.ID), sess); err != nil {
		return nil, apierr.Internal(err)
	}
	return optionsOutput(assertion.Response)
}

func (s *Service) loginPasskey(ctx context.Context, in *PasskeyAssertionInput) (*SessionCookieOutput, error) {
	p := auth.FromContext(ctx)
	if !p.Session.MFAPending {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "no second factor pending")
	}
	if err := s.requirePasskeys(); err != nil {
		return nil, err
	}
	u, err := s.loadPasskeyUser(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	fk := failKey(u.user.Username)
	if fails, _ := s.Redis.Get(ctx, fk).Int(); fails >= maxLoginFailures {
		_ = s.Sessions.Delete(ctx, p.Session)
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed attempts")
	}
	ok, err := s.checkPasskey(ctx, u, passkeyAssertKey(p.Session.ID), in.Body.Credential)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, s.secondFactorFailed(ctx, p, u.user.Username, &u.user.ID,
			apierr.Invalid(apierr.Field("body.credential", CodeInvalidPasskey, "passkey not accepted")))
	}
	s.Redis.Del(ctx, fk)
	// Issue a fresh token so the pre-MFA token cannot be reused.
	_ = s.Sessions.Delete(ctx, p.Session)
	token, err := s.createSession(ctx, u.user.ID, false, p.Session.ByEmail)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.recordLogin(ctx, u.user)
	return &SessionCookieOutput{SetCookie: httpapi.SessionCookie(token, s.CookieSecure, 0)}, nil
}

// checkPasskey verifies an assertion against the ceremony stored under key
// and records the use. The ceremony is consumed whatever the outcome, so
// every challenge is answered at most once. A missing ceremony is an error
// the client recovers from by starting again.
func (s *Service) checkPasskey(ctx context.Context, u *passkeyUser, key string, response []byte) (bool, error) {
	sess, found, err := s.takeCeremony(ctx, key)
	if err != nil {
		return false, apierr.Internal(err)
	}
	if !found {
		return false, apierr.Conflict(CodeChallengeExpired, "start the passkey verification again")
	}
	use, err := s.Passkeys.finishAssertion(u, sess, response)
	if err != nil {
		s.Log.InfoContext(ctx, "passkey assertion rejected", "user", u.user.Username, "err", err)
		return false, nil
	}
	n, err := s.DB.UpdatePasskeyUse(ctx, use)
	if err != nil {
		return false, apierr.Internal(err)
	}
	// Another request recorded the same or a later counter first.
	return n == 1, nil
}

func (s *Service) startPasskeyReauth(ctx context.Context, _ *struct{}) (*PasskeyOptionsOutput, error) {
	if err := s.requirePasskeys(); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	u, err := s.loadPasskeyUser(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if len(u.creds) == 0 {
		return nil, apierr.Conflict(apierr.CodeConflict, "no passkey bound")
	}
	assertion, sess, err := s.Passkeys.beginAssertion(u)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := s.putCeremony(ctx, passkeyReauthKey(p.Session.ID), sess); err != nil {
		return nil, apierr.Internal(err)
	}
	return optionsOutput(assertion.Response)
}

// reauthPasskey checks a Passkey answer for reauth.
func (s *Service) reauthPasskey(ctx context.Context, p *auth.Principal, response []byte) (bool, error) {
	if err := s.requirePasskeys(); err != nil {
		return false, err
	}
	u, err := s.loadPasskeyUser(ctx, p.UserID)
	if err != nil {
		return false, apierr.Internal(err)
	}
	return s.checkPasskey(ctx, u, passkeyReauthKey(p.Session.ID), response)
}

// PasskeyView is a bound Passkey.
type PasskeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func passkeyView(r gen.Passkey) PasskeyView {
	return PasskeyView{ID: r.ID.String(), Name: r.Name, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt}
}

// PasskeysOutput lists the caller's Passkeys.
type PasskeysOutput struct {
	Body struct {
		Passkeys []PasskeyView `json:"passkeys"`
	}
}

func (s *Service) listPasskeys(ctx context.Context, _ *struct{}) (*PasskeysOutput, error) {
	p := auth.FromContext(ctx)
	rows, err := s.DB.ListUserPasskeys(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &PasskeysOutput{}
	out.Body.Passkeys = make([]PasskeyView, 0, len(rows))
	for _, r := range rows {
		out.Body.Passkeys = append(out.Body.Passkeys, passkeyView(r))
	}
	return out, nil
}

func (s *Service) startPasskeyRegistration(ctx context.Context, _ *struct{}) (*PasskeyOptionsOutput, error) {
	if err := s.requirePasskeys(); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	u, err := s.loadPasskeyUser(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if len(u.creds) >= MaxPasskeys {
		return nil, apierr.Conflict(CodePasskeyLimit, fmt.Sprintf("at most %d passkeys", MaxPasskeys))
	}
	creation, sess, err := s.Passkeys.beginRegistration(u)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := s.putCeremony(ctx, passkeyRegKey(p.UserID), sess); err != nil {
		return nil, apierr.Internal(err)
	}
	return optionsOutput(creation.Response)
}

// CreatePasskeyInput finishes binding a Passkey.
type CreatePasskeyInput struct {
	Body struct {
		Name       string          `json:"name" minLength:"1" maxLength:"64" doc:"Shown in the list, e.g. MacBook Pro"`
		Credential json.RawMessage `json:"credential" doc:"RegistrationResponseJSON from navigator.credentials.create"`
	}
}

// PasskeyOutput returns one Passkey.
type PasskeyOutput struct {
	Body PasskeyView
}

func (s *Service) createPasskey(ctx context.Context, in *CreatePasskeyInput) (*PasskeyOutput, error) {
	if err := s.requirePasskeys(); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return nil, apierr.Invalid(apierr.Field("body.name", "invalid_name", "1 to 64 characters"))
	}
	p := auth.FromContext(ctx)
	sess, found, err := s.takeCeremony(ctx, passkeyRegKey(p.UserID))
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !found {
		return nil, apierr.Conflict(CodeChallengeExpired, "start binding the passkey again")
	}
	u, err := s.loadPasskeyUser(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if len(u.creds) >= MaxPasskeys {
		return nil, apierr.Conflict(CodePasskeyLimit, fmt.Sprintf("at most %d passkeys", MaxPasskeys))
	}
	row, err := s.Passkeys.finishRegistration(u, sess, name, in.Body.Credential)
	if err != nil {
		s.Log.InfoContext(ctx, "passkey registration rejected", "user", p.Username, "err", err)
		return nil, apierr.Invalid(apierr.Field("body.credential", CodeInvalidPasskey, "passkey not accepted"))
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreatePasskey(ctx, row); err != nil {
			return err
		}
		return audit.RecordForUser(ctx, q, &p.UserID, audit.Event{Action: audit.ActionPasskeyCreate, ResourceType: "user", Resource: p.Username, Detail: map[string]any{"name": name}})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Invalid(apierr.Field("body.credential", CodeInvalidPasskey, "passkey already bound"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	now := time.Now()
	return &PasskeyOutput{Body: PasskeyView{ID: row.ID.String(), Name: row.Name, CreatedAt: now}}, nil
}

// PasskeyPath selects one of the caller's Passkeys.
type PasskeyPath struct {
	ID string `path:"id" format:"uuid"`
}

func (s *Service) deletePasskey(ctx context.Context, in *PasskeyPath) (*struct{}, error) {
	if err := RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, apierr.NotFound("passkey")
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		n, err := q.DeletePasskey(ctx, gen.DeletePasskeyParams{ID: id, UserID: p.UserID})
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.NotFound("passkey")
		}
		return audit.RecordForUser(ctx, q, &p.UserID, audit.Event{Action: audit.ActionPasskeyDelete, ResourceType: "user", Resource: p.Username})
	})
	if err != nil {
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return nil, prob
		}
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
