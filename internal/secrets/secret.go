package secrets

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/approvals"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// loadSecret resolves a key by id and checks that the caller can list it.
func (s *Service) loadSecret(ctx context.Context, in SecretParams) (*scope, gen.GetSecretRow, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, gen.GetSecretRow{}, err
	}
	notFound := apierr.NotFound("key")
	loc, err := s.DB.ResolveSecretLocation(ctx, in.Secret)
	if db.IsNotFound(err) || (err == nil && loc.OrgID != acc.Org.ID) {
		return nil, gen.GetSecretRow{}, notFound
	}
	if err != nil {
		return nil, gen.GetSecretRow{}, apierr.Internal(err)
	}
	if !acc.Paths.Can(loc.ProjectID, loc.EnvironmentName, loc.FolderPath, loc.Key, policy.ActionList) {
		return nil, gen.GetSecretRow{}, notFound
	}
	proj, err := s.DB.GetProjectByID(ctx, loc.ProjectID)
	if err != nil {
		return nil, gen.GetSecretRow{}, apierr.Internal(err)
	}
	env, err := s.DB.GetEnvironmentByID(ctx, loc.EnvironmentID)
	if err != nil {
		return nil, gen.GetSecretRow{}, apierr.Internal(err)
	}
	row, err := s.DB.GetSecret(ctx, in.Secret)
	if err != nil {
		return nil, gen.GetSecretRow{}, apierr.Internal(err)
	}
	return &scope{acc: acc, project: proj, env: env}, row, nil
}

// Version is one version of a key.
type Version struct {
	Version   int       `json:"version"`
	Op        string    `json:"op" enum:"create,update,delete,rollback"`
	Key       string    `json:"key" doc:"Key name at this version"`
	ValueType string    `json:"value_type" enum:"text,multiline,file"`
	FileName  *string   `json:"file_name"`
	Size      int       `json:"size"`
	RefLabel  *string   `json:"ref_label" doc:"Set when the value at this version was a reference"`
	At        time.Time `json:"at"`
	By        string    `json:"by"`
}

