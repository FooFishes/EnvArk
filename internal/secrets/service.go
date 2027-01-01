// Package secrets serves projects, environments, folders and keys: listing,
// batch changes, versions, history, rollback and cross-project references.
package secrets

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// MaxTextSize caps single-line and multi-line values.
const MaxTextSize = 1 << 20

// Value types.
const (
	TypeText      = "text"
	TypeMultiline = "multiline"
	TypeFile      = "file"
)

// Environment colors offered when creating an environment.
var Colors = []string{"celadon", "mist", "gamboge", "clay", "graphite", "indigo"}

// refPattern matches a value that is a reference: ${project.env.KEY}.
var refPattern = regexp.MustCompile(`^\$\{([a-z0-9][a-z0-9-]*)\.([a-z0-9][a-z0-9-]*)\.([A-Za-z_][A-Za-z0-9_]*)\}$`)

// Service implements the endpoints.
type Service struct {
	DB     *db.DB
	Keys   *seal.Keyring
	Access *policy.Loader
	Log    *slog.Logger
	// Redis holds one-time share links; without it sharing fails.
	Redis *redis.Client
	// Changes, when set, hears about every committed change to keys.
	Changes ChangeNotifier
}

// Register adds every operation of the package to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		if len(op.Tags) == 0 {
			op.Tags = []string{"secrets"}
		}
		return op
	}
	// Reading operations machine identities may call as well, within their path policies.
	machines := func(op huma.Operation) huma.Operation {
		op = reg(op)
		op.Security = httpapi.SessionOrMachineAuth
		return op
	}
	p := "/orgs/{org}/projects"
	e := p + "/{project}/environments/{env}"

	huma.Register(api.V1, machines(huma.Operation{OperationID: "listProjects", Method: http.MethodGet, Path: p, Summary: "List projects", Tags: []string{"projects"}}), s.listProjects)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createProject", Method: http.MethodPost, Path: p, Summary: "Create a project", Tags: []string{"projects"}, DefaultStatus: http.StatusCreated}), s.createProject)
	huma.Register(api.V1, machines(huma.Operation{OperationID: "getProject", Method: http.MethodGet, Path: p + "/{project}", Summary: "Get a project and its environments", Tags: []string{"projects"}}), s.getProject)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateProject", Method: http.MethodPatch, Path: p + "/{project}", Summary: "Update a project", Tags: []string{"projects"}}), s.updateProject)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteProject", Method: http.MethodDelete, Path: p + "/{project}", Summary: "Delete a project", Tags: []string{"projects"}, DefaultStatus: http.StatusNoContent}), s.deleteProject)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "compareEnvironments", Method: http.MethodGet, Path: p + "/{project}/compare", Summary: "Key names of every environment side by side", Tags: []string{"projects"}}), s.compare)

	huma.Register(api.V1, reg(huma.Operation{OperationID: "createEnvironment", Method: http.MethodPost, Path: p + "/{project}/environments", Summary: "Create an environment", Tags: []string{"environments"}, DefaultStatus: http.StatusCreated}), s.createEnvironment)
	huma.Register(api.V1, machines(huma.Operation{OperationID: "getEnvironment", Method: http.MethodGet, Path: e, Summary: "Folders and keys of an environment, without values", Tags: []string{"environments"}}), s.getEnvironment)
	huma.Register(api.V1, machines(huma.Operation{
		OperationID: "readEnvironmentValues", Method: http.MethodPost, Path: e + "/values", Summary: "Values of every readable key of an environment or folder", Tags: []string{"environments"},
		Description: "For envark run and envarkd. Keys the caller may list but not read come back under unreadable. Every value returned is recorded in the audit log.",
	}), s.readValues)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteEnvironment", Method: http.MethodDelete, Path: e, Summary: "Delete an environment", Tags: []string{"environments"}, DefaultStatus: http.StatusNoContent}), s.deleteEnvironment)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createFolder", Method: http.MethodPost, Path: e + "/folders", Summary: "Create a folder", Tags: []string{"environments"}, DefaultStatus: http.StatusCreated}), s.createFolder)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteFolder", Method: http.MethodDelete, Path: e + "/folders", Summary: "Delete a folder, its subfolders and keys", Tags: []string{"environments"}}), s.deleteFolder)
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "applyChanges", Method: http.MethodPost, Path: e + "/changes", Summary: "Apply a batch of key changes atomically",
		Description:  "A file larger than the organization's file size limit is refused with file_too_large, naming the limit; so is a request too large to hold any file the limit allows.",
		MaxBodyBytes: MaxChangesBody, Middlewares: huma.Middlewares{s.changesBodyLimit(api)},
	}), s.applyChanges)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getEnvironmentHistory", Method: http.MethodGet, Path: e + "/history", Summary: "Changes made to an environment, newest first", Tags: []string{"history"}}), s.history)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "previewEnvironmentRollback", Method: http.MethodGet, Path: e + "/rollback", Summary: "Keys that rolling back to a point in time would change", Tags: []string{"history"}}), s.previewRollback)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "rollbackEnvironment", Method: http.MethodPost, Path: e + "/rollback", Summary: "Restore an environment to a point in time", Tags: []string{"history"}}), s.rollbackEnvironment)

	k := "/orgs/{org}/secrets/{secret}"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getSecret", Method: http.MethodGet, Path: k, Summary: "Get a key, its versions and the keys that reference it"}), s.getSecret)
	huma.Register(api.V1, machines(huma.Operation{OperationID: "revealSecret", Method: http.MethodPost, Path: k + "/reveal", Summary: "Read the value of a key or of one of its versions"}), s.reveal)
	registerShare(api, s)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "rollbackSecret", Method: http.MethodPost, Path: k + "/rollback", Summary: "Restore a key to an earlier version", Tags: []string{"history"}}), s.rollbackSecret)
}

