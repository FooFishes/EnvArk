package extsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/version"
)

// SettingsItem guards sync targets (同步与轮换 › 同步目标).
const SettingsItem = "sync.targets"

// Error codes of the sync API. The Web console shows its own text for each.
const (
	CodeInvalidName      = "invalid_target_name"
	CodeInvalidSetting   = "invalid_setting"
	CodeRequired         = "required"
	CodeScopeNotFound    = "scope_not_found"
	CodeScopeNotReadable = "scope_not_readable"
	CodeNotConnected     = "github_repository_not_connected"
)

// testTimeout bounds 测试连接 and the removal of pushed keys.
const testTimeout = 30 * time.Second

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"sync"}
		return op
	}
	const b = "/orgs/{org}/sync/targets"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listSyncTargets", Method: http.MethodGet, Path: b, Summary: "List sync targets"}), s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createSyncTarget", Method: http.MethodPost, Path: b, Summary: "Add a sync target", Description: "The first run pushes every key in scope within seconds.", DefaultStatus: http.StatusCreated}), s.create)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "testSyncTarget", Method: http.MethodPost, Path: b + "/test", Summary: "Check a platform and credential without saving or pushing anything", DefaultStatus: http.StatusNoContent}), s.test)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getSyncTarget", Method: http.MethodGet, Path: b + "/{id}", Summary: "Get a sync target"}), s.get)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateSyncTarget", Method: http.MethodPatch, Path: b + "/{id}", Summary: "Change the name, platform settings or credential of a sync target"}), s.update)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteSyncTarget", Method: http.MethodDelete, Path: b + "/{id}", Summary: "Delete a sync target", Description: "With remove_pushed, the keys EnvArk pushed are deleted from the platform first; the target stays when that fails.", DefaultStatus: http.StatusNoContent}), s.delete)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "runSyncTarget", Method: http.MethodPost, Path: b + "/{id}/run", Summary: "Push every key in scope again now", DefaultStatus: http.StatusAccepted}), s.run)
}

// SyncSettings holds the platform settings; only the one of the target's provider applies.
type SyncSettings struct {
	GitHub     *providers.GitHubConfig     `json:"github,omitempty"`
	Jenkins    *providers.JenkinsConfig    `json:"jenkins,omitempty"`
	Cloudflare *providers.CloudflareConfig `json:"cloudflare,omitempty"`
}

func (st SyncSettings) of(provider string) (any, bool) {
	switch provider {
	case "github":
		return st.GitHub, st.GitHub != nil
	case "jenkins":
		return st.Jenkins, st.Jenkins != nil
	case "cloudflare":
		return st.Cloudflare, st.Cloudflare != nil
	}
	return nil, false
}

func settingsOf(provider string, raw json.RawMessage) SyncSettings {
	var st SyncSettings
	switch provider {
	case "github":
		st.GitHub = &providers.GitHubConfig{}
		_ = json.Unmarshal(raw, st.GitHub)
	case "jenkins":
		st.Jenkins = &providers.JenkinsConfig{}
		_ = json.Unmarshal(raw, st.Jenkins)
	case "cloudflare":
		st.Cloudflare = &providers.CloudflareConfig{}
		_ = json.Unmarshal(raw, st.Cloudflare)
	}
	return st
}

// SyncTarget is one sync target as the Web console shows it.
type SyncTarget struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Provider      string        `json:"provider" enum:"github,jenkins,cloudflare"`
	Project       string        `json:"project"`
	Environment   string        `json:"environment"`
	Folder        string        `json:"folder" doc:"Bound folder with its subfolders; / for the whole environment"`
	Location      string        `json:"location" doc:"Where keys go, e.g. octo/app (production)"`
	Settings      SyncSettings  `json:"settings"`
	HasCredential bool          `json:"has_credential"`
	Status        string        `json:"status" enum:"pending,success,failure" doc:"pending until the first run finishes"`
	LastRunAt     *time.Time    `json:"last_run_at,omitempty"`
	ErrorCode     string        `json:"error_code,omitempty" doc:"platform_unreachable, platform_denied, platform_not_found, platform_failed, or keys_skipped"`
	Error         string        `json:"error,omitempty" doc:"What the platform answered"`
	Skipped       []SyncSkipped `json:"skipped" doc:"Keys left out of the last run"`
	NextRunAt     *time.Time    `json:"next_run_at,omitempty" doc:"When the next run or retry is due"`
	CreatedBy     string        `json:"created_by"`
	CreatedAt     time.Time     `json:"created_at"`
	version.Field
}

