package devicelogin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
)

// New builds the service on PostgreSQL and Redis.
func New(d *db.DB, rdb *redis.Client, log *slog.Logger, publicURL string) *Service {
	s := &Service{Log: log, PublicURL: publicURL, Requests: &redisRequests{rdb: rdb}}
	if d != nil {
		s.Accounts = &dbAccounts{d: d}
		s.Audit = func(ctx context.Context, e audit.Event) { recordInOrgs(ctx, d, log, e) }
	}
	return s
}

// recordInOrgs writes an event of a user's command-line login into the audit
// log of each organization the user belongs to, where organization
// administrators and auditors search it. A user of no organization gets one
// record of the instance.
func recordInOrgs(ctx context.Context, d *db.DB, log *slog.Logger, e audit.Event) {
	var orgs []gen.ListUserOrgsRow
	if p := auth.FromContext(ctx); p != nil {
		rows, err := d.ListUserOrgs(ctx, p.UserID)
		if err != nil {
			log.WarnContext(ctx, "list the organizations of a command-line login", "err", err)
		}
		orgs = rows
	}
	if len(orgs) == 0 {
		audit.RecordBestEffort(ctx, d.Queries, log, e)
		return
	}
	for _, o := range orgs {
		e.OrgID = &o.ID
		audit.RecordBestEffort(ctx, d.Queries, log, e)
	}
}

// redisRequests keeps requests in Redis:
//
//	envark:cli-request:<device hash>   the request, as JSON
//	envark:cli-code:<user code>        the device hash
//	envark:cli-decision:<device hash>  the answer, set once
//	envark:cli-claimed:<device hash>   set once the token was handed out
//	envark:cli-poll:<device hash>      present while the device must wait
//	envark:cli-limit:<key>             attempt counters
type redisRequests struct{ rdb *redis.Client }

func requestKey(dh string) string  { return "envark:cli-request:" + dh }
func userCodeKey(uc string) string { return "envark:cli-code:" + uc }
func decisionKey(dh string) string { return "envark:cli-decision:" + dh }
func claimedKey(dh string) string  { return "envark:cli-claimed:" + dh }
func pollKey(dh string) string     { return "envark:cli-poll:" + dh }
func limitKey(k string) string     { return "envark:cli-limit:" + k }

func (r *redisRequests) Add(ctx context.Context, req Request) error {
	ttl := time.Until(req.keepUntil())
	ok, err := r.rdb.SetNX(ctx, userCodeKey(req.UserCode), req.DeviceHash, ttl).Result()
	if err != nil {
		return err
	}
	if !ok {
		return errCodeTaken
	}
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return r.rdb.Set(ctx, requestKey(req.DeviceHash), b, ttl).Err()
}

func (r *redisRequests) ByDevice(ctx context.Context, dh string) (Request, error) {
	var req Request
	vals, err := r.rdb.MGet(ctx, requestKey(dh), decisionKey(dh)).Result()
	if err != nil {
		return req, err
	}
	raw, ok := vals[0].(string)
	if !ok || json.Unmarshal([]byte(raw), &req) != nil {
		return req, errNoRequest
	}
	if s, ok := vals[1].(string); ok {
		var d Decision
		if json.Unmarshal([]byte(s), &d) == nil {
			req.Decision = &d
		}
	}
	return req, nil
}

func (r *redisRequests) ByUserCode(ctx context.Context, uc string) (Request, error) {
	dh, err := r.rdb.Get(ctx, userCodeKey(uc)).Result()
	if errors.Is(err, redis.Nil) {
		return Request{}, errNoRequest
	}
	if err != nil {
		return Request{}, err
	}
	return r.ByDevice(ctx, dh)
}

func (r *redisRequests) Decide(ctx context.Context, req Request, d Decision) (bool, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return false, err
	}
	return r.rdb.SetNX(ctx, decisionKey(req.DeviceHash), b, time.Until(req.keepUntil())).Result()
}

func (r *redisRequests) Claim(ctx context.Context, req Request) (bool, error) {
	return r.rdb.SetNX(ctx, claimedKey(req.DeviceHash), 1, time.Until(req.keepUntil())).Result()
}

func (r *redisRequests) PollDue(ctx context.Context, dh string, interval time.Duration) (bool, error) {
	return r.rdb.SetNX(ctx, pollKey(dh), 1, interval).Result()
}

func (r *redisRequests) Hit(ctx context.Context, key string, window time.Duration) (int, error) {
	pipe := r.rdb.TxPipeline()
	incr := pipe.Incr(ctx, limitKey(key))
	pipe.ExpireNX(ctx, limitKey(key), window)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return int(incr.Val()), nil
}

func (r *redisRequests) Count(ctx context.Context, key string) (int, error) {
	n, err := r.rdb.Get(ctx, limitKey(key)).Int()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return n, err
}

// dbAccounts reads users and stores tokens in PostgreSQL.
type dbAccounts struct{ d *db.DB }

func (a *dbAccounts) User(ctx context.Context, id uuid.UUID) (Account, error) {
	u, err := a.d.GetUserByID(ctx, id)
	if err != nil {
		return Account{}, err
	}
	return Account{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Disabled: u.DisabledAt != nil}, nil
}

func (a *dbAccounts) Orgs(ctx context.Context, userID uuid.UUID) ([]identity.OrgRef, error) {
	rows, err := a.d.ListUserOrgs(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]identity.OrgRef, 0, len(rows))
	for _, o := range rows {
		out = append(out, identity.OrgRef{Slug: o.Slug, Name: o.Name})
	}
	return out, nil
}

func (a *dbAccounts) CreateToken(ctx context.Context, t Token, hash []byte) error {
	return a.d.CreateCLIToken(ctx, gen.CreateCLITokenParams{ID: t.ID, UserID: t.UserID, TokenHash: hash, DeviceName: t.DeviceName})
}

func (a *dbAccounts) TokenByHash(ctx context.Context, hash []byte) (TokenOwner, error) {
	r, err := a.d.GetCLITokenByHash(ctx, hash)
	if db.IsNotFound(err) {
		return TokenOwner{}, errNoToken
	}
	if err != nil {
		return TokenOwner{}, err
	}
	return TokenOwner{
		Token:    Token{ID: r.ID, UserID: r.UserID, DeviceName: r.DeviceName, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt},
		Username: r.Username, DisplayName: r.DisplayName, IsInstanceAdmin: r.IsInstanceAdmin,
		DisabledAt: r.DisabledAt, PasswordChangedAt: r.PasswordChangedAt,
	}, nil
}

func (a *dbAccounts) TouchToken(ctx context.Context, id uuid.UUID) error {
	return a.d.TouchCLIToken(ctx, id)
}

func (a *dbAccounts) Tokens(ctx context.Context, userID uuid.UUID) ([]Token, error) {
	rows, err := a.d.ListUserCLITokens(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Token, 0, len(rows))
	for _, r := range rows {
		out = append(out, Token{ID: r.ID, UserID: userID, DeviceName: r.DeviceName, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt})
	}
	return out, nil
}

func (a *dbAccounts) DeleteToken(ctx context.Context, id, userID uuid.UUID) (string, error) {
	name, err := a.d.DeleteUserCLIToken(ctx, gen.DeleteUserCLITokenParams{ID: id, UserID: userID})
	if db.IsNotFound(err) {
		return "", errNoToken
	}
	return name, err
}
