package backup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/version"
)

// SettingsItem guards every backup operation. Only instance administrators hold it.
const SettingsItem = "instance.backup"

// Error codes of the backup API. The Web console shows its own text for each.
const (
	CodeNoTarget          = "no_backup_target"
	CodeBackupRunning     = "backup_running"
	CodeInvalidPublicKey  = "invalid_public_key"
	CodeInvalidTargetName = "invalid_target_name"
	CodeInvalidEndpoint   = "invalid_endpoint"
	CodeInvalidBucket     = "invalid_bucket"
	CodeInvalidPath       = "invalid_path"
	CodeRequired          = "required"
	CodeInvalidRetention  = "invalid_retention"
)

// Service implements backup, the scheduled snapshots and the restore.
type Service struct {
	DB     *db.DB
	Keys   *seal.Keyring
	Access *policy.Loader
	// Sessions are the browser logins; a restore ends those of every restored user.
	Sessions *auth.Sessions
	Log      *slog.Logger
	Version  string
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// TickEvery is how often the scheduler checks whether a snapshot is
	// due; zero means every minute.
	TickEvery time.Duration

	base    context.Context
	restore restoreJob
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"backup"}
		return op
	}
	const b = "/orgs/{org}/instance/backup"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getBackup", Method: http.MethodGet, Path: b, Summary: "Storage targets, backup public key and schedule"}), s.overview)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getBackupStatus", Method: http.MethodGet, Path: b + "/status", Summary: "Failures of the latest snapshot, for the notice shown on every page"}), s.status)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createBackupTarget", Method: http.MethodPost, Path: b + "/targets", Summary: "Add a storage target", DefaultStatus: http.StatusCreated}), s.createTarget)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "testBackupTarget", Method: http.MethodPost, Path: b + "/targets/test", Summary: "Check that a storage target accepts writes, without saving it", DefaultStatus: http.StatusNoContent}), s.testTarget)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateBackupTarget", Method: http.MethodPut, Path: b + "/targets/{target}", Summary: "Change a storage target"}), s.updateTarget)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteBackupTarget", Method: http.MethodDelete, Path: b + "/targets/{target}", Summary: "Remove a storage target; its snapshots stay where they are", DefaultStatus: http.StatusNoContent}), s.deleteTarget)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "setBackupPublicKey", Method: http.MethodPut, Path: b + "/public-key", Summary: "Set or replace the backup public key"}), s.setPublicKey)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "setBackupRetention", Method: http.MethodPut, Path: b + "/retention", Summary: "Change how many snapshots each storage target keeps"}), s.setRetention)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "clearBackupPublicKey", Method: http.MethodDelete, Path: b + "/public-key", Summary: "Stop encrypting new snapshots to a backup public key", DefaultStatus: http.StatusNoContent}), s.clearPublicKey)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listBackupSnapshots", Method: http.MethodGet, Path: b + "/snapshots", Summary: "List snapshots, newest first"}), s.listSnapshots)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "startBackup", Method: http.MethodPost, Path: b + "/snapshots", Summary: "Take a snapshot now and push it to every storage target", DefaultStatus: http.StatusAccepted}), s.startBackup)
	registerRestore(api, s)
}