// targetVersion covers what update changes and shows; the credential is
// never shown, and an empty one keeps what is stored.
func targetVersion(name string, config []byte) string {
	return version.Of(name, json.RawMessage(config))
}

func targetOut(t gen.SyncTarget, project, env string) SyncTarget {
	out := SyncTarget{
		ID: t.ID.String(), Name: t.Name, Provider: t.Provider, Project: project, Environment: env, Folder: t.FolderPath,
		Settings: settingsOf(t.Provider, t.Config), HasCredential: len(t.Credential) > 0,
		Status: "pending", LastRunAt: t.LastRunAt, NextRunAt: t.NextRunAt, Skipped: []SyncSkipped{},
		CreatedBy: t.CreatedByName, CreatedAt: t.CreatedAt, Field: version.Field{Version: targetVersion(t.Name, t.Config)},
	}
	if p, ok := providers.Default()[t.Provider]; ok {
		out.Location = p.Describe(t.Config)
	}
	if t.LastStatus != nil {
		out.Status = *t.LastStatus
	}
	if t.LastErrorCode != nil {
		out.ErrorCode = *t.LastErrorCode
	}
	if t.LastError != nil {
		out.Error = *t.LastError
	}
	_ = json.Unmarshal(t.LastSkipped, &out.Skipped)
	return out
}

func rowTarget(r gen.GetSyncTargetRow) gen.SyncTarget {
	return gen.SyncTarget{
		ID: r.ID, OrgID: r.OrgID, Name: r.Name, Provider: r.Provider, ProjectID: r.ProjectID, EnvironmentID: r.EnvironmentID,
		FolderPath: r.FolderPath, Config: r.Config, Credential: r.Credential, DirtyAt: r.DirtyAt, NextRunAt: r.NextRunAt,
		Failures: r.Failures, LeaseUntil: r.LeaseUntil, LastRunAt: r.LastRunAt, LastStatus: r.LastStatus,
		LastErrorCode: r.LastErrorCode, LastError: r.LastError, LastSkipped: r.LastSkipped,
		CreatedBy: r.CreatedBy, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func (s *Service) access(ctx context.Context, org string, want policy.Level) (*policy.Access, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require(SettingsItem, want); err != nil {
		return nil, err
	}
	return acc, nil
}

// SyncOrgInput names an organization.
type SyncOrgInput struct {
	Org string `path:"org" doc:"Organization slug"`
}

// SyncTargetsOutput lists targets.
type SyncTargetsOutput struct {
	Body struct {
		Targets []SyncTarget `json:"targets"`
	}
}

func (s *Service) list(ctx context.Context, in *SyncOrgInput) (*SyncTargetsOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.View)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListSyncTargets(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &SyncTargetsOutput{}
	out.Body.Targets = make([]SyncTarget, 0, len(rows))
	for _, r := range rows {
		out.Body.Targets = append(out.Body.Targets, targetOut(rowTarget(gen.GetSyncTargetRow(r)), r.ProjectName, r.EnvironmentName))
	}
	return out, nil
}

// SyncTargetInput names one target.
type SyncTargetInput struct {
	Org string `path:"org" doc:"Organization slug"`
	ID  string `path:"id" doc:"Target id"`
}

// SyncTargetOutput is one target.
type SyncTargetOutput struct{ Body SyncTarget }

func (s *Service) load(ctx context.Context, acc *policy.Access, id string) (gen.GetSyncTargetRow, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return gen.GetSyncTargetRow{}, apierr.NotFound("sync target")
	}
	t, err := s.DB.GetSyncTarget(ctx, gen.GetSyncTargetParams{OrgID: acc.Org.ID, ID: uid})
	if db.IsNotFound(err) {
		return t, apierr.NotFound("sync target")
	}
	if err != nil {
		return t, apierr.Internal(err)
	}
	return t, nil
}

func (s *Service) get(ctx context.Context, in *SyncTargetInput) (*SyncTargetOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.View)
	if err != nil {
		return nil, err
	}
	t, err := s.load(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	return &SyncTargetOutput{Body: targetOut(rowTarget(t), t.ProjectName, t.EnvironmentName)}, nil
}

var targetName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// SyncTargetBody adds a target.
type SyncTargetBody struct {
	Name        string       `json:"name" minLength:"1" maxLength:"64" doc:"Letters, digits, '.', '_' and '-'"`
	Provider    string       `json:"provider" enum:"github,jenkins,cloudflare"`
	Project     string       `json:"project" maxLength:"63"`
	Environment string       `json:"environment" maxLength:"63"`
	Folder      string       `json:"folder,omitempty" maxLength:"255" doc:"Folder to bind with its subfolders; omit for the whole environment"`
	Settings    SyncSettings `json:"settings"`
	Credential  string       `json:"credential,omitempty" maxLength:"8192" doc:"GitHub, Cloudflare: access token. Jenkins: user:API token. Required, except for a GitHub target with auth app"`
}

// usesApp reports whether the target pushes with the GitHub App, which takes
// no credential.
func (b SyncTargetBody) usesApp() bool { return usesApp(b.Provider, b.Settings) }

func usesApp(provider string, st SyncSettings) bool {
	return provider == (providers.GitHub{}).Kind() && st.GitHub != nil && st.GitHub.Auth == providers.GitHubAuthApp
}

// CreateSyncTargetInput adds a target.
type CreateSyncTargetInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body SyncTargetBody
}

