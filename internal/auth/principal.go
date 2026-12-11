package auth

import (
	"context"
	"time"
	"uuid"
)

// Principal is the authenticated caller of a request.
type Principal struct {
	Session         *Session
	UserID          uuid.UUID
	Username        string
	DisplayName     string
	IsInstanceAdmin bool
}

// Name is how the principal appears in audit logs and history.
func (p *Principal) Name() string { return p.Username }

// RecentlyVerified reports whether the user proved their identity within d.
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
