package databases

import (
	"context"
	"time"

	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// Run rotates due passwords and drops expired or revoked temporary accounts
// until ctx ends. Replicas share the work through leases.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		s.RunDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// RunDue does everything that is due now and returns how many items it
// handled. While the server is sealed nothing is claimed: the work waits,
// without failing, until the server is unsealed.
func (s *Service) RunDue(ctx context.Context) int {
	n := 0
	for ctx.Err() == nil && !s.Keys.Sealed() {
		id, err := s.DB.ClaimDueRotation(ctx, gen.ClaimDueRotationParams{LeaseSeconds: lease.Seconds(), Gateways: s.localGateways()})
		if db.IsNotFound(err) {
			break
		}
		if err != nil {
			s.Log.WarnContext(ctx, "claim due rotation", "err", err)
			break
		}
		if err := s.rotate(ctx, id); err != nil {
			s.Log.InfoContext(ctx, "rotation failed", "rotation", id, "err", err)
		}
		n++
	}
	for ctx.Err() == nil && !s.Keys.Sealed() {
		id, err := s.DB.ClaimDueCredential(ctx, gen.ClaimDueCredentialParams{LeaseSeconds: lease.Seconds(), Gateways: s.localGateways()})
		if db.IsNotFound(err) {
			break
		}
		if err != nil {
			s.Log.WarnContext(ctx, "claim due credential", "err", err)
			break
		}
		s.drop(ctx, id)
		n++
	}
	return n
}