// Referrer is a key that references another key.
type Referrer struct {
	SecretID    string `json:"secret_id" format:"uuid"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Folder      string `json:"folder"`
	Key         string `json:"key"`
}

// SecretDetail is a key with its history and referrers.
type SecretDetail struct {
	Body struct {
		Project     string     `json:"project"`
		Environment string     `json:"environment"`
		Deleted     bool       `json:"deleted"`
		Secret      Secret     `json:"secret"`
		Versions    []Version  `json:"versions"`
		Referrers   []Referrer `json:"referrers"`
	}
}

func (s *Service) getSecret(ctx context.Context, in *SecretParams) (*SecretDetail, error) {
	sc, row, err := s.loadSecret(ctx, *in)
	if err != nil {
		return nil, err
	}
	described, err := s.describeSecrets(ctx, sc, []secretRow{secretRow(row)})
	if err != nil {
		return nil, err
	}
	versions, err := s.DB.ListSecretVersions(ctx, row.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	refs, err := s.DB.ListReferrers(ctx, []uuid.UUID{row.ID})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &SecretDetail{}
	out.Body.Project, out.Body.Environment = sc.project.Name, sc.env.Name
	out.Body.Deleted = row.DeletedAt != nil
	out.Body.Secret = described[0]
	out.Body.Versions = make([]Version, 0, len(versions))
	for _, v := range versions {
		out.Body.Versions = append(out.Body.Versions, Version{
			Version: int(v.Version), Op: v.Op, Key: v.Key, ValueType: v.ValueType, FileName: v.FileName, Size: int(v.Size),
			RefLabel: v.RefLabel, At: v.CreatedAt, By: v.ActorName,
		})
	}
	out.Body.Referrers = make([]Referrer, 0, len(refs))
	for _, r := range refs {
		out.Body.Referrers = append(out.Body.Referrers, Referrer{SecretID: r.ID.String(), Project: r.ProjectName, Environment: r.EnvironmentName, Folder: r.FolderPath, Key: r.Key})
	}
	return out, nil
}

// RevealInput asks for a value.
type RevealInput struct {
	SecretParams
	Body struct {
		Version int    `json:"version,omitempty" doc:"Version to read; omit for the current value"`
		Purpose string `json:"purpose" enum:"show,copy,download" doc:"Recorded in the audit log"`
	}
}

// RevealOutput carries a value.
type RevealOutput struct {
	Body struct {
		Version   int     `json:"version"`
		ValueType string  `json:"value_type" enum:"text,multiline,file"`
		Value     *string `json:"value" doc:"Text value"`
		File      []byte  `json:"file,omitempty" doc:"File content"`
		FileName  *string `json:"file_name"`
		RefLabel  *string `json:"ref_label" doc:"Set when the value was read through a reference"`
	}
}

func (s *Service) reveal(ctx context.Context, in *RevealInput) (*RevealOutput, error) {
	sc, row, err := s.loadSecret(ctx, in.SecretParams)
	if err != nil {
		return nil, err
	}
	if !sc.acc.Paths.UseKey(sc.project.ID, sc.env.Name, row.FolderPath, row.Key, policy.ActionRead) {
		return nil, apierr.Forbidden()
	}
	version := row.Version
	if in.Body.Version > 0 {
		version = int32(in.Body.Version)
	}
	v, err := s.DB.GetSecretVersion(ctx, gen.GetSecretVersionParams{SecretID: row.ID, Version: version})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("version")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if v.Op == "delete" {
		return nil, apierr.Conflict(apierr.CodeConflict, "the key was deleted at this version")
	}
	var val plainValue
	if v.RefLabel != nil {
		val, err = s.readSource(ctx, s.DB.Queries, sc.acc.Org.ID, v.RefSecretID)
	} else {
		val, err = s.decryptVersion(ctx, s.DB.Queries, sc.project.ID, row.ID, version)
	}
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := sc.acc.Claim(ctx, q); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &sc.acc.Org.ID, Action: audit.ActionSecretRead, ResourceType: "secret",
			Resource: resourceName(sc.project.Name, sc.env.Name, row.FolderPath, row.Key),
			Detail:   map[string]any{"version": version, "purpose": in.Body.Purpose},
		})
	})
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		// A value is never returned without its audit record.
		return nil, apierr.Internal(err)
	}
	out := &RevealOutput{}
	out.Body.Version = int(version)
	out.Body.ValueType = val.valueType
	out.Body.FileName = val.fileName
	out.Body.RefLabel = v.RefLabel
	if val.valueType == TypeFile {
		out.Body.File = val.plain
	} else {
		out.Body.Value = ptr(string(val.plain))
	}
	return out, nil
}

// RollbackSecretInput restores one key.
type RollbackSecretInput struct {
	SecretParams
	Body struct {
		Version         int    `json:"version" minimum:"1" doc:"Version to restore"`
		ExpectedVersion int    `json:"expected_version" doc:"Current version the client last saw"`
		Note            string `json:"note,omitempty" maxLength:"500" doc:"Why; shown to approvers of a protected environment"`
	}
}

// RollbackOutput reports the new version, or, in a protected environment,
// the approval request that holds the rollback (202).
type RollbackOutput struct {
	Status int
	Body   struct {
		Version  int                    `json:"version,omitempty"`
		Approval *approvals.ApprovalRef `json:"approval,omitempty"`
	}
}

// secretRollback is what a held key rollback restores.
type secretRollback struct {
	SecretID        uuid.UUID `json:"secret_id"`
	Version         int       `json:"version"`
	ExpectedVersion int       `json:"expected_version"`
}

// rollbackKey restores one key to a version inside q's transaction.
func rollbackKey(ctx context.Context, q *gen.Queries, sc *scope, w *writer, rb secretRollback) (int, error) {
	cur, err := q.GetSecret(ctx, rb.SecretID)
	if db.IsNotFound(err) || (err == nil && (cur.EnvironmentID != sc.env.ID || cur.DeletedAt != nil)) {
		return 0, apierr.Conflict(apierr.CodeStale, "key no longer exists")
	}
	if err != nil {
		return 0, err
	}
	if !sc.acc.Paths.UseKey(sc.project.ID, sc.env.Name, cur.FolderPath, cur.Key, policy.ActionRollback) {
		return 0, apierr.Forbidden()
	}
	if int(cur.Version) != rb.ExpectedVersion {
		return 0, apierr.Conflict(apierr.CodeStale, "key changed since it was loaded")
	}
	target, err := q.GetSecretVersion(ctx, gen.GetSecretVersionParams{SecretID: rb.SecretID, Version: int32(rb.Version)})
	if db.IsNotFound(err) {
		return 0, apierr.NotFound("version")
	}
	if err != nil {
		return 0, err
	}
	if target.Op == "delete" {
		return 0, apierr.Invalid(apierr.Field("body.version", "invalid_version", "cannot restore a deleted state; roll back to an earlier version"))
	}
	curState := stateFromRow(secretRow(cur))
	next, err := restoreState(ctx, q, sc, curState, target)
	if err != nil {
		return 0, err
	}
	if err := w.write("rollback", &curState, next); err != nil {
		return 0, err
	}
	return int(next.Version), nil
}

func (s *Service) rollbackSecret(ctx context.Context, in *RollbackSecretInput) (*RollbackOutput, error) {
	sc, row, err := s.loadSecret(ctx, in.SecretParams)
	if err != nil {
		return nil, err
	}
	if !sc.acc.Paths.Can(sc.project.ID, sc.env.Name, row.FolderPath, row.Key, policy.ActionRollback) {
		return nil, apierr.Forbidden()
	}
	rb := secretRollback{SecretID: row.ID, Version: in.Body.Version, ExpectedVersion: in.Body.ExpectedVersion}
	out := &RollbackOutput{Status: http.StatusOK}
	err = s.DB.Tx(ctx, func(q *gen.Queries, tx pgx.Tx) error {
		if err := q.LockEnvironment(ctx, sc.env.ID.String()); err != nil {
			return err
		}
		if sc.env.Protected {
			items, err := dryRun(ctx, tx, q, sc, "secret_rollback", nil, func(q *gen.Queries, w *writer) error {
				_, err := rollbackKey(ctx, q, sc, w, rb)
				return err
			})
			if err != nil {
				return err
			}
			ref, err := s.submit(ctx, q, sc, approvals.KindSecretRollback, in.Body.Note, items, func(sub *approvals.Submission) {
				sub.Summary = map[string]any{"secret_id": rb.SecretID, "version": rb.Version, "expected_version": rb.ExpectedVersion}
			})
			if err != nil {
				return err
			}
			out.Status, out.Body.Approval = http.StatusAccepted, &ref
			return nil
		}
		w := newWriter(ctx, q, sc, sc.env, "secret_rollback", nil)
		v, err := rollbackKey(ctx, q, sc, w, rb)
		out.Body.Version = v
		return err
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if db.IsUniqueViolation(err, "secrets_live_key") {
		return nil, apierr.Conflict(apierr.CodeKeyExists, "another key now uses this name")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.notifyChanges(ctx, sc)
	return out, nil
}

// restoreState builds the state that brings a key back to version v,
// reviving its folder when that folder was deleted since. Bringing back a
// reference needs the read permission on its source, as writing one does.
func restoreState(ctx context.Context, q *gen.Queries, sc *scope, cur keyState, v gen.SecretVersion) (keyState, error) {
	if v.RefSecretID != nil && (cur.Deleted || cur.RefSecretID == nil || *cur.RefSecretID != *v.RefSecretID) {
		if err := checkRefReadable(ctx, q, sc, *v.RefSecretID); err != nil {
			return cur, err
		}
	}
	next := cur
	next.Deleted = false
	next.Key, next.ValueType, next.FileName, next.Size = v.Key, v.ValueType, v.FileName, v.Size
	next.RefSecretID, next.RefLabel = v.RefSecretID, v.RefLabel
	next.Ciphertext, next.DataKey = v.Ciphertext, v.DataKey
	if cur.Deleted {
		// Revive the folder and its parents.
		for _, p := range ancestry(cur.Folder) {
			id, err := q.EnsureFolder(ctx, gen.EnsureFolderParams{ID: uuid.NewV7(), EnvironmentID: sc.env.ID, Path: p})
			if err != nil {
				return next, err
			}
			if p == cur.Folder {
				next.FolderID = id
			}
		}
	}
	return next, nil
}

// checkRefReadable fails with ref_not_readable unless the caller may keep
// reading the source of a reference, as resolveRef requires. A source that
// no longer exists at all reveals nothing and is let through.
func checkRefReadable(ctx context.Context, q *gen.Queries, sc *scope, source uuid.UUID) error {
	loc, err := q.ResolveSecretLocation(ctx, source)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if loc.OrgID != sc.acc.Org.ID ||
		!sc.acc.Paths.CanLasting(loc.ProjectID, loc.EnvironmentName, loc.FolderPath, loc.Key, policy.ActionRead) {
		return apierr.Conflict(apierr.CodeRefNotReadable, "no read permission on the source key of a reference the rollback restores")
	}
	return nil
}

// ancestry returns "/", then each parent down to path itself.
func ancestry(path string) []string {
	out := []string{"/"}
	if path == "/" {
		return out
	}
	for i := 1; i < len(path); i++ {
		if path[i] == '/' {
			out = append(out, path[:i])
		}
	}
	return append(out, path)
}
