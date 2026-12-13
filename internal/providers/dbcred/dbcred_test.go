package dbcred

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/providers"
)

func TestNewPasswordAndUsername(t *testing.T) {
	p := NewPassword(32)
	if len(p) != 32 || strings.Trim(p, passwordChars) != "" {
		t.Fatalf("password %q", p)
	}
	if NewPassword(32) == p {
		t.Fatal("passwords repeat")
	}
	u := NewUsername()
	if !strings.HasPrefix(u, "envark_") || len(u) != len("envark_")+12 {
		t.Fatalf("username %q", u)
	}
}

func TestCheckACL(t *testing.T) {
	for _, ok := range []string{"", "~cache:* +@read", "~* &* +@all -@dangerous"} {
		if err := CheckACL(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"on ~*", "~* nopass", ">secret +get", "#abcd", "reset"} {
		if CheckACL(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestUnreachable(t *testing.T) {
	for _, kind := range []string{Postgres, Redis} {
		e, _ := Open(Config{Kind: kind, Host: "127.0.0.1", Port: 1, Username: "x", Password: "y", Database: "x"}, nil)
		err := e.Test(context.Background())
		if providers.ReasonOf(err) != providers.ReasonUnreachable {
			t.Errorf("%s: %v (%s)", kind, err, providers.ReasonOf(err))
		}
	}
}

// pgConfig is the test database from ENVARK_TEST_DATABASE_URL; its account
// is a superuser.
func pgConfig(t *testing.T) Config {
	raw := os.Getenv("ENVARK_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("ENVARK_TEST_DATABASE_URL is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pw, _ := u.User.Password()
	return Config{Kind: Postgres, Host: u.Hostname(), Port: port, Database: strings.TrimPrefix(u.Path, "/"), Username: u.User.Username(), Password: pw, TLS: TLSDisable}
}

func TestPostgresAccounts(t *testing.T) {
	c := pgConfig(t)
	ctx := context.Background()
	e, _ := Open(c, nil)
	if err := e.Test(ctx); err != nil {
		t.Fatal(err)
	}
	login := func(user, pw string) error {
		cc := c
		cc.Username, cc.Password = user, pw
		return (&pg{c: cc}).do(ctx, func(*pgx.Conn) error { return nil })
	}

	// A wrong administrator password is denied.
	bad := c
	bad.Password = "wrong"
	if r := providers.ReasonOf(mustOpen(bad).Test(ctx)); r != providers.ReasonDenied {
		t.Errorf("wrong password: %s", r)
	}

	// Rotation: an existing role gets a new password.
	app := NewUsername()
	admin := e.(*pg)
	if err := admin.do(ctx, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "create role "+ident(app)+" login password 'first'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.DropUser(context.Background(), app, Grant{}) })
	pw := NewPassword(32)
	if err := e.SetPassword(ctx, app, pw); err != nil {
		t.Fatal(err)
	}
	if err := login(app, pw); err != nil {
		t.Fatalf("new password: %v", err)
	}
	if providers.ReasonOf(login(app, "first")) != providers.ReasonDenied {
		t.Error("old password still works")
	}
	if r := providers.ReasonOf(e.SetPassword(ctx, "envark_missing_role", pw)); r != providers.ReasonNotFound {
		t.Errorf("missing role: %s", r)
	}

	// Dynamic credentials: a member of the granted role; its tables go to that role when dropped.
	group := NewUsername()
	if err := admin.do(ctx, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "create role "+ident(group)+" nologin; create schema "+ident(group)+"; grant usage, create on schema "+ident(group)+" to "+ident(group))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = admin.do(context.Background(), func(conn *pgx.Conn) error {
			_, _ = conn.Exec(context.Background(), "drop schema if exists "+ident(group)+" cascade")
			_, err := conn.Exec(context.Background(), "drop role if exists "+ident(group))
			return err
		})
	})
	tmp, tmpPW := NewUsername(), NewPassword(32)
	g := Grant{Roles: []string{group}}
	if err := e.CreateUser(ctx, tmp, tmpPW, time.Now().Add(time.Hour), g); err != nil {
		t.Fatal(err)
	}
	cc := c
	cc.Username, cc.Password = tmp, tmpPW
	if err := (&pg{c: cc}).do(ctx, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "create table "+ident(group)+".owned (id int)")
		return err
	}); err != nil {
		t.Fatalf("temporary account: %v", err)
	}
	if err := e.DropUser(ctx, tmp, g); err != nil {
		t.Fatal(err)
	}
	if providers.ReasonOf(login(tmp, tmpPW)) != providers.ReasonDenied {
		t.Error("dropped account still logs in")
	}
	var owner string
	if err := admin.do(ctx, func(conn *pgx.Conn) error {
		return conn.QueryRow(ctx, "select tableowner from pg_tables where schemaname = $1 and tablename = 'owned'", group).Scan(&owner)
	}); err != nil || owner != group {
		t.Errorf("table owner %q, %v", owner, err)
	}
	if err := e.DropUser(ctx, tmp, g); err != nil {
		t.Errorf("second drop: %v", err)
	}
	if r := providers.ReasonOf(e.CreateUser(ctx, NewUsername(), tmpPW, time.Now().Add(time.Hour), Grant{Roles: []string{"envark_no_such_role"}})); r != providers.ReasonRejected {
		t.Errorf("missing grant role: %s", r)
	}
}

func redisConfig(t *testing.T) Config {
	raw := os.Getenv("ENVARK_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("ENVARK_TEST_REDIS_URL is not set")
	}
	o, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := strings.Cut(o.Addr, ":")
	p, _ := strconv.Atoi(port)
	return Config{Kind: Redis, Host: host, Port: p, Username: o.Username, Password: o.Password}
}

func TestRedisAccounts(t *testing.T) {
	c := redisConfig(t)
	ctx := context.Background()
	e := mustOpen(c)
	if err := e.Test(ctx); err != nil {
		t.Fatal(err)
	}
	ping := func(user, pw string) error {
		cc := c
		cc.Username, cc.Password = user, pw
		return mustOpen(cc).(*rds).do(ctx, func(cl *redis.Client) error { return cl.Ping(ctx).Err() })
	}

	app := NewUsername()
	if err := e.CreateUser(ctx, app, "first-password", time.Time{}, Grant{ACL: "~* +ping"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.DropUser(context.Background(), app, Grant{}) })
	if err := ping(app, "first-password"); err != nil {
		t.Fatal(err)
	}
	pw := NewPassword(32)
	if err := e.SetPassword(ctx, app, pw); err != nil {
		t.Fatal(err)
	}
	if err := ping(app, pw); err != nil {
		t.Fatalf("new password: %v", err)
	}
	if r := providers.ReasonOf(ping(app, "first-password")); r != providers.ReasonDenied {
		t.Errorf("old password: %s", r)
	}
	if r := providers.ReasonOf(e.SetPassword(ctx, "envark_missing_user", pw)); r != providers.ReasonNotFound {
		t.Errorf("missing user: %s", r)
	}
	if err := e.DropUser(ctx, app, Grant{}); err != nil {
		t.Fatal(err)
	}
	if r := providers.ReasonOf(ping(app, pw)); r != providers.ReasonDenied {
		t.Errorf("dropped user: %s", r)
	}
	if r := providers.ReasonOf(e.CreateUser(ctx, NewUsername(), pw, time.Time{}, Grant{ACL: "+nosuchcommand"})); r != providers.ReasonRejected {
		t.Errorf("bad rule: %s", r)
	}
}

func mustOpen(c Config) Engine {
	e, err := Open(c, nil)
	if err != nil {
		panic(err)
	}
	return e
}