// OrgPath selects the organization the console works in.
type OrgPath struct {
	Org string `path:"org" doc:"Organization slug"`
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

// Target is a storage target as the console shows it. The credential is never returned.
type Target struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind" enum:"s3,r2,webdav,local"`
	Location    string    `json:"location" doc:"Where snapshots go, e.g. s3://bucket/prefix"`
	Endpoint    string    `json:"endpoint,omitempty"`
	Bucket      string    `json:"bucket,omitempty" doc:"Bucket followed by the prefix, e.g. envark-backup/prod"`
	Path        string    `json:"path,omitempty"`
	AccessKeyID string    `json:"access_key_id,omitempty"`
	Username    string    `json:"username,omitempty"`
	HasSecret   bool      `json:"has_secret" doc:"Whether a secret access key or password is stored"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	version.Field
}

// targetVersion changes with every save of the target.
func targetVersion(t gen.BackupTarget) string {
	return version.Of(t.Name, t.Kind, t.Config, t.UpdatedAt)
}

func targetOut(t gen.BackupTarget) Target {
	var loc Location
	_ = json.Unmarshal(t.Config, &loc)
	out := Target{
		ID: t.ID.String(), Name: t.Name, Kind: t.Kind, Location: loc.Describe(t.Kind),
		Endpoint: loc.Endpoint, Path: loc.Path, AccessKeyID: loc.AccessKeyID, Username: loc.Username,
		HasSecret: len(t.Secret) > 0, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		Field: version.Field{Version: targetVersion(t)},
	}
	if loc.Bucket != "" {
		out.Bucket = strings.TrimSuffix(loc.Bucket+"/"+loc.Prefix, "/")
	}
	return out
}

// Overview is everything the backup page shows above the snapshot list.
type Overview struct {
	Targets          []Target   `json:"targets"`
	PublicKey        string     `json:"public_key,omitempty" doc:"Backup public key; new snapshots are additionally encrypted to it"`
	PublicKeySetAt   *time.Time `json:"public_key_set_at,omitempty"`
	PublicKeyVersion string     `json:"public_key_version" doc:"Send it back as version when setting or replacing the public key"`
	IntervalHours    int        `json:"interval_hours" doc:"Hours between scheduled snapshots"`
	NextAt           *time.Time `json:"next_at,omitempty" doc:"When the next scheduled snapshot starts; absent without storage targets"`
	Running          bool       `json:"running" doc:"Whether a snapshot is being taken"`
	Retention        int        `json:"retention" doc:"Snapshots each storage target keeps; after a successful push the older ones there are removed"`
	RetentionVersion string     `json:"retention_version" doc:"Send it back as version when changing the retention"`
}

// OverviewOutput wraps Overview.
type OverviewOutput struct{ Body Overview }

func (s *Service) overview(ctx context.Context, in *OrgPath) (*OverviewOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.View); err != nil {
		return nil, err
	}
	targets, err := s.DB.ListBackupTargets(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &OverviewOutput{Body: Overview{
		Targets: make([]Target, 0, len(targets)), IntervalHours: int(Interval / time.Hour), Retention: DefaultRetention,
	}}
	for _, t := range targets {
		out.Body.Targets = append(out.Body.Targets, targetOut(t))
	}
	st, err := s.DB.GetBackupSettings(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	if st.PublicKey != nil {
		out.Body.PublicKey, out.Body.PublicKeySetAt = *st.PublicKey, st.PublicKeySetAt
	}
	if err == nil {
		out.Body.Retention = retentionOf(st.Retention)
	}
	out.Body.RetentionVersion = version.Of(out.Body.Retention)
	out.Body.PublicKeyVersion = version.Of(out.Body.PublicKey)
	if out.Body.NextAt, err = s.nextAt(ctx); err != nil {
		return nil, apierr.Internal(err)
	}
	running, err := s.DB.CountRunningBackupSnapshots(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.Running = running > 0
	return out, nil
}

// TargetBody creates, changes or tests a storage target.
type TargetBody struct {
	Name string `json:"name" minLength:"1" maxLength:"64" doc:"Letters, digits, '.', '_' and '-'"`
	Kind string `json:"kind" enum:"s3,r2,webdav,local"`
	// Location fields; which ones apply depends on Kind.
	Endpoint    string `json:"endpoint,omitempty" maxLength:"2048" doc:"S3, R2: endpoint URL without a path. WebDAV: URL of the collection"`
	Bucket      string `json:"bucket,omitempty" maxLength:"1024" doc:"S3, R2: bucket, optionally followed by /prefix"`
	AccessKeyID string `json:"access_key_id,omitempty" maxLength:"256" doc:"S3, R2"`
	Username    string `json:"username,omitempty" maxLength:"256" doc:"WebDAV"`
	Path        string `json:"path,omitempty" maxLength:"4096" doc:"Local: absolute directory on the server host"`
	Secret      string `json:"secret,omitempty" maxLength:"4096" doc:"S3, R2: secret access key. WebDAV: password. Leave empty when changing a target to keep the stored one"`
}

var (
	targetName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
)

// targetSpec is a validated TargetBody.
type targetSpec struct {
	Name   string
	Kind   string
	Loc    Location
	Secret string
	// Keep means the stored credential stays.
	Keep bool
}

// validate checks a target; existing is the stored target when changing or
// testing one, whose credential is kept when no new one is given.
func validate(b TargetBody, existing *gen.BackupTarget) (targetSpec, error) {
	var fields []apierr.FieldError
	spec := targetSpec{Name: strings.TrimSpace(b.Name), Kind: b.Kind, Secret: b.Secret}
	if !targetName.MatchString(spec.Name) {
		fields = append(fields, apierr.Field("body.name", CodeInvalidTargetName, "letters, digits, '.', '_' and '-' only"))
	}
	canKeep := existing != nil && existing.Kind == b.Kind && len(existing.Secret) > 0
	switch b.Kind {
	case KindS3, KindR2:
		if _, err := ParseEndpoint(b.Endpoint, false); err != nil {
			fields = append(fields, apierr.Field("body.endpoint", CodeInvalidEndpoint, err.Error()))
		}
		spec.Loc.Endpoint = strings.TrimRight(strings.TrimSpace(b.Endpoint), "/")
		bucket, prefix, _ := strings.Cut(strings.Trim(strings.TrimSpace(b.Bucket), "/"), "/")
		if !bucketName.MatchString(bucket) {
			fields = append(fields, apierr.Field("body.bucket", CodeInvalidBucket, "3–63 lowercase letters, digits, '.' and '-'"))
		}
		spec.Loc.Bucket, spec.Loc.Prefix = bucket, strings.Trim(prefix, "/")
		spec.Loc.AccessKeyID = strings.TrimSpace(b.AccessKeyID)
		if spec.Loc.AccessKeyID == "" {
			fields = append(fields, apierr.Field("body.access_key_id", CodeRequired, "access key id is required"))
		}
		if spec.Secret == "" {
			if canKeep {
				spec.Keep = true
			} else {
				fields = append(fields, apierr.Field("body.secret", CodeRequired, "secret access key is required"))
			}
		}
	case KindWebDAV:
		if _, err := ParseEndpoint(b.Endpoint, true); err != nil {
			fields = append(fields, apierr.Field("body.endpoint", CodeInvalidEndpoint, err.Error()))
		}
		spec.Loc.Endpoint = strings.TrimSpace(b.Endpoint)
		spec.Loc.Username = strings.TrimSpace(b.Username)
		spec.Keep = spec.Secret == "" && canKeep
	case KindLocal:
		p := strings.TrimSpace(b.Path)
		if p == "" || !(filepath.IsAbs(p) || strings.HasPrefix(p, "/")) {
			fields = append(fields, apierr.Field("body.path", CodeInvalidPath, "absolute directory path required"))
		}
		spec.Loc.Path = filepath.Clean(p)
		spec.Secret = ""
	}
	if len(fields) > 0 {
		return spec, apierr.Invalid(fields...)
	}
	return spec, nil
}

func secretAAD(id uuid.UUID) []byte  { return []byte("envark/backup-target-secret/v1:" + id.String()) }
func dataKeyAAD(id uuid.UUID) []byte { return []byte("envark/backup-target-key/v1:" + id.String()) }

func (s *Service) systemKey(ctx context.Context) (crypto.Key, error) {
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return crypto.Key{}, err
	}
	return s.Keys.UnwrapSystemKey(inst.SystemKey)
}

// sealSecret encrypts a credential with a new data key wrapped by the system key.
func (s *Service) sealSecret(ctx context.Context, id uuid.UUID, secret string) (ct, dk []byte, err error) {
	if secret == "" {
		return nil, nil, nil
	}
	sys, err := s.systemKey(ctx)
	if err != nil {
		return nil, nil, err
	}
	k := crypto.NewKey()
	return crypto.Seal(k, []byte(secret), secretAAD(id)), crypto.Wrap(sys, k, dataKeyAAD(id)), nil
}

// openTarget decrypts the credential of a stored target.
func (s *Service) openTarget(ctx context.Context, t gen.BackupTarget) (Location, string, error) {
	var loc Location
	if err := json.Unmarshal(t.Config, &loc); err != nil {
		return loc, "", err
	}
	if len(t.Secret) == 0 {
		return loc, "", nil
	}
	sys, err := s.systemKey(ctx)
	if err != nil {
		return loc, "", err
	}
	k, err := crypto.Unwrap(sys, t.DataKey, dataKeyAAD(t.ID))
	if err != nil {
		return loc, "", err
	}
	b, err := crypto.Open(k, t.Secret, secretAAD(t.ID))
	return loc, string(b), err
}

// TargetInput creates a target.
type TargetInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body TargetBody
}

// TargetOutput is one target.
type TargetOutput struct{ Body Target }

func nameTaken() error {
	return apierr.Conflict(apierr.CodeNameTaken, "a storage target with this name exists",
		apierr.Field("body.name", apierr.CodeNameTaken, "name already in use"))
}

func (s *Service) createTarget(ctx context.Context, in *TargetInput) (*TargetOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	spec, err := validate(in.Body, nil)
	if err != nil {
		return nil, err
	}
	id := uuid.NewV7()
	ct, dk, err := s.sealSecret(ctx, id, spec.Secret)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cfg, _ := json.Marshal(spec.Loc)
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgxTx) error {
		if err := q.CreateBackupTarget(ctx, gen.CreateBackupTargetParams{ID: id, Name: spec.Name, Kind: spec.Kind, Config: cfg, Secret: ct, DataKey: dk}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionBackupTargetCreate, ResourceType: "backup_target", Resource: spec.Name,
			Detail: map[string]any{"kind": spec.Kind, "location": spec.Loc.Describe(spec.Kind)},
		})
	})
	if db.IsUniqueViolation(err, "backup_targets_name_key") {
		return nil, nameTaken()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	t, err := s.DB.GetBackupTarget(ctx, id)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &TargetOutput{Body: targetOut(t)}, nil
}

// TargetPath selects a target.
type TargetPath struct {
	Org    string `path:"org" doc:"Organization slug"`
	Target string `path:"target" doc:"Storage target id"`
}

func (s *Service) loadTarget(ctx context.Context, id string) (gen.BackupTarget, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return gen.BackupTarget{}, apierr.NotFound("storage target")
	}
	t, err := s.DB.GetBackupTarget(ctx, uid)
	if db.IsNotFound(err) {
		return t, apierr.NotFound("storage target")
	}
	if err != nil {
		return t, apierr.Internal(err)
	}
	return t, nil
}

// UpdateTargetInput changes a target.
type UpdateTargetInput struct {
	TargetPath
	Body struct {
		TargetBody
		version.Given
	}
}

func (s *Service) updateTarget(ctx context.Context, in *UpdateTargetInput) (*TargetOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	cur, err := s.loadTarget(ctx, in.Target)
	if err != nil {
		return nil, err
	}
	if err := version.Check(in.Body.Version, targetVersion(cur)); err != nil {
		return nil, err
	}
	spec, err := validate(in.Body.TargetBody, &cur)
	if err != nil {
		return nil, err
	}
	ct, dk := cur.Secret, cur.DataKey
	if !spec.Keep {
		if ct, dk, err = s.sealSecret(ctx, cur.ID, spec.Secret); err != nil {
			return nil, apierr.Internal(err)
		}
	}
	cfg, _ := json.Marshal(spec.Loc)
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgxTx) error {
		if err := q.UpdateBackupTarget(ctx, gen.UpdateBackupTargetParams{ID: cur.ID, Name: spec.Name, Kind: spec.Kind, Config: cfg, Secret: ct, DataKey: dk}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionBackupTargetUpdate, ResourceType: "backup_target", Resource: spec.Name,
			Detail: map[string]any{"kind": spec.Kind, "location": spec.Loc.Describe(spec.Kind), "secret_changed": !spec.Keep},
		})
	})
	if db.IsUniqueViolation(err, "backup_targets_name_key") {
		return nil, nameTaken()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	t, err := s.DB.GetBackupTarget(ctx, cur.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &TargetOutput{Body: targetOut(t)}, nil
}

func (s *Service) deleteTarget(ctx context.Context, in *TargetPath) (*struct{}, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	cur, err := s.loadTarget(ctx, in.Target)
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgxTx) error {
		n, err := q.DeleteBackupTarget(ctx, cur.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.NotFound("storage target")
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionBackupTargetDelete, ResourceType: "backup_target", Resource: cur.Name,
		})
	})
	var p *apierr.Problem
	if errors.As(err, &p) {
		return nil, p
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// TestTargetInput probes a target before it is saved.
type TestTargetInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body struct {
		TargetBody
		ID string `json:"id,omitempty" doc:"When changing a saved target: its id, so the stored credential is used if none is given"`
	}
}

// probeTimeout bounds a connection test.
const probeTimeout = 20 * time.Second

func (s *Service) testTarget(ctx context.Context, in *TestTargetInput) (*struct{}, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	var existing *gen.BackupTarget
	if in.Body.ID != "" {
		t, err := s.loadTarget(ctx, in.Body.ID)
		if err != nil {
			return nil, err
		}
		existing = &t
	}
	spec, err := validate(in.Body.TargetBody, existing)
	if err != nil {
		return nil, err
	}
	if spec.Keep {
		if _, spec.Secret, err = s.openTarget(ctx, *existing); err != nil {
			return nil, apierr.Internal(err)
		}
	}
	store, err := OpenStore(spec.Kind, spec.Loc, spec.Secret)
	if err != nil {
		return nil, apierr.Invalid(apierr.Field("body.endpoint", CodeInvalidEndpoint, err.Error()))
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if err := store.Probe(pctx); err != nil {
		return nil, apierr.New(http.StatusUnprocessableEntity, ReasonOf(err), err.Error())
	}
	return nil, nil
}

// PublicKeyInput sets the backup public key.
type PublicKeyInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body struct {
		PublicKey string `json:"public_key" minLength:"1" maxLength:"4096" doc:"age public key, starting with age1"`
		version.Given
	}
}

// PublicKeyOutput is the stored key.
type PublicKeyOutput struct {
	Body struct {
		PublicKey      string    `json:"public_key"`
		PublicKeySetAt time.Time `json:"public_key_set_at"`
		version.Field
	}
}

func (s *Service) setPublicKey(ctx context.Context, in *PublicKeyInput) (*PublicKeyOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(in.Body.PublicKey)
	if _, err := ParsePublicKey(key); err != nil {
		return nil, apierr.Invalid(apierr.Field("body.public_key", CodeInvalidPublicKey, "not an age public key"))
	}
	st, err := s.DB.GetBackupSettings(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	cur := ""
	if st.PublicKey != nil {
		cur = *st.PublicKey
	}
	if err := version.Check(in.Body.Version, version.Of(cur)); err != nil {
		return nil, err
	}
	now := s.now()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgxTx) error {
		if err := q.SetBackupPublicKey(ctx, gen.SetBackupPublicKeyParams{PublicKey: &key, PublicKeySetAt: &now}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionBackupKeySet, ResourceType: "backup_key", Resource: key,
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &PublicKeyOutput{}
	out.Body.PublicKey, out.Body.PublicKeySetAt = key, now
	out.Body.Version = version.Of(key)
	return out, nil
}

func (s *Service) clearPublicKey(ctx context.Context, in *OrgPath) (*struct{}, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	st, err := s.DB.GetBackupSettings(ctx)
	if db.IsNotFound(err) || (err == nil && st.PublicKey == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgxTx) error {
		if err := q.ClearBackupPublicKey(ctx); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionBackupKeyClear, ResourceType: "backup_key", Resource: *st.PublicKey,
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// RetentionInput changes how many snapshots each target keeps.
type RetentionInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body struct {
		Retention int `json:"retention" doc:"1 to 1000"`
		version.Given
	}
}

// RetentionOutput is the stored count.
type RetentionOutput struct {
	Body struct {
		Retention int `json:"retention"`
		version.Field
	}
}

func (s *Service) setRetention(ctx context.Context, in *RetentionInput) (*RetentionOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	n := in.Body.Retention
	if n < MinRetention || n > MaxRetention {
		return nil, apierr.Invalid(apierr.Field("body.retention", CodeInvalidRetention, "1 to 1000"))
	}
	out := &RetentionOutput{}
	out.Body.Retention = n
	out.Body.Version = version.Of(n)
	st, err := s.DB.GetBackupSettings(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	prev := DefaultRetention
	if err == nil {
		prev = retentionOf(st.Retention)
	}
	if err := version.Check(in.Body.Version, version.Of(prev)); err != nil {
		return nil, err
	}
	if prev == n {
		return out, nil
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgxTx) error {
		if err := q.SetBackupRetention(ctx, int32(n)); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionBackupRetentionUpdate, ResourceType: "backup_retention", Resource: strconv.Itoa(n),
			Detail: map[string]any{"previous_retention": prev, "retention": n},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}

// Snapshot is one snapshot pushed to one storage target.
type Snapshot struct {
	ID             string     `json:"id"`
	RunID          string     `json:"run_id" doc:"Snapshots taken together share a run"`
	Origin         string     `json:"origin" enum:"schedule,manual"`
	TargetName     string     `json:"target_name"`
	TargetKind     string     `json:"target_kind" enum:"s3,r2,webdav,local"`
	StartedAt      time.Time  `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	Status         string     `json:"status" enum:"running,success,failure"`
	Size           *int64     `json:"size,omitempty" doc:"Bytes written, on success"`
	Object         string     `json:"object,omitempty" doc:"File name at the target"`
	Encrypted      bool       `json:"encrypted" doc:"Additionally encrypted to the backup public key"`
	ErrorCode      string     `json:"error_code,omitempty" doc:"Why it failed: target_unreachable, target_denied, target_not_found, target_write_failed, snapshot_failed or interrupted"`
	PrunedAt       *time.Time `json:"pruned_at,omitempty" doc:"When retention removed the file from the target; the record stays"`
	PruneErrorCode string     `json:"prune_error_code,omitempty" doc:"Why removing the target's older snapshots after this push failed: target_unreachable, target_denied, target_not_found or target_write_failed. The push itself succeeded"`
}