// validateSettings checks the settings of provider; fields are reported
// under body.settings.<provider>.<field>.
func (s *Service) validateSettings(ctx context.Context, org uuid.UUID, provider string, st SyncSettings) (providers.Provider, json.RawMessage, []apierr.FieldError, error) {
	prov, ok := s.Providers[provider]
	if !ok {
		return nil, nil, []apierr.FieldError{apierr.Field("body.provider", CodeInvalidSetting, "provider is not available")}, nil
	}
	v, ok := st.of(provider)
	if !ok {
		return nil, nil, []apierr.FieldError{apierr.Field("body.settings."+provider, CodeRequired, "settings of the provider are required")}, nil
	}
	raw, _ := json.Marshal(v)
	norm, bad := prov.Validate(raw)
	var fields []apierr.FieldError
	for f, code := range bad {
		fields = append(fields, apierr.Field("body.settings."+provider+"."+f, CodeInvalidSetting, code))
	}
	c, app := appConfig(provider, norm)
	if len(fields) > 0 || !app {
		return prov, norm, fields, nil
	}
	name, ok, err := s.GitHub.Repository(ctx, org, c.RepositoryID)
	if err != nil {
		return nil, nil, nil, apierr.Internal(err)
	}
	if !ok {
		return nil, nil, []apierr.FieldError{apierr.Field("body.settings.github.repository", CodeNotConnected, "connect the repository first")}, nil
	}
	c.Repository = name
	norm, err = json.Marshal(c)
	return prov, norm, nil, err
}

