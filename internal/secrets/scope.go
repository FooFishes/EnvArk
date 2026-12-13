package secrets

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// ScopeValue is the current value of one key, references resolved.
type ScopeValue struct {
	SecretID  uuid.UUID
	Folder    string
	Key       string
	ValueType string
	Plain     []byte
	FileName  string
	// Problem is set instead of Plain when the value cannot be read, e.g.
	// ref_invalid for a reference whose source was deleted.
	Problem string
}

// ScopeValues reads every live key of an environment under folder (with its
// subfolders) as the server itself, for pushing to external platforms. No
// path policy applies and nothing is audited here: the caller records what
// it pushes.
func (s *Service) ScopeValues(ctx context.Context, projectID, envID uuid.UUID, folder string) ([]ScopeValue, error) {
	project, err := s.DB.GetProjectByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	pk, err := s.projectKey(project)
	if err != nil {
		return nil, err
	}
	var rows []secretRow
	if folder == "/" {
		keys, err := s.DB.ListLiveSecrets(ctx, envID)
		if err != nil {
			return nil, err
		}
		for _, k := range keys {
			rows = append(rows, secretRow(k))
		}
	} else {
		keys, err := s.DB.ListLiveSecretsUnder(ctx, gen.ListLiveSecretsUnderParams{EnvironmentID: envID, Path: folder})
		if err != nil {
			return nil, err
		}
		for _, k := range keys {
			rows = append(rows, secretRow(k))
		}
	}
	out := make([]ScopeValue, 0, len(rows))
	for _, r := range rows {
		var val plainValue
		var err error
		if r.RefLabel != nil {
			val, err = s.readSource(ctx, s.DB.Queries, project.OrgID, r.RefSecretID)
		} else {
			val, err = decryptWith(ctx, s.DB.Queries, pk, r.ID, r.Version)
		}
		v := ScopeValue{SecretID: r.ID, Folder: r.FolderPath, Key: r.Key}
		var prob *apierr.Problem
		switch {
		case errors.As(err, &prob):
			v.Problem = prob.Code
		case err != nil:
			return nil, err
		default:
			v.ValueType, v.Plain = val.valueType, val.plain
			if val.fileName != nil {
				v.FileName = *val.fileName
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// Notifiers tells several notifiers about every change, in order.
type Notifiers []ChangeNotifier

// KeysChanged implements ChangeNotifier.
func (n Notifiers) KeysChanged(ctx context.Context, c KeyChanges) {
	for _, x := range n {
		x.KeysChanged(ctx, c)
	}
}

// refuseBoundTargets refuses deleting a project, or one environment of it,
// while sync targets are bound there: the targets are deleted first, which
// is where the member decides what happens to the keys already pushed.
func (s *Service) refuseBoundTargets(ctx context.Context, project uuid.UUID, env *string) error {
	names, err := s.DB.ListSyncTargetNamesInScope(ctx, gen.ListSyncTargetNamesInScopeParams{ProjectID: project, Environment: env})
	if err != nil {
		return apierr.Internal(err)
	}
	if len(names) == 0 {
		return nil
	}
	return apierr.Conflict(apierr.CodeSyncTargetsBound, "sync targets are bound here: "+strings.Join(names, ", "))
}

// refuseDatabases refuses deleting a project with database connections: the
// connections are deleted first, which is where temporary accounts still in
// the database and rotations are dealt with.
func (s *Service) refuseDatabases(ctx context.Context, project uuid.UUID) error {
	names, err := s.DB.ListDatabaseNamesInProject(ctx, project)
	if err != nil {
		return apierr.Internal(err)
	}
	if len(names) == 0 {
		return nil
	}
	return apierr.Conflict(apierr.CodeDatabasesBound, "database connections: "+strings.Join(names, ", "))
}

// refuseRotations refuses deleting an environment with keys under automatic rotation.
func (s *Service) refuseRotations(ctx context.Context, env uuid.UUID) error {
	keys, err := s.DB.ListRotatedKeysInEnvironment(ctx, env)
	if err != nil {
		return apierr.Internal(err)
	}
	if len(keys) == 0 {
		return nil
	}
	names := make([]string, 0, len(keys))
	for _, k := range keys {
		names = append(names, strings.TrimSuffix(k.Folder, "/")+"/"+k.Key)
	}
	return apierr.Conflict(apierr.CodeRotationsBound, "keys under automatic rotation: "+strings.Join(names, ", "))
}
