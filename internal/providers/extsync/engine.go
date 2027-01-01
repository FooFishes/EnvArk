// Package extsync keeps external platforms in step with environments and
// folders of EnvArk (外部同步).
//
// A change to keys marks every target whose scope covers them as due. A
// worker takes due targets one at a time, reads every key in scope as the
// server, and compares each value with a keyed digest of what it pushed
// last: changed and new keys are pushed, keys that EnvArk pushed and that
// left the scope are deleted, and nothing else at the platform is touched.
// A run that fails is retried with growing delays.
package extsync

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

// Timing of the worker.
const (
	// gatherDelay lets nearby changes (a batch save, a rollback) land in one run.
	gatherDelay = 3 * time.Second
	// lease is how long a worker holds a target; a crashed worker's target is
	// taken over after it.
	lease = 10 * time.Minute
	// poll is how often an idle worker looks for due targets.
	poll = time.Second
	// runTimeout bounds one run.
	runTimeout = 5 * time.Minute
)

// RetryAfter returns how long to wait after the given number of failed runs
// in a row: 1 minute, doubling up to 1 hour.
func RetryAfter(failures int) time.Duration {
	d := time.Minute
	for i := 1; i < failures && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

// Reasons a key is left out of a run.
const (
	SkipDuplicate = "duplicate_name"
	SkipBrokenRef = "ref_invalid"
	// Provider reasons (name_invalid, name_reserved, value_too_large) and
	// providers.ReasonRejected are used as they are.
)

// CodeKeysSkipped is the error code of a run that pushed everything it could
// but left some keys out. Retrying would not help, so it waits for the next change.
const CodeKeysSkipped = "keys_skipped"

// SyncSkipped is a key left out of a run.
type SyncSkipped struct {
	Folder string `json:"folder"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// GitHubApp is the GitHub App of the instance (internal/providers/githubapp).
type GitHubApp interface {
	// Repository returns the name of a repository connected to org.
	Repository(ctx context.Context, org uuid.UUID, id int64) (name string, ok bool, err error)
	// Token returns a short-lived token for the secrets of a repository, or
	// of its deployment environments.
	Token(ctx context.Context, org uuid.UUID, repository int64, environment bool) (string, error)
	APIURL() string
}

// Service runs targets and serves the endpoints.
type Service struct {
	DB        *db.DB
	Keys      *seal.Keyring
	Access    *policy.Loader
	Secrets   *secrets.Service
	Providers providers.Registry
	Log       *slog.Logger
	// GitHub hands out tokens of the instance's GitHub App.
	GitHub GitHubApp
	// Now is replaced by tests.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// KeysChanged implements secrets.ChangeNotifier: targets covering the changed
// keys, or keys elsewhere that reference them, become due.
func (s *Service) KeysChanged(ctx context.Context, c secrets.KeyChanges) {
	if c.Deleted || len(c.Keys) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.markDirty(ctx, c.ProjectID, c.Environment, c.Keys)
	ids := make([]uuid.UUID, 0, len(c.Keys))
	for _, k := range c.Keys {
		ids = append(ids, k.SecretID)
	}
	refs, err := s.DB.ListReferrers(ctx, ids)
	if err != nil {
		s.Log.WarnContext(ctx, "find references to changed keys for sync", "err", err)
		return
	}
	type envKey struct {
		project uuid.UUID
		env     string
	}
	byEnv := map[envKey][]secrets.ChangedKey{}
	for _, r := range refs {
		k := envKey{r.ProjectID, r.EnvironmentName}
		byEnv[k] = append(byEnv[k], secrets.ChangedKey{SecretID: r.ID, Folder: r.FolderPath, Key: r.Key})
	}
	for k, keys := range byEnv {
		s.markDirty(ctx, k.project, k.env, keys)
	}
}

func (s *Service) markDirty(ctx context.Context, project uuid.UUID, env string, keys []secrets.ChangedKey) {
	folders := make([]string, 0, len(keys))
	for _, k := range keys {
		if !slices.Contains(folders, k.Folder) {
			folders = append(folders, k.Folder)
		}
	}
	_, err := s.DB.MarkSyncTargetsDirty(ctx, gen.MarkSyncTargetsDirtyParams{
		DelaySeconds: gatherDelay.Seconds(), ProjectID: project, Environment: env, Folders: folders,
	})
	if err != nil {
		s.Log.ErrorContext(ctx, "mark sync targets due", "environment", env, "err", err)
	}
}

// Run takes due targets until ctx ends.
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

// RunDue runs every target that is due now, one after another, and returns
// how many ran. While the server is sealed nothing is claimed: due targets
// wait, without failing, until the server is unsealed.
func (s *Service) RunDue(ctx context.Context) int {
	n := 0
	for ctx.Err() == nil && !s.Keys.Sealed() {
		claim, err := s.DB.ClaimDueSyncTarget(ctx, lease.Seconds())
		if db.IsNotFound(err) {
			return n
		}
		if err != nil {
			if ctx.Err() == nil {
				s.Log.ErrorContext(ctx, "claim sync target", "err", err)
			}
			return n
		}
		s.RunTarget(ctx, claim.ID, claim.StartedAt, claim.PushAll)
		n++
	}
	return n
}

// Result is the outcome of one run.
type Result struct {
	Pushed  []string
	Deleted []string
	Skipped []SyncSkipped
	// Err ends the run early: the platform could not be reached or refused
	// the credential. Keys handled before it stay recorded.
	Err error
}

// RunTarget runs one claimed target and records the outcome. started is
// when it was claimed, by the database clock; pushAll pushes every key even
// when its value did not change.
func (s *Service) RunTarget(ctx context.Context, id uuid.UUID, started time.Time, pushAll bool) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	t, err := s.DB.GetSyncTargetByID(ctx, id)
	if db.IsNotFound(err) {
		return
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "load sync target", "target", id, "err", err)
		return
	}
	res := s.sync(ctx, t, pushAll)
	s.finish(ctx, t, started, res)
}

func (s *Service) finish(ctx context.Context, t gen.GetSyncTargetByIDRow, started time.Time, res Result) {
	// Record the outcome even when the run's context ran out.
	ctx = context.WithoutCancel(ctx)
	p := gen.FinishSyncRunParams{ID: t.ID, StartedAt: started, Status: "success", Skipped: json.RawMessage(`[]`)}
	if len(res.Skipped) > 0 {
		p.Skipped, _ = json.Marshal(res.Skipped)
		p.Status, p.ErrorCode = "failure", ptr(CodeKeysSkipped)
	}
	if res.Err != nil {
		reason := providers.ReasonOf(res.Err)
		p.Status, p.ErrorCode, p.Error = "failure", &reason, ptr(providers.DetailOf(res.Err))
		p.RetrySeconds = ptr(RetryAfter(int(t.Failures) + 1).Seconds())
		s.Log.WarnContext(ctx, "sync run failed", "target", t.Name, "reason", reason, "err", res.Err)
	}
	if err := s.DB.FinishSyncRun(ctx, p); err != nil {
		s.Log.ErrorContext(ctx, "record sync run", "target", t.Name, "err", err)
	}
	if len(res.Pushed) == 0 && len(res.Deleted) == 0 && res.Err == nil {
		return
	}
	detail := map[string]any{"provider": t.Provider, "pushed": nonNil(res.Pushed), "deleted": nonNil(res.Deleted)}
	result := audit.ResultSuccess
	if res.Err != nil {
		result = audit.ResultFailure
		detail["error_code"] = providers.ReasonOf(res.Err)
	}
	audit.RecordBestEffort(ctx, s.DB.Queries, s.Log, audit.Event{
		OrgID: &t.OrgID, Action: audit.ActionSyncPush, ResourceType: "sync_target", Resource: t.Name,
		Result: result, Detail: detail,
	})
}

// sync pushes what changed and deletes what left the scope.
func (s *Service) sync(ctx context.Context, t gen.GetSyncTargetByIDRow, pushAll bool) Result {
	prov, ok := s.Providers[t.Provider]
	if !ok {
		return Result{Err: providers.Fail(providers.ReasonFailed, fmt.Errorf("provider %s is not available", t.Provider))}
	}
	org, err := s.DB.GetOrgByID(ctx, t.OrgID)
	if err != nil {
		return Result{Err: err}
	}
	orgKey, err := s.Keys.UnwrapOrgKey(org.ID, org.MasterKey)
	if err != nil {
		return Result{Err: err}
	}
	cred, err := OpenCredential(orgKey, t.ID, t.Credential)
	if err != nil {
		return Result{Err: err}
	}
	pusher, err := s.pusher(ctx, t.OrgID, prov, t.Config, cred)
	if err != nil {
		return Result{Err: err}
	}
	values, err := s.Secrets.ScopeValues(ctx, t.ProjectID, t.EnvironmentID, t.FolderPath)
	if err != nil {
		return Result{Err: err}
	}
	pushedRows, err := s.DB.ListSyncPushed(ctx, t.ID)
	if err != nil {
		return Result{Err: err}
	}
	pushed := make(map[string][]byte, len(pushedRows))
	for _, r := range pushedRows {
		pushed[r.Name] = r.Digest
	}
	plan := Plan(prov, values)
	dk := digestKey(orgKey)
	res := Result{Skipped: plan.Skipped}
	for _, v := range plan.Push {
		d := digest(dk, t.ID, v)
		if !pushAll && hmac.Equal(d, pushed[v.Name]) {
			continue
		}
		if err := pusher.Put(ctx, v); err != nil {
			if providers.ReasonOf(err) == providers.ReasonRejected {
				res.Skipped = append(res.Skipped, SyncSkipped{Folder: plan.Folder[v.Name], Key: v.Name, Reason: providers.ReasonRejected})
				continue
			}
			res.Err = err
			return res
		}
		if err := s.DB.UpsertSyncPushed(ctx, gen.UpsertSyncPushedParams{TargetID: t.ID, Name: v.Name, Digest: d}); err != nil {
			res.Err = err
			return res
		}
		res.Pushed = append(res.Pushed, v.Name)
	}
	for _, r := range pushedRows {
		if plan.Keep[r.Name] {
			continue
		}
		if err := pusher.Delete(ctx, r.Name); err != nil {
			res.Err = err
			return res
		}
		if err := s.DB.DeleteSyncPushed(ctx, gen.DeleteSyncPushedParams{TargetID: t.ID, Name: r.Name}); err != nil {
			res.Err = err
			return res
		}
		res.Deleted = append(res.Deleted, r.Name)
	}
	return res
}

// appConfig returns the settings of a GitHub target that pushes with the
// GitHub App.
func appConfig(provider string, raw json.RawMessage) (providers.GitHubConfig, bool) {
	var c providers.GitHubConfig
	if provider != (providers.GitHub{}).Kind() || json.Unmarshal(raw, &c) != nil {
		return c, false
	}
	return c, c.Auth == providers.GitHubAuthApp
}

// pusher opens the platform with the credential, or with a token of the
// GitHub App where the target is set to use it.
func (s *Service) pusher(ctx context.Context, org uuid.UUID, prov providers.Provider, cfg json.RawMessage, cred string) (providers.Pusher, error) {
	if c, ok := appConfig(prov.Kind(), cfg); ok {
		token, err := s.GitHub.Token(ctx, org, c.RepositoryID, c.Environment != "")
		if err != nil {
			return nil, err
		}
		c.APIURL = s.GitHub.APIURL()
		if cfg, err = json.Marshal(c); err != nil {
			return nil, err
		}
		cred = token
	}
	return prov.Open(cfg, cred)
}

// PlanResult is what a run should do with the keys in scope.
type PlanResult struct {
	// Push lists the keys to bring up to date, in name order.
	Push []providers.Value
	// Keep names every key that must not be deleted at the platform: the
	// keys pushed and the keys skipped, which keep their last pushed value.
	Keep map[string]bool
	// Folder of each key by name, for reporting.
	Folder  map[string]string
	Skipped []SyncSkipped
}

// Plan decides which keys go to the platform. Keys carry their bare name; a
// name found in more than one folder of the scope is left out everywhere,
// since the platform cannot hold both.
func Plan(prov providers.Provider, values []secrets.ScopeValue) PlanResult {
	out := PlanResult{Keep: map[string]bool{}, Folder: map[string]string{}}
	count := map[string]int{}
	for _, v := range values {
		count[v.Key]++
	}
	for _, v := range values {
		out.Keep[v.Key] = true
		out.Folder[v.Key] = v.Folder
		skip := func(reason string) {
			out.Skipped = append(out.Skipped, SyncSkipped{Folder: v.Folder, Key: v.Key, Reason: reason})
		}
		if count[v.Key] > 1 {
			skip(SkipDuplicate)
			continue
		}
		if r := prov.CheckName(v.Key); r != "" {
			skip(r)
			continue
		}
		if v.Problem != "" {
			skip(SkipBrokenRef)
			continue
		}
		pv := providers.Value{Name: v.Key, Data: v.Plain, File: v.ValueType == secrets.TypeFile, FileName: v.FileName}
		if r := prov.CheckValue(pv); r != "" {
			skip(r)
			continue
		}
		out.Push = append(out.Push, pv)
	}
	sort.Slice(out.Push, func(i, j int) bool { return out.Push[i].Name < out.Push[j].Name })
	return out
}

// digestKey derives the key of value digests from the organization key, so
// stored digests reveal nothing about values without it.
func digestKey(orgKey crypto.Key) []byte {
	m := hmac.New(sha256.New, orgKey[:])
	m.Write([]byte("envark/sync-digest/v1"))
	return m.Sum(nil)
}

// digest covers everything that reaches the platform, so a change of type or
// file name is pushed as well.
func digest(key []byte, target uuid.UUID, v providers.Value) []byte {
	m := hmac.New(sha256.New, key)
	kind := "text"
	if v.File {
		kind = "file"
	}
	for _, part := range [][]byte{target[:], []byte(v.Name), []byte(kind), []byte(v.FileName), v.Data} {
		var n [8]byte
		for i, l := 0, len(part); i < 8; i++ {
			n[i] = byte(l >> (8 * i))
		}
		m.Write(n[:])
		m.Write(part)
	}
	return m.Sum(nil)
}

func credentialAAD(id uuid.UUID) []byte { return []byte("envark/sync-credential/v1:" + id.String()) }

// SealCredential encrypts a platform credential with the organization key.
func SealCredential(orgKey crypto.Key, id uuid.UUID, credential string) []byte {
	if credential == "" {
		return nil
	}
	return crypto.Seal(orgKey, []byte(credential), credentialAAD(id))
}

// OpenCredential decrypts a stored platform credential.
func OpenCredential(orgKey crypto.Key, id uuid.UUID, sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	b, err := crypto.Open(orgKey, sealed, credentialAAD(id))
	if err != nil {
		return "", errors.New("open the platform credential")
	}
	return string(b), nil
}

func ptr[T any](v T) *T { return &v }

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