// scope resolves the bound environment and folder and requires the caller
// to read every key there: pushing them is reading them.
func (s *Service) scope(ctx context.Context, acc *policy.Access, project, env, folder string) (gen.Project, gen.Environment, string, error) {
	notFound := func(field string) error {
		return apierr.Invalid(apierr.Field("body."+field, CodeScopeNotFound, field+" not found"))
	}
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: project})
	if db.IsNotFound(err) {
		return p, gen.Environment{}, "", notFound("project")
	}
	if err != nil {
		return p, gen.Environment{}, "", apierr.Internal(err)
	}
	e, err := s.DB.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: p.ID, Name: env})
	if db.IsNotFound(err) {
		return p, e, "", notFound("environment")
	}
	if err != nil {
		return p, e, "", apierr.Internal(err)
	}
	if folder == "" {
		folder = "/"
	}
	if folder != "/" {
		if !policy.ValidFolderPath(folder) {
			return p, e, "", notFound("folder")
		}
		f, err := s.DB.GetFolder(ctx, gen.GetFolderParams{EnvironmentID: e.ID, Path: folder})
		if db.IsNotFound(err) || (err == nil && f.DeletedAt != nil) {
			return p, e, "", notFound("folder")
		}
		if err != nil {
			return p, e, "", apierr.Internal(err)
		}
	}
	if !acc.Paths.CanFolder(p.ID, e.Name, folder, policy.ActionRead) {
		return p, e, "", apierr.New(http.StatusForbidden, CodeScopeNotReadable, "reading every key in scope is required to sync it")
	}
	return p, e, folder, nil
}

func (s *Service) orgKeyOf(acc *policy.Access) (crypto.Key, error) {
	k, err := s.Keys.UnwrapOrgKey(acc.Org.ID, acc.Org.MasterKey)
	return k, err
}