// Path parameters.

type OrgParam struct {
	Org string `path:"org" doc:"Organization slug"`
}

type ProjectParams struct {
	OrgParam
	Project string `path:"project" doc:"Project name"`
}

type EnvParams struct {
	ProjectParams
	Env string `path:"env" doc:"Environment name"`
}

type SecretParams struct {
	OrgParam
	Secret uuid.UUID `path:"secret" doc:"Key id"`
}

// scope is a resolved project, optionally with an environment.
type scope struct {
	acc     *policy.Access
	project gen.Project
	env     gen.Environment
	// changes collects the keys the request changes, for Service.Changes.
	changes *changeLog
}

func (s *Service) loadProject(ctx context.Context, in ProjectParams) (*scope, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	proj, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: in.Project})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("project")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !canSeeProject(acc, proj.ID) {
		return nil, apierr.NotFound("project")
	}
	return &scope{acc: acc, project: proj}, nil
}

func (s *Service) loadEnv(ctx context.Context, in EnvParams) (*scope, error) {
	sc, err := s.loadProject(ctx, in.ProjectParams)
	if err != nil {
		return nil, err
	}
	env, err := s.DB.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: sc.project.ID, Name: in.Env})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("environment")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !canSeeEnv(sc.acc, sc.project.ID, env.Name) {
		return nil, apierr.NotFound("environment")
	}
	sc.env = env
	return sc, nil
}

// Visibility. Settings access to projects shows every project and environment
// by name; keys are always governed by path policies.

// canManageProjects also answers for one project's environments, which an
// agent may create where canManageEnvironments allows.
func canManageProjects(acc *policy.Access) bool {
	return acc.Settings.Can("secrets.projects", policy.Edit)
}

// kmsItem is KMS › 签名密钥, which shows and manages the KMS keys of every project.
const kmsItem = "kms.signing_keys"

func canCreateKMSKey(acc *policy.Access, project uuid.UUID) bool {
	return acc.Principal.Machine == nil && (acc.Settings.Can(kmsItem, policy.Edit) || acc.Paths.CanKMSAll(project, policy.ActionManage))
}

func seesKMS(acc *policy.Access, project uuid.UUID) bool {
	return acc.Settings.Can(kmsItem, policy.View) || acc.Paths.SeesKMS(project) || canCreateKMSKey(acc, project)
}

// certItem is 证书 › 证书托管, which shows and manages the certificates of every project.
const certItem = "certificates.hosted"

// canUploadCert reports whether the caller may upload certificates to the
// project. Machine identities may, so a renewal job can replace a certificate.
func canUploadCert(acc *policy.Access, project uuid.UUID) bool {
	return acc.Settings.Can(certItem, policy.Edit) || acc.Paths.CanAllNamed(policy.KindCert, project, policy.ActionManage)
}

func seesCerts(acc *policy.Access, project uuid.UUID) bool {
	return acc.Agent().AllowsProject(project) && acc.Settings.Can(certItem, policy.View) || acc.Paths.SeesAnyNamed(policy.KindCert, project) || canUploadCert(acc, project)
}

// dbItem is 同步与轮换 › 数据库, which shows and manages the database connections of every project.
const dbItem = "sync.databases"

func canAddDatabase(acc *policy.Access, project uuid.UUID) bool {
	return acc.Principal.Machine == nil && (acc.Settings.Can(dbItem, policy.Edit) || acc.Paths.CanAllNamed(policy.KindDB, project, policy.ActionManage))
}

func seesDatabases(acc *policy.Access, project uuid.UUID) bool {
	return acc.Settings.Can(dbItem, policy.View) || acc.Paths.SeesAnyNamed(policy.KindDB, project) || canAddDatabase(acc, project)
}

func canSeeProject(acc *policy.Access, id uuid.UUID) bool {
	return acc.Agent().AllowsProject(id) && (acc.Paths.SeesProject(id) || acc.Settings.Can("secrets.projects", policy.View))
}

func canSeeEnv(acc *policy.Access, project uuid.UUID, env string) bool {
	return acc.Agent().AllowsEnv(project, env) && (acc.Paths.SeesEnv(project, env) || acc.Settings.Can("secrets.projects", policy.View))
}

