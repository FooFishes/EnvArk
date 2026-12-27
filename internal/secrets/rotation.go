package secrets

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// KindRotation is the changeset kind of values written by automatic rotation.
const KindRotation = "rotation"

// RotationActor is the name history shows for versions automatic rotation wrote.
const RotationActor = "Automatic rotation"

// Error codes of keys automatic rotation cannot use.
const (
	CodeKeyNotFound    = "key_not_found"
	CodeKeyNotText     = "key_not_text"
	CodeKeyIsReference = "key_is_reference"
)

// KeyAt is a live key found by its location.
type KeyAt struct {
	SecretID    uuid.UUID
	Environment string
	Folder      string
	Key         string
}

// FindRotationKey finds the live key at env, folder and key in the project,
// and checks automatic rotation can own it: a single-line value of its own.
func (s *Service) FindRotationKey(ctx context.Context, project uuid.UUID, env, folder, key string) (KeyAt, error) {
	notFound := apierr.New(http.StatusNotFound, CodeKeyNotFound, "key not found")
	e, err := s.DB.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: project, Name: env})
	if db.IsNotFound(err) {
		return KeyAt{}, notFound
	}
	if err != nil {
		return KeyAt{}, err
	}
	r, err := s.DB.GetLiveSecretAt(ctx, gen.GetLiveSecretAtParams{EnvironmentID: e.ID, Folder: folder, Key: key})
	if db.IsNotFound(err) {
		return KeyAt{}, notFound
	}
	if err != nil {
		return KeyAt{}, err
	}
	if r.RefLabel != nil {
		return KeyAt{}, apierr.Conflict(CodeKeyIsReference, "the key references another key")
	}
	if r.ValueType != "text" {
		return KeyAt{}, apierr.Conflict(CodeKeyNotText, "only single-line keys can be rotated")
	}
	return KeyAt{SecretID: r.ID, Environment: e.Name, Folder: r.FolderPath, Key: r.Key}, nil
}

// WriteRotated stores value as the next version of a key, as automatic
// rotation: the change bypasses approval protection, history shows it as
// 自动轮换, and linked envarkd and sync targets hear about it as usual.
// The key must still be a live single-line key of its own.
func (s *Service) WriteRotated(ctx context.Context, secretID uuid.UUID, value []byte) error {
	var sc *scope
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		loc, err := q.ResolveSecretLocation(ctx, secretID)
		if err != nil {
			return err
		}
		if err := q.LockEnvironment(ctx, loc.EnvironmentID.String()); err != nil {
			return err
		}
		row, err := q.GetSecret(ctx, secretID)
		if err != nil {
			return err
		}
		if row.DeletedAt != nil {
			return apierr.New(http.StatusNotFound, CodeKeyNotFound, "key not found")
		}
		if row.RefLabel != nil || row.ValueType != "text" {
			return apierr.Conflict(CodeKeyNotText, "the key no longer holds a single-line value")
		}
		org, err := q.GetOrgByID(ctx, loc.OrgID)
		if err != nil {
			return err
		}
		project, err := q.GetProjectByID(ctx, loc.ProjectID)
		if err != nil {
			return err
		}
		env, err := q.GetEnvironmentByID(ctx, loc.EnvironmentID)
		if err != nil {
			return err
		}
		pk, err := s.projectKey(project)
		if err != nil {
			return err
		}
		sc = &scope{acc: &policy.Access{Org: org, Principal: &auth.Principal{}}, project: project, env: env}
		w := &writer{ctx: ctx, q: q, sc: sc, env: env, kind: KindRotation, now: time.Now(), actorName: RotationActor, actorType: "system", auditEach: true}
		cur := stateFromRow(secretRow(row))
		next := cur
		next.FileName, next.RefSecretID, next.RefLabel = nil, nil, nil
		next.Size = int32(len(value))
		next.Ciphertext, next.DataKey = encryptValue(pk, cur.ID, value)
		return w.write("update", &cur, next)
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return prob
	}
	if err != nil {
		return err
	}
	s.notifyChanges(context.WithoutCancel(ctx), sc)
	return nil
}