func snapshotOut(r gen.BackupSnapshot) Snapshot {
	out := Snapshot{
		ID: r.ID.String(), RunID: r.RunID.String(), Origin: r.Origin, TargetName: r.TargetName, TargetKind: r.TargetKind,
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Status: r.Status, Size: r.Size, Encrypted: r.Encrypted,
		PrunedAt: r.PrunedAt,
	}
	if r.Object != nil {
		out.Object = *r.Object
	}
	if r.ErrorCode != nil {
		out.ErrorCode = *r.ErrorCode
	}
	if r.PruneErrorCode != nil {
		out.PruneErrorCode = *r.PruneErrorCode
	}
	return out
}

// SnapshotPageSize is the number of snapshots per page.
const SnapshotPageSize = 50

// ListSnapshotsInput pages through snapshots.
type ListSnapshotsInput struct {
	Org    string `path:"org" doc:"Organization slug"`
	Cursor string `query:"cursor" doc:"next_cursor from the previous page"`
}

// ListSnapshotsOutput is one page.
type ListSnapshotsOutput struct {
	Body struct {
		Snapshots  []Snapshot `json:"snapshots"`
		NextCursor string     `json:"next_cursor,omitempty"`
	}
}

func (s *Service) listSnapshots(ctx context.Context, in *ListSnapshotsInput) (*ListSnapshotsOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.View); err != nil {
		return nil, err
	}
	p := gen.ListBackupSnapshotsParams{RowLimit: SnapshotPageSize + 1}
	if in.Cursor != "" {
		t, id, ok := decodeCursor(in.Cursor)
		if !ok {
			return nil, apierr.Invalid(apierr.Field("query.cursor", "invalid", "invalid cursor"))
		}
		p.BeforeTime, p.BeforeID = &t, &id
	}
	rows, err := s.DB.ListBackupSnapshots(ctx, p)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ListSnapshotsOutput{}
	out.Body.Snapshots = make([]Snapshot, 0, len(rows))
	for i, r := range rows {
		if i == SnapshotPageSize {
			last := rows[i-1]
			out.Body.NextCursor = encodeCursor(last.StartedAt, last.ID)
			break
		}
		out.Body.Snapshots = append(out.Body.Snapshots, snapshotOut(r))
	}
	return out, nil
}

