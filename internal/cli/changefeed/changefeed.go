// Package changefeed tells envarkd, within seconds, that an environment it
// can read has changed, so it can refetch the environment and rewrite the
// linked .env.
//
// Every committed change to keys is appended to a Redis stream and published
// on a Redis channel in one atomic step. Each server replica subscribes to the
// channel once and fans events out to its own Server-Sent Events clients,
// filtered by each client's path policies. The stream keeps recent events, so
// a client that reconnects with Last-Event-ID gets what it missed, and a
// replica whose subscription dropped catches up the same way. Events name the
// project, environment and keys; they never carry values.
package changefeed

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

// Redis names.
const (
	streamKey   = "envark:changes"
	channelName = "envark:changes:live"
	// streamLen is roughly how many events the stream keeps for resuming.
	streamLen = 10000
)

// Feed publishes key changes and streams them to clients.
type Feed struct {
	Redis  *redis.Client
	DB     *db.DB
	Access *policy.Loader
	Log    *slog.Logger
	// Recheck authenticates the caller of a running stream again. A stream
	// ends at the next heartbeat after its login, token or membership stops
	// working; when nil, only the path policies are reloaded.
	Recheck func(huma.Context) (*auth.Principal, error)

	hub *hub
}

// New builds a feed. Nothing connects until the first publish or stream.
func New(rdb *redis.Client, d *db.DB, access *policy.Loader, log *slog.Logger) *Feed {
	f := &Feed{Redis: rdb, DB: d, Access: access, Log: log}
	f.hub = newHub(&redisSource{rdb: rdb}, log)
	return f
}

// record is an event as stored in Redis.
type record struct {
	Org       uuid.UUID   `json:"o"`
	ProjectID uuid.UUID   `json:"pid"`
	Project   string      `json:"p"`
	Env       string      `json:"e"`
	Keys      [][2]string `json:"k,omitempty"`
	Deleted   bool        `json:"d,omitempty"`
	At        time.Time   `json:"t"`
}

// event is a record with its stream id, which orders events and lets
// clients resume after it.
type event struct {
	ID string
	record
}

// publishScript appends to the stream and publishes the new entry in one
// step, so replicas receive events in stream order.
var publishScript = redis.NewScript(`
local id = redis.call('XADD', KEYS[1], 'MAXLEN', '~', ARGV[2], '*', 'r', ARGV[1])
redis.call('PUBLISH', KEYS[2], id .. ' ' .. ARGV[1])
return id
`)

// KeysChanged implements secrets.ChangeNotifier. It also announces the keys
// elsewhere in the organization whose values reference a changed key. Errors
// are logged: the change itself has committed.
func (f *Feed) KeysChanged(ctx context.Context, c secrets.KeyChanges) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	now := time.Now()
	recs := []record{recordOf(c, now)}
	if !c.Deleted && f.DB != nil {
		refs, err := f.referrers(ctx, c, now)
		if err != nil {
			f.Log.WarnContext(ctx, "find references to changed keys", "err", err)
		}
		recs = append(recs, refs...)
	}
	for _, r := range recs {
		if err := f.publish(ctx, r); err != nil {
			f.Log.ErrorContext(ctx, "publish key change", "project", r.Project, "environment", r.Env, "err", err)
		}
	}
}

func recordOf(c secrets.KeyChanges, now time.Time) record {
	r := record{Org: c.OrgID, ProjectID: c.ProjectID, Project: c.Project, Env: c.Environment, Deleted: c.Deleted, At: now}
	seen := map[[2]string]bool{}
	for _, k := range c.Keys {
		fk := [2]string{k.Folder, k.Key}
		if !seen[fk] {
			seen[fk] = true
			r.Keys = append(r.Keys, fk)
		}
	}
	return r
}

// referrers builds one record per environment holding keys that reference a
// changed key: their values changed too.
func (f *Feed) referrers(ctx context.Context, c secrets.KeyChanges, now time.Time) ([]record, error) {
	ids := make([]uuid.UUID, 0, len(c.Keys))
	for _, k := range c.Keys {
		ids = append(ids, k.SecretID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := f.DB.ListReferrers(ctx, ids)
	if err != nil {
		return nil, err
	}
	type envKey struct {
		project uuid.UUID
		env     string
	}
	byEnv := map[envKey]*secrets.KeyChanges{}
	var order []envKey
	for _, r := range rows {
		k := envKey{r.ProjectID, r.EnvironmentName}
		kc, ok := byEnv[k]
		if !ok {
			kc = &secrets.KeyChanges{OrgID: c.OrgID, ProjectID: r.ProjectID, Project: r.ProjectName, Environment: r.EnvironmentName}
			byEnv[k] = kc
			order = append(order, k)
		}
		kc.Keys = append(kc.Keys, secrets.ChangedKey{SecretID: r.ID, Folder: r.FolderPath, Key: r.Key})
	}
	out := make([]record, 0, len(order))
	for _, k := range order {
		out = append(out, recordOf(*byEnv[k], now))
	}
	return out, nil
}

func (f *Feed) publish(ctx context.Context, r record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return publishScript.Run(ctx, f.Redis, []string{streamKey, channelName}, string(b), streamLen).Err()
}