func (s *Service) create(ctx context.Context, in *CreateSyncTargetInput) (*SyncTargetOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	b := in.Body
	b.Name = strings.TrimSpace(b.Name)
	var fields []apierr.FieldError
	if !targetName.MatchString(b.Name) {
		fields = append(fields, apierr.Field("body.name", CodeInvalidName, "letters, digits, '.', '_' and '-'"))
	}
	_, cfg, bad, err := s.validateSettings(ctx, acc.Org.ID, b.Provider, b.Settings)
	if err != nil {
		return nil, err
	}
	fields = append(fields, bad...)
	if b.usesApp() {
		b.Credential = ""
	} else if strings.TrimSpace(b.Credential) == "" {
		fields = append(fields, apierr.Field("body.credential", CodeRequired, "credential is required"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	project, env, folder, err := s.scope(ctx, acc, b.Project, b.Environment, b.Folder)
	if err != nil {
		return nil, err
	}
	orgKey, err := s.orgKeyOf(acc)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	id := uuid.New()
	p := auth.FromContext(ctx)
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateSyncTarget(ctx, gen.CreateSyncTargetParams{
			ID: id, OrgID: acc.Org.ID, Name: b.Name, Provider: b.Provider, ProjectID: project.ID, EnvironmentID: env.ID,
			FolderPath: folder, Config: cfg, Credential: SealCredential(orgKey, id, strings.TrimSpace(b.Credential)),
			CreatedBy: &p.UserID, CreatedByName: p.Name(),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionSyncTargetCreate, ResourceType: "sync_target", Resource: b.Name,
			Detail: map[string]any{"provider": b.Provider, "scope": project.Name + "/" + env.Name + ":" + folder},
		})
	})
	if db.IsUniqueViolation(err, "sync_targets_name_key") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "a sync target with this name exists",
			apierr.Field("body.name", apierr.CodeNameTaken, "name already in use"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	t, err := s.load(ctx, acc, id.String())
	if err != nil {
		return nil, err
	}
	return &SyncTargetOutput{Body: targetOut(rowTarget(t), t.ProjectName, t.EnvironmentName)}, nil
}

// UpdateSyncTargetInput changes a target. The bound scope and the provider stay.
type UpdateSyncTargetInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	ID   string `path:"id" doc:"Target id"`
	Body struct {
		Name       string       `json:"name" minLength:"1" maxLength:"64"`
		Settings   SyncSettings `json:"settings"`
		Credential string       `json:"credential,omitempty" maxLength:"8192" doc:"Leave empty to keep the stored credential; required when a GitHub target goes from auth app to token"`
		version.Given
	}
}

func (s *Service) update(ctx context.Context, in *UpdateSyncTargetInput) (*SyncTargetOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	t, err := s.load(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	if err := version.Check(in.Body.Version, targetVersion(t.Name, t.Config)); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Body.Name)
	var fields []apierr.FieldError
	if !targetName.MatchString(name) {
		fields = append(fields, apierr.Field("body.name", CodeInvalidName, "letters, digits, '.', '_' and '-'"))
	}
	_, cfg, bad, err := s.validateSettings(ctx, acc.Org.ID, t.Provider, in.Body.Settings)
	if err != nil {
		return nil, err
	}
	app := usesApp(t.Provider, in.Body.Settings)
	if !app && len(t.Credential) == 0 && strings.TrimSpace(in.Body.Credential) == "" {
		fields = append(fields, apierr.Field("body.credential", CodeRequired, "credential is required"))
	}
	if fields = append(fields, bad...); len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	// Pointing the target elsewhere sends the values there: the same read
	// access as adding it is required.
	if !acc.Paths.CanFolder(t.ProjectID, t.EnvironmentName, t.FolderPath, policy.ActionRead) {
		return nil, apierr.New(http.StatusForbidden, CodeScopeNotReadable, "reading every key in scope is required to sync it")
	}
	cred := t.Credential
	if app {
		cred = nil
	} else if c := strings.TrimSpace(in.Body.Credential); c != "" {
		orgKey, err := s.orgKeyOf(acc)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		cred = SealCredential(orgKey, t.ID, c)
	}
	// Keys at the old location stay there: EnvArk no longer deletes them.
	moved := !sameLocation(t.Provider, cfg, t.Config)
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.UpdateSyncTarget(ctx, gen.UpdateSyncTargetParams{ID: t.ID, Name: name, Config: cfg, Credential: cred}); err != nil {
			return err
		}
		if moved {
			if err := q.ForgetSyncPushed(ctx, t.ID); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionSyncTargetUpdate, ResourceType: "sync_target", Resource: name,
			Detail: map[string]any{"provider": t.Provider, "credential_changed": !bytes.Equal(cred, t.Credential), "location_changed": moved},
		})
	})
	if db.IsUniqueViolation(err, "sync_targets_name_key") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "a sync target with this name exists",
			apierr.Field("body.name", apierr.CodeNameTaken, "name already in use"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	t, err = s.load(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	return &SyncTargetOutput{Body: targetOut(rowTarget(t), t.ProjectName, t.EnvironmentName)}, nil
}

// DeleteSyncTargetInput deletes a target.
type DeleteSyncTargetInput struct {
	Org          string `path:"org" doc:"Organization slug"`
	ID           string `path:"id" doc:"Target id"`
	RemovePushed bool   `query:"remove_pushed" doc:"Delete the keys EnvArk pushed from the platform first"`
}

func (s *Service) delete(ctx context.Context, in *DeleteSyncTargetInput) (*struct{}, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	t, err := s.load(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	var removed []string
	if in.RemovePushed {
		removed, err = s.removePushed(ctx, acc, t)
		if err != nil {
			return nil, err
		}
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if _, err := q.DeleteSyncTarget(ctx, gen.DeleteSyncTargetParams{OrgID: acc.Org.ID, ID: t.ID}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionSyncTargetDelete, ResourceType: "sync_target", Resource: t.Name,
			Detail: map[string]any{"provider": t.Provider, "remove_pushed": in.RemovePushed, "deleted": nonNil(removed)},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// removePushed deletes every key EnvArk pushed to the target's platform. A
// failure stops it and keeps the target, so the member can try again.
func (s *Service) removePushed(ctx context.Context, acc *policy.Access, t gen.GetSyncTargetRow) ([]string, error) {
	pusher, err := s.open(ctx, acc, t.Provider, t.ID, t.Config, t.Credential)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListSyncPushed(ctx, t.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	var removed []string
	for _, r := range rows {
		if err := pusher.Delete(ctx, r.Name); err != nil {
			return nil, platformProblem(err)
		}
		if err := s.DB.DeleteSyncPushed(ctx, gen.DeleteSyncPushedParams{TargetID: t.ID, Name: r.Name}); err != nil {
			return nil, apierr.Internal(err)
		}
		removed = append(removed, r.Name)
	}
	return removed, nil
}

func (s *Service) open(ctx context.Context, acc *policy.Access, provider string, id uuid.UUID, cfg json.RawMessage, sealed []byte) (providers.Pusher, error) {
	prov, ok := s.Providers[provider]
	if !ok {
		return nil, apierr.New(http.StatusUnprocessableEntity, providers.ReasonFailed, "provider is not available")
	}
	orgKey, err := s.orgKeyOf(acc)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cred, err := OpenCredential(orgKey, id, sealed)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	p, err := s.pusher(ctx, acc.Org.ID, prov, cfg, cred)
	if err != nil {
		return nil, openProblem(err)
	}
	return p, nil
}

// platformProblem answers 422 with the platform's reason as the code.
func platformProblem(err error) error {
	return apierr.New(http.StatusUnprocessableEntity, providers.ReasonOf(err), providers.DetailOf(err))
}

// openProblem answers with GitHub's reason where getting a token of the GitHub
// App failed.
func openProblem(err error) error {
	var pe *providers.Error
	if errors.As(err, &pe) {
		return platformProblem(err)
	}
	return apierr.Internal(err)
}

// TestSyncTargetInput checks settings before they are saved. With id, an empty
// credential means the stored one.
type TestSyncTargetInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body struct {
		ID         string       `json:"id,omitempty" doc:"Target being changed"`
		Provider   string       `json:"provider" enum:"github,jenkins,cloudflare"`
		Settings   SyncSettings `json:"settings"`
		Credential string       `json:"credential,omitempty" maxLength:"8192"`
	}
}

func (s *Service) test(ctx context.Context, in *TestSyncTargetInput) (*struct{}, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	prov, cfg, bad, err := s.validateSettings(ctx, acc.Org.ID, in.Body.Provider, in.Body.Settings)
	if err != nil {
		return nil, err
	}
	if len(bad) > 0 {
		return nil, apierr.Invalid(bad...)
	}
	cred := strings.TrimSpace(in.Body.Credential)
	if cred == "" && !usesApp(in.Body.Provider, in.Body.Settings) {
		if in.Body.ID == "" {
			return nil, apierr.Invalid(apierr.Field("body.credential", CodeRequired, "credential is required"))
		}
		t, err := s.load(ctx, acc, in.Body.ID)
		if err != nil {
			return nil, err
		}
		orgKey, err := s.orgKeyOf(acc)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		if cred, err = OpenCredential(orgKey, t.ID, t.Credential); err != nil {
			return nil, apierr.Internal(err)
		}
		if cred == "" {
			return nil, apierr.Invalid(apierr.Field("body.credential", CodeRequired, "credential is required"))
		}
	}
	tctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	pusher, err := s.pusher(tctx, acc.Org.ID, prov, cfg, cred)
	if err != nil {
		return nil, openProblem(err)
	}
	if err := pusher.Test(tctx); err != nil {
		return nil, platformProblem(err)
	}
	return nil, nil
}

func (s *Service) run(ctx context.Context, in *SyncTargetInput) (*SyncTargetOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	t, err := s.load(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if _, err := q.RequestSyncRun(ctx, gen.RequestSyncRunParams{OrgID: acc.Org.ID, ID: t.ID}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionSyncRun, ResourceType: "sync_target", Resource: t.Name})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	t, err = s.load(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	return &SyncTargetOutput{Body: targetOut(rowTarget(t), t.ProjectName, t.EnvironmentName)}, nil
}

// sameLocation reports whether keys still go to the same place. How a GitHub
// target authenticates, and a new name of its repository, do not move it.
func sameLocation(provider string, a, b json.RawMessage) bool {
	if provider != (providers.GitHub{}).Kind() {
		return sameJSON(a, b)
	}
	var x, y providers.GitHubConfig
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	same := strings.EqualFold(x.Repository, y.Repository)
	if x.RepositoryID != 0 && y.RepositoryID != 0 {
		same = x.RepositoryID == y.RepositoryID
	}
	return same && x.Environment == y.Environment && x.APIURL == y.APIURL
}

// sameJSON compares stored settings by value: PostgreSQL reformats jsonb.
func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}
