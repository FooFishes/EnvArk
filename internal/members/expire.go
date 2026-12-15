package members

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// ExpireEvery is how often expired temporary grants are taken back. They
// stop applying at their expiry either way; this removes them and records it.
const ExpireEvery = 30 * time.Second

// Expirer takes back temporary grants (临时授权) past their expiry.
type Expirer struct {
	DB  *db.DB
	Log *slog.Logger
}

// Run sweeps until ctx ends.
func (e *Expirer) Run(ctx context.Context) {
	t := time.NewTicker(ExpireEvery)
	defer t.Stop()
	for {
		if err := e.Sweep(ctx); err != nil && ctx.Err() == nil {
			e.Log.Warn("take back expired grants", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sweep deletes the expired grants and records each in the audit log of
// its organization.
func (e *Expirer) Sweep(ctx context.Context) error {
	return e.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		rows, err := q.DeleteExpiredPathPolicies(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err := audit.Record(ctx, q, audit.Event{
				OrgID: &r.OrgID, Action: audit.ActionPolicyExpire, ResourceType: "project", Resource: r.ProjectName,
				Detail: map[string]any{"subject_type": r.SubjectType, "subject": r.SubjectName, "scope": r.Scope, "actions": r.Actions, "expires_at": r.ExpiresAt},
			}); err != nil {
				return err
			}
		}
		return nil
	})
}
