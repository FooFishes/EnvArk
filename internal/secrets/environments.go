package secrets

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// CreateEnvironmentInput creates an environment.
type CreateEnvironmentInput struct {
	ProjectParams
	Body struct {
		NewEnvironment
		CopyFrom string `json:"copy_from,omitempty" doc:"Copy folders and key names (with empty values) from this environment"`
	}
}

// EnvironmentOutput returns one environment summary.
type EnvironmentOutput struct {
	Body EnvironmentSummary
}

func (s *Service) createEnvironment(ctx context.Context, in *CreateEnvironmentInput) (*EnvironmentOutput, error) {
	sc, err := s.loadProject(ctx, in.ProjectParams)
	if err != nil {
		return nil, err
	}
	if !canManageEnvironments(sc.acc, sc.project.ID) {
		return nil, apierr.Forbidden()
	}
	name := strings.TrimSpace(in.Body.Name)
	if !policy.ValidName(name) {
		return nil, apierr.Invalid(apierr.Field("body.name", "invalid_name", "lowercase letters, digits and hyphens"))
	}
	var source *gen.Environment
	if in.Body.CopyFrom != "" {
		src, err := s.DB.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: sc.project.ID, Name: in.Body.CopyFrom})
		if db.IsNotFound(err) {
			return nil, apierr.Invalid(apierr.Field("body.copy_from", apierr.CodeNotFound, "environment not found"))
		}
		if err != nil {
			return nil, apierr.Internal(err)
		}
		source = &src
	}
	pk, err := s.projectKey(sc.project)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		pos, err := q.NextEnvironmentPosition(ctx, sc.project.ID)
		if err != nil {
			return err
		}
		if err := createEnvironmentRows(ctx, q, sc.project.ID, NewEnvironment{Name: name, Color: in.Body.Color}, pos); err != nil {
			return err
		}
		if err := audit.Record(ctx, q, audit.Event{OrgID: &sc.acc.Org.ID, Action: audit.ActionEnvCreate, ResourceType: "environment", Resource: sc.project.Name + "/" + name}); err != nil {
			return err
		}
		if source == nil {
			return nil
		}
		env, err := q.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: sc.project.ID, Name: name})
		if err != nil {
			return err
		}
		return copyStructure(ctx, q, sc, *source, env, pk)
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "environment name taken", apierr.Field("body.name", apierr.CodeNameTaken, "environment name taken"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	env, err := s.DB.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: sc.project.ID, Name: name})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &EnvironmentOutput{Body: EnvironmentSummary{Name: env.Name, Color: env.Color, Protected: env.Protected}}
	return out, nil
}

