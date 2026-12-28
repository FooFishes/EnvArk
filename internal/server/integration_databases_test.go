package server

// End-to-end test of database connections, automatic rotation and dynamic
// credentials against real PostgreSQL and Redis: the test database itself
// and the test Redis are the managed databases. It skips without
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/providers/databases"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/testenv"
)

type dbRotation struct {
	ID            string     `json:"id"`
	Key           string     `json:"key"`
	Username      string     `json:"username"`
	PeriodDays    int        `json:"period_days"`
	NextAt        time.Time  `json:"next_at"`
	LastRotatedAt *time.Time `json:"last_rotated_at"`
	Status        string     `json:"status"`
}

type dbCredential struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Password string `json:"password"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Status   string `json:"status"`
	Can      struct {
		Revoke bool `json:"revoke"`
	} `json:"can"`
}

func (c *client) envValue(env, key string) string {
	c.t.Helper()
	var values struct {
		Values []struct {
			Key   string  `json:"key"`
			Value *string `json:"value"`
		} `json:"values"`
	}
	c.must("POST", env+"/values", map[string]any{}, &values)
	for _, v := range values.Values {
		if v.Key == key && v.Value != nil {
			return *v.Value
		}
	}
	c.t.Fatalf("no value for %s", key)
	return ""
}

func (c *client) credentials(o string) []dbCredential {
	c.t.Helper()
	var out struct {
		Credentials []dbCredential `json:"credentials"`
	}
	c.must("GET", o+"/databases/credentials", nil, &out)
	return out.Credentials
}

func pgLogin(t *testing.T, base *url.URL, user, pw string) error {
	t.Helper()
	u := *base
	u.User = url.UserPassword(user, pw)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		return err
	}
	return conn.Close(ctx)
}

func TestIntegrationDatabases(t *testing.T) {
	t.Parallel()
	srv, d := testServerDeps(t)
	admin := setupBackupAdmin(t, srv)
	c, o := admin.c, admin.o
	ctx := context.Background()
	worker := &databases.Service{DB: d.DB, Keys: d.Keys, Secrets: NotifyingSecrets(d), Log: d.Log}
	target, _ := url.Parse(testenv.Get(t).DatabaseURL)
	port, _ := strconv.Atoi(target.Port())
	adminPW, _ := target.User.Password()

	// The managed database: an application account and a read-only group.
	app, group := dbcred.NewUsername(), dbcred.NewUsername()
	if _, err := d.DB.Pool.Exec(ctx, "create role "+app+" login password 'initial-pw'; create role "+group+" nologin"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.DB.Pool.Exec(context.Background(), "drop role if exists "+app)
		_, _ = d.DB.Pool.Exec(context.Background(), "drop role if exists "+group)
	})

	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	prod := o + "/projects/web/environments/prod"
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "DB_PASSWORD", "value_type": "text", "value": "initial-pw"},
		{"op": "create", "folder": "/", "key": "NOTES", "value_type": "multiline", "value": "a\nb"},
	}}, nil)

	dbs := o + "/projects/web/databases"
	conn := map[string]any{
		"name": "main", "kind": "postgres", "host": target.Hostname(), "port": port,
		"database": strings.TrimPrefix(target.Path, "/"), "username": target.User.Username(), "password": adminPW,
		"grant_roles": []string{group},
	}
	// 测试连接: a wrong password is denied, the right one passes.
	// The test body names a connection only when changing one.
	fresh := map[string]any{}
	for k, v := range conn {
		if k != "name" {
			fresh[k] = v
		}
	}
	c.must("POST", dbs+"/test", fresh, nil)
	fresh["password"] = "wrong"
	c.expect(http.StatusUnprocessableEntity, "platform_denied", "POST", dbs+"/test", fresh)
	var created struct {
		Name     string `json:"name"`
		Username string `json:"username"`
		Dynamic  bool   `json:"dynamic"`
		Can      struct{ Manage, Request bool }
	}
	c.must("POST", dbs, conn, &created)
	if created.Name != "main" || !created.Dynamic || !created.Can.Manage || !created.Can.Request || created.Username != target.User.Username() {
		t.Fatalf("created %+v", created)
	}
	c.expect(http.StatusConflict, "name_taken", "POST", dbs, conn)
	// With the name, an empty password tests the stored one.
	c.must("POST", dbs+"/test", map[string]any{"name": "main", "kind": "postgres", "host": target.Hostname(), "port": port, "database": conn["database"], "username": conn["username"]}, nil)
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.grant_acl", "invalid_setting", "POST", dbs, map[string]any{"name": "cache", "kind": "redis", "host": "localhost", "grant_acl": "on ~*"})

	// Rotation: the first rotation happens right away.
	rot := dbs + "/main/rotations"
	c.expect(http.StatusUnprocessableEntity, "platform_not_found", "POST", rot, map[string]any{"username": "envark_no_such_role", "environment": "prod", "key": "DB_PASSWORD"})
	c.expect(http.StatusConflict, "key_not_text", "POST", rot, map[string]any{"username": app, "environment": "prod", "key": "NOTES"})
	c.expect(http.StatusNotFound, "key_not_found", "POST", rot, map[string]any{"username": app, "environment": "prod", "key": "MISSING"})
	var r dbRotation
	c.must("POST", rot, map[string]any{"username": app, "environment": "prod", "key": "DB_PASSWORD"}, &r)
	if r.PeriodDays != 30 || r.Status != "success" || r.LastRotatedAt == nil || r.NextAt.Before(time.Now().Add(29*24*time.Hour)) {
		t.Fatalf("rotation %+v", r)
	}
	c.expect(http.StatusConflict, "rotation_exists", "POST", rot, map[string]any{"username": app, "environment": "prod", "key": "DB_PASSWORD"})
	pw1 := c.envValue(prod, "DB_PASSWORD")
	if len(pw1) != 32 || pgLogin(t, target, app, pw1) != nil || pgLogin(t, target, app, "initial-pw") == nil {
		t.Fatalf("after the first rotation the key holds %q", pw1)
	}

	// The rotated key cannot be edited by hand; history names the automatic rotation.
	var view envView
	c.must("GET", prod, nil, &view)
	id, version := view.secret("DB_PASSWORD")
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.changes[0].secret_id", "secret_rotated", "POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": id, "expected_version": version, "value_type": "text", "value": "mine"},
	}})
	var history struct {
		Entries []struct {
			Kind string `json:"kind"`
			By   string `json:"by"`
		} `json:"entries"`
	}
	c.must("GET", prod+"/history", nil, &history)
	if history.Entries[0].Kind != "rotation" || history.Entries[0].By != "Automatic rotation" {
		t.Fatalf("history %+v", history.Entries[0])
	}
	c.expect(http.StatusConflict, "rotations_bound", "DELETE", prod, nil)
	c.expect(http.StatusConflict, "databases_bound", "DELETE", o+"/projects/web", nil)

	// 立即轮换, and the worker rotating a due rotation.
	c.must("POST", o+"/databases/rotations/"+r.ID+"/run", nil, &r)
	pw2 := c.envValue(prod, "DB_PASSWORD")
	if pw2 == pw1 || pgLogin(t, target, app, pw2) != nil {
		t.Fatal("rotate now did not change the password")
	}
	if _, err := d.DB.Pool.Exec(ctx, "update db_rotations set next_at = now()"); err != nil {
		t.Fatal(err)
	}
	// A sealed server leaves the due rotation alone, without failing it.
	sealed := &databases.Service{DB: d.DB, Keys: seal.NewSealedKeyring(), Secrets: NotifyingSecrets(d), Log: d.Log}
	if n := sealed.RunDue(ctx); n != 0 {
		t.Fatalf("a sealed server handled %d", n)
	}
	if n := worker.RunDue(ctx); n != 1 {
		t.Fatalf("worker handled %d", n)
	}
	pw3 := c.envValue(prod, "DB_PASSWORD")
	if pw3 == pw2 || pgLogin(t, target, app, pw3) != nil {
		t.Fatal("the worker did not rotate")
	}

	// The database takes the new password but saving it to the key fails;
	// the retry saves it without changing the password in the database
	// again, even when the database cannot be reached by then.
	if _, err := d.DB.Pool.Exec(ctx, "update secrets set deleted_at = now() where key = 'DB_PASSWORD'; update db_rotations set next_at = now()"); err != nil {
		t.Fatal(err)
	}
	worker.RunDue(ctx)
	var pendingSet bool
	if err := d.DB.Pool.QueryRow(ctx, "select pending_set from db_rotations where id = $1", r.ID).Scan(&pendingSet); err != nil || !pendingSet {
		t.Fatalf("pending password set in the database: %v %v", pendingSet, err)
	}
	if _, err := d.DB.Pool.Exec(ctx, "update secrets set deleted_at = null where key = 'DB_PASSWORD'; update databases set host = '127.0.0.1', port = 1; update db_rotations set next_at = now()"); err != nil {
		t.Fatal(err)
	}
	worker.RunDue(ctx)
	pw4 := c.envValue(prod, "DB_PASSWORD")
	if pw4 == pw3 || pgLogin(t, target, app, pw4) != nil {
		t.Fatalf("after the retry the key holds %q, which the database does not take", pw4)
	}
	if _, err := d.DB.Pool.Exec(ctx, "update databases set host = $1, port = $2", target.Hostname(), port); err != nil {
		t.Fatal(err)
	}
	pw3 = pw4
	c.must("PATCH", o+"/databases/rotations/"+r.ID, map[string]any{"period_days": 7}, &r)
	if r.PeriodDays != 7 || r.NextAt.After(time.Now().Add(8*24*time.Hour)) {
		t.Fatalf("period change %+v", r)
	}

	// Dynamic credentials: a temporary member of the group, dropped when revoked.
	bobID, bob := addUser(srv, c, admin.org, "bob")
	bob.expect(http.StatusNotFound, "project_not_found", "POST", dbs+"/main/credentials", nil)
	c.must("POST", o+"/policies", map[string]any{"subject_type": "user", "subject_id": bobID, "project": "web", "scope": "db:main", "actions": []string{"creds"}}, nil)
	var cred dbCredential
	bob.must("POST", dbs+"/main/credentials", nil, &cred)
	if !strings.HasPrefix(cred.Username, "envark_") || len(cred.Password) != 32 || cred.Status != "active" || !cred.Can.Revoke {
		t.Fatalf("credential %+v", cred)
	}
	if err := pgLogin(t, target, cred.Username, cred.Password); err != nil {
		t.Fatalf("temporary account: %v", err)
	}
	var member bool
	if err := d.DB.Pool.QueryRow(ctx, "select pg_has_role($1, $2, 'member')", cred.Username, group).Scan(&member); err != nil || !member {
		t.Fatalf("temporary account not in the group: %v", err)
	}
	// bob only requests: he does not see the administrator account or manage rotations.
	var seen struct {
		Username string `json:"username"`
	}
	bob.must("GET", dbs+"/main", nil, &seen)
	if seen.Username != "" {
		t.Fatal("bob sees the administrator account")
	}
	bob.expect(http.StatusForbidden, "forbidden", "POST", o+"/databases/rotations/"+r.ID+"/run", nil)
	if got := c.credentials(o); len(got) != 1 || got[0].Username != cred.Username {
		t.Fatalf("alice lists %+v", got)
	}
	c.expect(http.StatusConflict, "database_in_use", "DELETE", dbs+"/main", nil)
	bob.must("DELETE", o+"/databases/credentials/"+cred.ID, nil, nil)
	if pgLogin(t, target, cred.Username, cred.Password) == nil {
		t.Fatal("revoked account still logs in")
	}
	if got := bob.credentials(o); len(got) != 0 {
		t.Fatalf("after revoking %+v", got)
	}

	// An expired account is dropped by the worker.
	bob.must("POST", dbs+"/main/credentials", nil, &cred)
	if _, err := d.DB.Pool.Exec(ctx, "update db_credentials set expires_at = now() - interval '1 second' where dropped_at is null"); err != nil {
		t.Fatal(err)
	}
	worker.RunDue(ctx)
	var left int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from pg_roles where rolname = $1", cred.Username).Scan(&left); err != nil || left != 0 {
		t.Fatalf("expired account still exists: %d %v", left, err)
	}

	// Redis: an ACL user per temporary account.
	ro, err := redis.ParseURL(testenv.Get(t).RedisURL)
	if err != nil {
		t.Fatal(err)
	}
	rhost, rport, _ := strings.Cut(ro.Addr, ":")
	rp, _ := strconv.Atoi(rport)
	c.must("POST", dbs, map[string]any{"name": "cache", "kind": "redis", "host": rhost, "port": rp, "username": ro.Username, "password": ro.Password, "grant_acl": "~cache:* +ping +get"}, nil)
	c.must("POST", o+"/policies", map[string]any{"subject_type": "user", "subject_id": bobID, "project": "web", "scope": "db:cache", "actions": []string{"creds"}}, nil)
	bob.must("POST", dbs+"/cache/credentials", nil, &cred)
	rc := redis.NewClient(&redis.Options{Addr: ro.Addr, Username: cred.Username, Password: cred.Password})
	defer rc.Close()
	if err := rc.Ping(ctx).Err(); err != nil {
		t.Fatalf("redis temporary account: %v", err)
	}
	if err := rc.Set(ctx, "cache:x", "1", 0).Err(); err == nil {
		t.Fatal("the ACL allows SET")
	}
	c.must("DELETE", o+"/databases/credentials/"+cred.ID, nil, nil)
	if err := redis.NewClient(&redis.Options{Addr: ro.Addr, Username: cred.Username, Password: cred.Password}).Ping(ctx).Err(); err == nil {
		t.Fatal("revoked redis account still works")
	}

	// Turning rotation off keeps the value and frees the key and the connection.
	c.must("DELETE", o+"/databases/rotations/"+r.ID, nil, nil)
	if c.envValue(prod, "DB_PASSWORD") != pw3 {
		t.Fatal("turning rotation off changed the value")
	}
	c.must("GET", prod, nil, &view)
	id, version = view.secret("DB_PASSWORD")
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": id, "expected_version": version, "value_type": "text", "value": "mine"},
	}}, nil)
	c.must("DELETE", dbs+"/main", nil, nil)
	c.must("DELETE", dbs+"/cache", nil, nil)
	c.expect(http.StatusNotFound, "database_not_found", "GET", dbs+"/main", nil)
}
