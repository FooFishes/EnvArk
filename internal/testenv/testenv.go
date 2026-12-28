// Package testenv gives each integration test a PostgreSQL database and a
// Redis server of its own, so tests and packages can run at the same time.
//
// ENVARK_TEST_DATABASE_URL names a scratch database whose account may create
// databases. ENVARK_TEST_REDIS_URL lists one or more Redis servers, separated
// by commas; their number is how many of these tests run at once, across all
// packages. The Redis database of each URL is WIPED, and so are the databases
// this package creates next to the scratch one: <name>_1, <name>_2, … and
// <name>_template_1, …
//
// Tests need separate Redis servers, not database numbers of one server:
// Pub/Sub channels are shared by all databases of a server.
package testenv

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/db"
)

// Classes of the advisory locks, held in the scratch database. A crashed test
// process loses its connections and with them its locks.
const (
	lockSlot     = 0x456e01 // one test on the slot's database and Redis server
	lockTemplate = 0x456e02 // one process on the template database
)

// Env is what one test has to itself until it ends.
type Env struct {
	DatabaseURL string // migrated and empty
	RedisURL    string // empty
}

var (
	mu   sync.Mutex
	envs = map[string]Env{} // by test name
)

// Get returns the environment of the test, the same one on every call. It
// waits for a free Redis server, and skips the test when the variables are
// not set.
func Get(t *testing.T) Env {
	t.Helper()
	scratch, servers := os.Getenv("ENVARK_TEST_DATABASE_URL"), redisURLs()
	if scratch == "" || len(servers) == 0 {
		t.Skip("set ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL to run integration tests")
	}
	mu.Lock()
	e, ok := envs[t.Name()]
	mu.Unlock()
	if ok {
		return e
	}

	template, err := templateDatabase(scratch)
	if err != nil {
		t.Fatalf("template database: %v", err)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, scratch)
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run last in, first out: the slot is freed after the test's
	// server has stopped.
	t.Cleanup(func() { _ = conn.Close(ctx) })
	slot, err := lease(ctx, conn, lockSlot, len(servers))
	if err != nil {
		t.Fatal(err)
	}
	e.RedisURL = servers[slot]
	if err := flush(ctx, e.RedisURL); err != nil {
		t.Fatal(err)
	}
	if e.DatabaseURL, err = recreate(ctx, conn, scratch, fmt.Sprintf("_%d", slot+1), template); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	envs[t.Name()] = e
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		delete(envs, t.Name())
		mu.Unlock()
	})
	return e
}

// SecondDatabase returns another migrated, empty database for the test.
func SecondDatabase(t *testing.T) string {
	t.Helper()
	e := Get(t)
	scratch := os.Getenv("ENVARK_TEST_DATABASE_URL")
	template, err := templateDatabase(scratch)
	if err != nil {
		t.Fatalf("template database: %v", err)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, scratch)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	first, err := pgx.ParseConfig(e.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	suffix := strings.TrimPrefix(first.Database, conn.Config().Database) + "_second"
	u, err := recreate(ctx, conn, scratch, suffix, template)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func redisURLs() []string {
	return strings.FieldsFunc(os.Getenv("ENVARK_TEST_REDIS_URL"), func(r rune) bool { return r == ',' || r == ' ' })
}

var template struct {
	once sync.Once
	name string
	err  error
	// conn holds the lock on the template until the process ends.
	conn *pgx.Conn
}

// templateDatabase returns the name of a migrated database, made once per
// test process, that the databases of its tests are copied from.
func templateDatabase(scratch string) (string, error) {
	template.once.Do(func() {
		template.err = func() error {
			ctx := context.Background()
			conn, err := pgx.Connect(ctx, scratch)
			if err != nil {
				return err
			}
			template.conn = conn
			slot, err := lease(ctx, conn, lockTemplate, 100)
			if err != nil {
				return err
			}
			u, err := recreate(ctx, conn, scratch, fmt.Sprintf("_template_%d", slot+1), "template0")
			if err != nil {
				return err
			}
			d, err := db.Open(ctx, u)
			if err != nil {
				return err
			}
			defer d.Close() // a database in use cannot be copied
			template.name = d.Pool.Config().ConnConfig.Database
			return d.Migrate(ctx, slog.New(slog.DiscardHandler))
		}()
	})
	return template.name, template.err
}

// lease locks one of n slots of the class for as long as conn stays open,
// waiting until one is free.
func lease(ctx context.Context, conn *pgx.Conn, class, n int) (int, error) {
	for {
		for i := range n {
			var ok bool
			if err := conn.QueryRow(ctx, "select pg_try_advisory_lock($1::int, $2::int)", class, i).Scan(&ok); err != nil {
				return 0, err
			}
			if ok {
				return i, nil
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// recreate replaces the database named after the scratch database plus suffix
// with a copy of the template, and returns its URL.
func recreate(ctx context.Context, conn *pgx.Conn, scratch, suffix, template string) (string, error) {
	u, err := url.Parse(scratch)
	if err != nil {
		return "", errors.New("ENVARK_TEST_DATABASE_URL is not a URL")
	}
	name := conn.Config().Database + suffix
	id := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "drop database if exists "+id+" with (force)"); err != nil {
		return "", err
	}
	if _, err := conn.Exec(ctx, "create database "+id+" template "+pgx.Identifier{template}.Sanitize()); err != nil {
		return "", err
	}
	u.Path = "/" + name
	return u.String(), nil
}

func flush(ctx context.Context, redisURL string) error {
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		return err
	}
	c := redis.NewClient(opt)
	defer c.Close()
	return c.FlushDB(ctx).Err()
}

// RedisURL is for tests that need only Redis: they also run without
// ENVARK_TEST_DATABASE_URL, on the first server.
func RedisURL(t *testing.T) string {
	t.Helper()
	servers := redisURLs()
	if len(servers) == 0 {
		t.Skip("set ENVARK_TEST_REDIS_URL to run this test")
	}
	if os.Getenv("ENVARK_TEST_DATABASE_URL") == "" {
		return servers[0]
	}
	return Get(t).RedisURL
}
