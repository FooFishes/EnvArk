package auth

import (
	"context"
	"time"
	"uuid"
)

// Principal is the authenticated caller of a request: a logged-in user, or a
// machine identity holding an access token (then Machine is set and the user
// fields are empty).
type Principal struct {
	Session         *Session
	UserID          uuid.UUID
	Username        string
	DisplayName     string
	IsInstanceAdmin bool
	Machine         *Machine
}

// Machine identity kinds.
const (
	MachineAppRole = "approle"
	MachineOIDC    = "oidc"
)

// Machine is a machine identity calling with an access token.
type Machine struct {
	ID    uuid.UUID
	OrgID uuid.UUID
	Name  string
	// Kind is MachineAppRole or MachineOIDC.
	Kind string
	// TokenID identifies the access token (its hash), for renewal and revocation.
	TokenID string
}

// IsMachine reports whether the caller is a machine identity.
func (p *Principal) IsMachine() bool { return p != nil && p.Machine != nil }

// Name is how the principal appears in audit logs and history.
func (p *Principal) Name() string {
	if p.Machine != nil {
		return p.Machine.Name
	}
	return p.Username
}

// RecentlyVerified reports whether the user proved their identity within d.
// Machine identities never count as recently verified.
func (p *Principal) RecentlyVerified(now time.Time, d time.Duration) bool {
	return p.Session != nil && now.Sub(p.Session.VerifiedAt) <= d
}

type principalKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the principal of the request, or nil.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p
}