func encodeCursor(t time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(t.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

func decodeCursor(s string) (time.Time, uuid.UUID, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return time.Time{}, uuid.UUID{}, false
	}
	ts, ids, ok := strings.Cut(string(b), "|")
	if !ok {
		return time.Time{}, uuid.UUID{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}, uuid.UUID{}, false
	}
	id, err := uuid.Parse(ids)
	return t, id, err == nil
}

// StartBackupOutput identifies the run that was started.
type StartBackupOutput struct {
	Body struct {
		RunID string `json:"run_id"`
	}
}

func (s *Service) startBackup(ctx context.Context, in *OrgPath) (*StartBackupOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.Edit); err != nil {
		return nil, err
	}
	r, err := s.begin(ctx, OriginManual)
	switch {
	case errors.Is(err, errRunning):
		return nil, apierr.Conflict(CodeBackupRunning, "a snapshot is being taken")
	case errors.Is(err, errNoTarget):
		return nil, apierr.Conflict(CodeNoTarget, "add a storage target first")
	case err != nil:
		return nil, apierr.Internal(err)
	}
	// The run outlives the request but keeps its caller for the audit log,
	// and stops with the server.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := func() bool { return false }
	if s.base != nil {
		stop = context.AfterFunc(s.base, cancel)
	}
	go func() {
		defer cancel()
		defer stop()
		s.execute(runCtx, r)
	}()
	out := &StartBackupOutput{}
	out.Body.RunID = r.id.String()
	return out, nil
}

// Failure is a snapshot of the latest run that failed.
type Failure struct {
	TargetName string    `json:"target_name"`
	StartedAt  time.Time `json:"started_at"`
	ErrorCode  string    `json:"error_code"`
}

// StatusOutput tells whether the latest snapshot failed.
type StatusOutput struct {
	Body struct {
		Failed   bool      `json:"failed" doc:"Whether a snapshot of the latest finished run failed"`
		Failures []Failure `json:"failures"`
	}
}

func (s *Service) status(ctx context.Context, in *OrgPath) (*StatusOutput, error) {
	if _, err := s.access(ctx, in.Org, policy.View); err != nil {
		return nil, err
	}
	rows, err := s.DB.LatestBackupRun(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &StatusOutput{}
	out.Body.Failures = []Failure{}
	for _, r := range rows {
		if r.Status != StatusFailure {
			continue
		}
		f := Failure{TargetName: r.TargetName, StartedAt: r.StartedAt}
		if r.ErrorCode != nil {
			f.ErrorCode = *r.ErrorCode
		}
		out.Body.Failures = append(out.Body.Failures, f)
	}
	out.Body.Failed = len(out.Body.Failures) > 0
	return out, nil
}