// copyStructure copies the folders and key names of src into dst with empty values.
func copyStructure(ctx context.Context, q *gen.Queries, sc *scope, src, dst gen.Environment, pk [32]byte) error {
	folders, err := q.ListFolders(ctx, src.ID)
	if err != nil {
		return err
	}
	ids := map[string]uuid.UUID{}
	for _, f := range folders {
		id, err := q.EnsureFolder(ctx, gen.EnsureFolderParams{ID: uuid.NewV7(), EnvironmentID: dst.ID, Path: f.Path})
		if err != nil {
			return err
		}
		ids[f.Path] = id
	}
	keys, err := q.ListLiveSecrets(ctx, src.ID)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	w := newWriter(ctx, q, sc, dst, "edit", nil)
	for _, k := range keys {
		st := keyState{
			ID: uuid.NewV7(), FolderID: ids[k.FolderPath], Folder: k.FolderPath, Key: k.Key, ValueType: TypeText,
		}
		st.Ciphertext, st.DataKey = encryptValue(pk, st.ID, nil)
		if err := w.write("create", nil, st); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) deleteEnvironment(ctx context.Context, in *EnvParams) (*struct{}, error) {
	sc, err := s.loadEnv(ctx, *in)
	if err != nil {
		return nil, err
	}
	if !canManageEnvironments(sc.acc, sc.project.ID) {
		return nil, apierr.Forbidden()
	}
	if sc.env.Protected {
		return nil, apierr.Conflict(CodeProtected, "turn approval protection off before deleting the environment")
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	if err := s.refuseBoundTargets(ctx, sc.project.ID, &sc.env.Name); err != nil {
		return nil, err
	}
	if err := s.refuseRotations(ctx, sc.env.ID); err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeleteEnvironment(ctx, sc.env.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &sc.acc.Org.ID, Action: audit.ActionEnvDelete, ResourceType: "environment", Resource: sc.project.Name + "/" + sc.env.Name})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.notifyDeleted(ctx, sc, sc.env.Name)
	return nil, nil
}

// Folder is one folder of an environment.
type Folder struct {
	Path     string    `json:"path"`
	KeyCount int       `json:"key_count"`
	Can      FolderCan `json:"can"`
}

// FolderCan lists what the caller may do in a folder.
type FolderCan struct {
	Write  bool `json:"write" doc:"Add keys and subfolders"`
	Delete bool `json:"delete" doc:"Delete the folder with everything in it"`
}

// Secret is a key without its value.
type Secret struct {
	ID            string     `json:"id" format:"uuid"`
	Folder        string     `json:"folder"`
	Key           string     `json:"key"`
	Version       int        `json:"version"`
	ValueType     string     `json:"value_type" enum:"text,multiline,file"`
	FileName      *string    `json:"file_name"`
	Size          int        `json:"size" doc:"Size of the value in bytes"`
	Updated       Stamp      `json:"updated"`
	Ref           *Reference `json:"ref,omitempty" doc:"Set when the value is a reference to another key"`
	ReferrerCount int        `json:"referrer_count" doc:"Live keys that reference this key"`
	// PendingRequest is the approval request holding a change to this key.
	PendingRequest *int `json:"pending_request,omitempty" doc:"Number of the approval request holding a change to this key"`
	// Rotated keys are owned by automatic rotation: they cannot be changed,
	// rolled back or deleted until it is turned off.
	Rotated bool      `json:"rotated,omitempty" doc:"Automatic rotation owns the value"`
	Can     SecretCan `json:"can"`
}

// Reference describes the source of a referenced value.
type Reference struct {
	Label       string  `json:"label" doc:"Text form, project.environment.KEY"`
	SecretID    *string `json:"secret_id" format:"uuid"`
	Project     string  `json:"project"`
	Environment string  `json:"environment"`
	Folder      string  `json:"folder"`
	Key         string  `json:"key"`
	Broken      bool    `json:"broken" doc:"The source key was deleted"`
}

// SecretCan lists what the caller may do with a key.
type SecretCan struct {
	Read     bool `json:"read"`
	Write    bool `json:"write"`
	Delete   bool `json:"delete"`
	Rollback bool `json:"rollback"`
}

// EnvironmentCan lists environment-wide permissions.
type EnvironmentCan struct {
	Rollback bool `json:"rollback" doc:"Roll the whole environment back to a point in time"`
	Delete   bool `json:"delete"`
}

// EnvironmentView is an environment with its folders and keys.
type EnvironmentView struct {
	Body struct {
		Environment EnvironmentSummary `json:"environment"`
		Folders     []Folder           `json:"folders"`
		Secrets     []Secret           `json:"secrets"`
		Can         EnvironmentCan     `json:"can"`
		FileLimit   int                `json:"file_size_limit" doc:"Largest file value accepted, in bytes"`
	}
}

func (s *Service) getEnvironment(ctx context.Context, in *EnvParams) (*EnvironmentView, error) {
	sc, err := s.loadEnv(ctx, *in)
	if err != nil {
		return nil, err
	}
	folders, err := s.DB.ListFolders(ctx, sc.env.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	keys, err := s.DB.ListLiveSecrets(ctx, sc.env.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	paths, proj, env := sc.acc.Paths, sc.project.ID, sc.env.Name
	out := &EnvironmentView{}
	if out.Body.FileLimit, err = fileSizeLimit(ctx, s.DB.Queries, sc.acc.Org); err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.Can = EnvironmentCan{
		Rollback: paths.CanEnvironment(proj, env, policy.ActionRollback),
		Delete:   canManageEnvironments(sc.acc, proj),
	}
	visible := make([]gen.ListLiveSecretsRow, 0, len(keys))
	inFolder := map[string]int{}
	for _, k := range keys {
		if paths.Can(proj, env, k.FolderPath, k.Key, policy.ActionList) {
			visible = append(visible, k)
			inFolder[k.FolderPath]++
		}
	}
	count := len(visible)
	out.Body.Folders = []Folder{}
	for _, f := range folders {
		if !paths.SeesFolder(proj, env, f.Path) {
			continue
		}
		// Only the keys the caller may list are counted.
		out.Body.Folders = append(out.Body.Folders, Folder{
			Path: f.Path, KeyCount: inFolder[f.Path],
			Can: FolderCan{Write: paths.CanFolder(proj, env, f.Path, policy.ActionWrite), Delete: f.Path != "/" && paths.CanFolder(proj, env, f.Path, policy.ActionDelete)},
		})
	}
	out.Body.Environment = EnvironmentSummary{Name: sc.env.Name, Color: sc.env.Color, Protected: sc.env.Protected, KeyCount: count}
	rows := make([]secretRow, len(visible))
	for i, k := range visible {
		rows[i] = secretRow(k)
	}
	out.Body.Secrets, err = s.describeSecrets(ctx, sc, rows)
	if err != nil {
		return nil, err
	}
	pending, err := s.pendingRequests(ctx, sc.env.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	for i := range out.Body.Secrets {
		if n, ok := pending[out.Body.Secrets[i].ID]; ok {
			out.Body.Secrets[i].PendingRequest = &n
		}
	}
	return out, nil
}

// secretRow is a key with its folder path, as several queries return it.
type secretRow struct {
	ID            uuid.UUID
	EnvironmentID uuid.UUID
	FolderID      uuid.UUID
	Key           string
	Version       int32
	ValueType     string
	RefSecretID   *uuid.UUID
	RefLabel      *string
	FileName      *string
	Size          int32
	DeletedAt     *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
	UpdatedBy     *uuid.UUID
	UpdatedByName string
	FolderPath    string
}

// describeSecrets turns rows into API values with references and permissions resolved.
func (s *Service) describeSecrets(ctx context.Context, sc *scope, rows []secretRow) ([]Secret, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	var refIDs []uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.ID)
		if r.RefSecretID != nil {
			refIDs = append(refIDs, *r.RefSecretID)
		}
	}
	counts := map[uuid.UUID]int{}
	if len(ids) > 0 {
		rc, err := s.DB.CountReferrers(ctx, ids)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		for _, c := range rc {
			counts[c.SourceID] = int(c.Referrers)
		}
	}
	rotated := map[uuid.UUID]bool{}
	if len(ids) > 0 {
		rs, err := s.DB.RotatedSecretIDs(ctx, ids)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		for _, id := range rs {
			rotated[id] = true
		}
	}
	sources := map[uuid.UUID]gen.ResolveSecretLocationsRow{}
	if len(refIDs) > 0 {
		locs, err := s.DB.ResolveSecretLocations(ctx, refIDs)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		for _, l := range locs {
			sources[l.ID] = l
		}
	}
	paths, proj, env := sc.acc.Paths, sc.project.ID, sc.env.Name
	out := make([]Secret, 0, len(rows))
	for _, r := range rows {
		// Automatic rotation alone changes a rotated key.
		free := !rotated[r.ID]
		sec := Secret{
			ID: r.ID.String(), Folder: r.FolderPath, Key: r.Key, Version: int(r.Version), ValueType: r.ValueType,
			FileName: r.FileName, Size: int(r.Size), Updated: Stamp{At: r.UpdatedAt, By: r.UpdatedByName},
			ReferrerCount: counts[r.ID], Rotated: rotated[r.ID],
			Can: SecretCan{
				Read:     paths.Can(proj, env, r.FolderPath, r.Key, policy.ActionRead),
				Write:    free && paths.Can(proj, env, r.FolderPath, r.Key, policy.ActionWrite),
				Delete:   free && paths.Can(proj, env, r.FolderPath, r.Key, policy.ActionDelete),
				Rollback: free && paths.Can(proj, env, r.FolderPath, r.Key, policy.ActionRollback),
			},
		}
		if r.RefLabel != nil {
			sec.Ref = describeRef(*r.RefLabel, r.RefSecretID, sources)
		}
		out = append(out, sec)
	}
	return out, nil
}

func describeRef(label string, id *uuid.UUID, sources map[uuid.UUID]gen.ResolveSecretLocationsRow) *Reference {
	ref := &Reference{Label: label, Broken: true}
	if parts := strings.SplitN(label, ".", 3); len(parts) == 3 {
		ref.Project, ref.Environment, ref.Key = parts[0], parts[1], parts[2]
	}
	if id == nil {
		return ref
	}
	ref.SecretID = ptr(id.String())
	if src, ok := sources[*id]; ok {
		ref.Project, ref.Environment, ref.Folder, ref.Key = src.ProjectName, src.EnvironmentName, src.FolderPath, src.Key
		ref.Broken = src.DeletedAt != nil
	}
	return ref
}

// CreateFolderInput creates a folder under an existing parent.
type CreateFolderInput struct {
	EnvParams
	Body struct {
		Parent string `json:"parent" doc:"Existing folder, / for the top level"`
		Name   string `json:"name" minLength:"1" maxLength:"63"`
	}
}

// FolderOutput returns one folder.
type FolderOutput struct {
	Body Folder
}

func (s *Service) createFolder(ctx context.Context, in *CreateFolderInput) (*FolderOutput, error) {
	sc, err := s.loadEnv(ctx, in.EnvParams)
	if err != nil {
		return nil, err
	}
	parent := in.Body.Parent
	if !policy.ValidFolderPath(parent) {
		return nil, apierr.Invalid(apierr.Field("body.parent", "invalid_path", "invalid folder path"))
	}
	if !policy.ValidName(in.Body.Name) {
		return nil, apierr.Invalid(apierr.Field("body.name", "invalid_name", "lowercase letters, digits and hyphens"))
	}
	if !sc.acc.Paths.CanFolder(sc.project.ID, sc.env.Name, parent, policy.ActionWrite) {
		return nil, apierr.Forbidden()
	}
	path := strings.TrimSuffix(parent, "/") + "/" + in.Body.Name
	if _, err := s.DB.GetFolder(ctx, gen.GetFolderParams{EnvironmentID: sc.env.ID, Path: parent}); err != nil {
		if db.IsNotFound(err) {
			return nil, apierr.Invalid(apierr.Field("body.parent", apierr.CodeFolderNotFound, "parent folder not found"))
		}
		return nil, apierr.Internal(err)
	}
	if _, err := s.DB.GetFolder(ctx, gen.GetFolderParams{EnvironmentID: sc.env.ID, Path: path}); err == nil {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "folder exists", apierr.Field("body.name", apierr.CodeNameTaken, "folder exists"))
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if _, err := q.EnsureFolder(ctx, gen.EnsureFolderParams{ID: uuid.NewV7(), EnvironmentID: sc.env.ID, Path: path}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &sc.acc.Org.ID, Action: audit.ActionFolderCreate, ResourceType: "folder", Resource: sc.project.Name + "/" + sc.env.Name + ":" + path})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &FolderOutput{Body: Folder{Path: path, Can: FolderCan{
		Write:  sc.acc.Paths.CanFolder(sc.project.ID, sc.env.Name, path, policy.ActionWrite),
		Delete: sc.acc.Paths.CanFolder(sc.project.ID, sc.env.Name, path, policy.ActionDelete),
	}}}, nil
}

// DeleteFolderInput deletes a folder.
type DeleteFolderInput struct {
	EnvParams
	Path string `query:"path" required:"true" doc:"Folder to delete"`
}

// DeleteFolderOutput reports what was deleted.
type DeleteFolderOutput struct {
	Body struct {
		DeletedKeys int `json:"deleted_keys"`
	}
}

func (s *Service) deleteFolder(ctx context.Context, in *DeleteFolderInput) (*DeleteFolderOutput, error) {
	sc, err := s.loadEnv(ctx, in.EnvParams)
	if err != nil {
		return nil, err
	}
	if in.Path == "/" || !policy.ValidFolderPath(in.Path) {
		return nil, apierr.Invalid(apierr.Field("query.path", "invalid_path", "the top-level folder cannot be deleted"))
	}
	if !sc.acc.Paths.CanFolder(sc.project.ID, sc.env.Name, in.Path, policy.ActionDelete) {
		return nil, apierr.Forbidden()
	}
	if _, err := s.DB.GetFolder(ctx, gen.GetFolderParams{EnvironmentID: sc.env.ID, Path: in.Path}); err != nil {
		if db.IsNotFound(err) {
			return nil, apierr.NotFound("folder")
		}
		return nil, apierr.Internal(err)
	}
	out := &DeleteFolderOutput{}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		keys, err := q.ListLiveSecretsUnder(ctx, gen.ListLiveSecretsUnderParams{EnvironmentID: sc.env.ID, Path: in.Path})
		if err != nil {
			return err
		}
		// Keys of a protected environment are deleted through approval only.
		if sc.env.Protected && len(keys) > 0 {
			return apierr.Conflict(CodeProtected, "delete the keys of the folder through an approval request first")
		}
		if len(keys) > 0 {
			w := newWriter(ctx, q, sc, sc.env, "edit", nil)
			for _, k := range keys {
				cur := stateFromRow(secretRow(k))
				next := cur
				next.Deleted = true
				if err := w.write("delete", &cur, next); err != nil {
					return err
				}
			}
		}
		out.Body.DeletedKeys = len(keys)
		if err := q.SoftDeleteFolderTree(ctx, gen.SoftDeleteFolderTreeParams{EnvironmentID: sc.env.ID, Path: in.Path}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &sc.acc.Org.ID, Action: audit.ActionFolderDelete, ResourceType: "folder",
			Resource: sc.project.Name + "/" + sc.env.Name + ":" + in.Path, Detail: map[string]any{"deleted_keys": len(keys)},
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.notifyChanges(ctx, sc)
	return out, nil
}
