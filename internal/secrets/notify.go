package secrets

import (
	"context"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// ChangeNotifier hears about committed changes to keys, so that envarkd can
// refetch a linked environment within seconds (internal/cli/changefeed). It
// learns which keys changed, never their values.
type ChangeNotifier interface {
	KeysChanged(ctx context.Context, c KeyChanges)
}

// KeyChanges lists the keys one request changed in one environment.
type KeyChanges struct {
	OrgID       uuid.UUID
	ProjectID   uuid.UUID
	Project     string
	Environment string
	Keys        []ChangedKey
	// Deleted is set when the environment itself was deleted.
	Deleted bool
}

// ChangedKey is a key that was created, changed, renamed away or deleted.
type ChangedKey struct {
	SecretID uuid.UUID
	Folder   string
	Key      string
}

// changeLog collects what a request changes, per environment, until it commits.
type changeLog struct {
	byEnv map[uuid.UUID]*KeyChanges
	order []uuid.UUID
}

// touch records that a key of env changed. A renamed or moved key is recorded
// under its old and its new name.
func (sc *scope) touch(env gen.Environment, cur *keyState, next keyState) {
	if sc.changes == nil {
		sc.changes = &changeLog{byEnv: map[uuid.UUID]*KeyChanges{}}
	}
	kc, ok := sc.changes.byEnv[env.ID]
	if !ok {
		kc = &KeyChanges{OrgID: sc.acc.Org.ID, ProjectID: sc.project.ID, Project: sc.project.Name, Environment: env.Name}
		sc.changes.byEnv[env.ID] = kc
		sc.changes.order = append(sc.changes.order, env.ID)
	}
	kc.Keys = append(kc.Keys, ChangedKey{SecretID: next.ID, Folder: next.Folder, Key: next.Key})
	if cur != nil && (cur.Key != next.Key || cur.Folder != next.Folder) {
		kc.Keys = append(kc.Keys, ChangedKey{SecretID: cur.ID, Folder: cur.Folder, Key: cur.Key})
	}
}

// notifyChanges tells the notifier what the committed request changed.
func (s *Service) notifyChanges(ctx context.Context, sc *scope) {
	if s.Changes == nil || sc.changes == nil {
		return
	}
	for _, id := range sc.changes.order {
		s.Changes.KeysChanged(ctx, *sc.changes.byEnv[id])
	}
	sc.changes = nil
}

// notifyDeleted tells the notifier that environments of the project are gone.
func (s *Service) notifyDeleted(ctx context.Context, sc *scope, envs ...string) {
	if s.Changes == nil {
		return
	}
	for _, env := range envs {
		s.Changes.KeysChanged(ctx, KeyChanges{OrgID: sc.acc.Org.ID, ProjectID: sc.project.ID, Project: sc.project.Name, Environment: env, Deleted: true})
	}
}
