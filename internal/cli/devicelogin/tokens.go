package devicelogin

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/identity"
)

// Resolve implements httpapi.CLITokens: the token must be known, its user
// enabled and unchanged in password since the login, and the login used
// within IdleLimit.
func (s *Service) Resolve(ctx context.Context, token, _ string) (*auth.Principal, error) {
	hash, ok := tokenHash(token)
	if !ok {
		return nil, apierr.Unauthenticated()
	}
	t, err := s.Accounts.TokenByHash(ctx, hash)
	if errors.Is(err, errNoToken) {
		return nil, apierr.Unauthenticated()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	now := s.clock()
	if !usable(t, now) {
		if now.Sub(t.LastUsedAt) > IdleLimit {
			if _, err := s.Accounts.DeleteToken(ctx, t.ID, t.UserID); err != nil && !errors.Is(err, errNoToken) && s.Log != nil {
				s.Log.WarnContext(ctx, "delete idle command-line login", "err", err)
			}
		}
		return nil, apierr.Unauthenticated()
	}
	if now.Sub(t.LastUsedAt) > time.Minute {
		if err := s.Accounts.TouchToken(ctx, t.ID); err != nil && s.Log != nil {
			s.Log.WarnContext(ctx, "record command-line login use", "err", err)
		}
	}
	return &auth.Principal{
		UserID: t.UserID, Username: t.Username, DisplayName: t.DisplayName, IsInstanceAdmin: t.IsInstanceAdmin,
		CLI: &auth.CLILogin{ID: t.ID, Device: t.DeviceName},
	}, nil
}

// usable reports whether a token may still act for its user at now. The
// database deletes the tokens of disabled users and changed passwords; this
// holds even if a row slipped through.
func usable(t TokenOwner, now time.Time) bool {
	if t.DisabledAt != nil {
		return false
	}
	if t.PasswordChangedAt != nil && t.PasswordChangedAt.After(t.CreatedAt) {
		return false
	}
	return now.Sub(t.LastUsedAt) <= IdleLimit
}

func deviceView(t Token) CLIDevice {
	return CLIDevice{ID: t.ID.String(), Name: t.DeviceName, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt}
}

// CLIWhoamiOutput describes the caller's command-line login.
type CLIWhoamiOutput struct {
	Body struct {
		User   CLIUser           `json:"user"`
		Orgs   []identity.OrgRef `json:"orgs" doc:"Organizations the user belongs to"`
		Device CLIDevice         `json:"device"`
	}
}

func (s *Service) whoami(ctx context.Context, _ *struct{}) (*CLIWhoamiOutput, error) {
	p := auth.FromContext(ctx)
	if !p.IsCLI() {
		return nil, apierr.Unauthenticated()
	}
	orgs, err := s.Accounts.Orgs(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	tokens, err := s.Accounts.Tokens(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	i := slices.IndexFunc(tokens, func(t Token) bool { return t.ID == p.CLI.ID })
	if i < 0 {
		return nil, apierr.Unauthenticated()
	}
	out := &CLIWhoamiOutput{}
	out.Body.User = CLIUser{ID: p.UserID.String(), Username: p.Username, DisplayName: p.DisplayName}
	out.Body.Orgs, out.Body.Device = orgs, deviceView(tokens[i])
	return out, nil
}

func (s *Service) logout(ctx context.Context, _ *struct{}) (*struct{}, error) {
	p := auth.FromContext(ctx)
	if !p.IsCLI() {
		return nil, apierr.Unauthenticated()
	}
	name, err := s.Accounts.DeleteToken(ctx, p.CLI.ID, p.UserID)
	if errors.Is(err, errNoToken) {
		return nil, nil
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.record(ctx, audit.Event{Action: audit.ActionCLILogout, ResourceType: "cli", Resource: name})
	return nil, nil
}

// CLILoginsOutput lists the caller's devices, newest login first.
type CLILoginsOutput struct {
	Body struct {
		Logins []CLIDevice `json:"logins"`
	}
}

func (s *Service) list(ctx context.Context, _ *struct{}) (*CLILoginsOutput, error) {
	p := auth.FromContext(ctx)
	tokens, err := s.Accounts.Tokens(ctx, p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	now := s.clock()
	out := &CLILoginsOutput{}
	out.Body.Logins = make([]CLIDevice, 0, len(tokens))
	for _, t := range tokens {
		// Logins idle past the limit no longer work; leave them out.
		if now.Sub(t.LastUsedAt) > IdleLimit {
			continue
		}
		out.Body.Logins = append(out.Body.Logins, deviceView(t))
	}
	return out, nil
}

// CLILoginPath selects one of the caller's command-line logins.
type CLILoginPath struct {
	ID string `path:"id" maxLength:"64" doc:"Login id"`
}

func (s *Service) revoke(ctx context.Context, in *CLILoginPath) (*struct{}, error) {
	p := auth.FromContext(ctx)
	id, err := uuid.Parse(strings.TrimSpace(in.ID))
	if err != nil {
		return nil, apierr.NotFound("command-line login")
	}
	name, err := s.Accounts.DeleteToken(ctx, id, p.UserID)
	if errors.Is(err, errNoToken) {
		return nil, apierr.NotFound("command-line login")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.record(ctx, audit.Event{Action: audit.ActionCLIRevoke, ResourceType: "cli", Resource: name})
	return nil, nil
}