// listableCount is how many keys of an environment the caller may list. A
// caller who may list the whole environment gets the stored count; anyone
// else counts only the keys their path policies reach, so the number never
// tells them about keys outside those paths.
func (s *Service) listableCount(ctx context.Context, acc *policy.Access, project, envID uuid.UUID, env string, stored int32) (int, error) {
	if acc.Paths.CanEnvironment(project, env, policy.ActionList) {
		return int(stored), nil
	}
	if !acc.Paths.SeesEnv(project, env) {
		return 0, nil
	}
	keys, err := s.DB.ListLiveSecretKeys(ctx, envID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range keys {
		if acc.Paths.Can(project, env, k.FolderPath, k.Key, policy.ActionList) {
			n++
		}
	}
	return n, nil
}

func canManageEnvironments(acc *policy.Access, project uuid.UUID) bool {
	if ag := acc.Agent(); !ag.CanWrite() || !ag.AllowsAllEnvs(project) {
		return false
	}
	return canManageProjects(acc) ||
		(acc.Paths.CanProject(project, policy.ActionWrite) && acc.Paths.CanProject(project, policy.ActionDelete))
}

// Encryption of values. Each version has its own data key, wrapped by the
// project key. Both are bound to the key's id, so ciphertext cannot be moved
// to another key, while versions of one key can be restored by copying.

func valueAAD(id uuid.UUID) []byte   { return []byte("envark/secret-value/v1:" + id.String()) }
func dataKeyAAD(id uuid.UUID) []byte { return []byte("envark/data-key/v1:" + id.String()) }

func (s *Service) projectKey(p gen.Project) (crypto.Key, error) {
	return s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
}

func encryptValue(projectKey crypto.Key, secretID uuid.UUID, plaintext []byte) (ciphertext, wrappedKey []byte) {
	dk := crypto.NewKey()
	return crypto.Seal(dk, plaintext, valueAAD(secretID)), crypto.Wrap(projectKey, dk, dataKeyAAD(secretID))
}

func decryptValue(projectKey crypto.Key, secretID uuid.UUID, ciphertext, wrappedKey []byte) ([]byte, error) {
	dk, err := crypto.Unwrap(projectKey, wrappedKey, dataKeyAAD(secretID))
	if err != nil {
		return nil, err
	}
	return crypto.Open(dk, ciphertext, valueAAD(secretID))
}

// MaxChangesBody caps a batch of changes: it holds the largest file any
// organization may allow, sent as base64 inside JSON, with room for the rest
// of the batch.
var MaxChangesBody = int64(base64.StdEncoding.EncodedLen(identity.MaxFileSizeLimit)) + 16<<20

// changesBodyLimit refuses a batch larger than MaxChangesBody before it is
// read, with the file size limit of the organization rather than a bare 413:
// a body that large carries a file over any limit.
func (s *Service) changesBodyLimit(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		n, err := strconv.ParseInt(ctx.Header("Content-Length"), 10, 64)
		if err != nil || n <= MaxChangesBody {
			next(ctx)
			return
		}
		httpapi.WriteProblem(api, ctx, s.bodyTooLarge(ctx.Context(), ctx.Param("org")))
	}
}

func (s *Service) bodyTooLarge(ctx context.Context, org string) *apierr.Problem {
	acc, err := s.Access.ForOrg(ctx, org)
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return prob
	}
	if err != nil {
		return apierr.Internal(err)
	}
	limit, err := fileSizeLimit(ctx, s.DB.Queries, acc.Org)
	if err != nil {
		return apierr.Internal(err)
	}
	msg := fmt.Sprintf("at most %d bytes", limit)
	p := apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeFileTooLarge, "files are "+msg)
	p.Errors = []apierr.FieldError{{Location: "body.changes", Code: apierr.CodeFileTooLarge, Message: msg, Value: limit}}
	return p
}

// fileSizeLimit reads the organization setting, held to the instance limits.
func fileSizeLimit(ctx context.Context, q *gen.Queries, org gen.Org) (int, error) {
	l, err := identity.LoadInstanceLimits(ctx, q)
	if err != nil {
		return 0, err
	}
	v, _ := l.FileSizeLimit(identity.ParseOrgSettings(org.Settings))
	return v, nil
}

// Actor is who made a change.
type Actor struct {
	Name string `json:"name"`
}

// Stamp is a time and the user who acted then.
type Stamp struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
}

func resourceName(project, env, folder, key string) string {
	if folder == "/" {
		return project + "/" + env + ":/" + key
	}
	return project + "/" + env + ":" + folder + "/" + key
}

func ptr[T any](v T) *T { return &v }

// CanSeeProject reports whether the caller sees the project in lists.
func CanSeeProject(acc *policy.Access, id uuid.UUID) bool { return canSeeProject(acc, id) }

// CanSeeEnv reports whether the caller sees the environment in lists.
func CanSeeEnv(acc *policy.Access, project uuid.UUID, env string) bool {
	return canSeeEnv(acc, project, env)
}
