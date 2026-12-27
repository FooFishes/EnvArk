package server

// End-to-end tests of 备份与恢复 against real PostgreSQL and Redis: storage
// targets, snapshots, retention, the failure notice, the scheduler and the
// restore of a new instance. Like integration_test.go they run only when
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL are set. The restore
// also uses a second database named after the first with "_restore"
// appended, created when missing and wiped like the first.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/webdav"

	"github.com/FooFishes/EnvArk/internal/backup"
	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/seal"
)

const backupPW = "correct horse battery"

// snapshotLock is the advisory lock a snapshot holds from start to finish
// (advisoryLock in internal/backup).
const snapshotLock int64 = 0x456e76417262_01

// backupServer is a test server with its dependencies, so a test can run the
// scheduler against the same database.
type backupServer struct {
	*httptest.Server
	Deps
	root crypto.Key
}

// startBackupServer starts a server on dbURL with a new root key. Like
// testServer it wipes the public schema first; flushRedis also empties the
// test Redis database.
func startBackupServer(t *testing.T, dbURL string, flushRedis bool) backupServer {
	t.Helper()
	redisURL := os.Getenv("ENVARK_TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("set ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL to run integration tests")
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))

	wipe, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wipe.Pool.Exec(ctx, "drop schema public cascade; create schema public"); err != nil {
		t.Fatal(err)
	}
	if err := wipe.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	wipe.Close()

	root := crypto.NewKey()
	cfg := config.Config{
		DatabaseURL: dbURL, RedisURL: redisURL, MasterKey: root.Base64(),
		SessionIdle: 30 * time.Minute, SessionMaxAge: 24 * time.Hour, MachineTokenTTL: time.Hour,
	}
	d, closeAll, err := Open(ctx, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	if flushRedis {
		if err := d.Redis.FlushDB(ctx).Err(); err != nil {
			t.Fatal(err)
		}
	}
	h, _ := Routes(d)
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		closeAll()
	})
	// Snapshots run on after their request; let them finish before the
	// database closes (cleanups run last in, first out).
	t.Cleanup(func() { waitSnapshotsDone(t, d.DB) })
	return backupServer{Server: srv, Deps: d, root: root}
}

// snapshotTag is the part of the snapshot file names that tells this
// instance's snapshots apart from those of others.
func snapshotTag(t *testing.T, d *db.DB) string {
	t.Helper()
	inst, err := d.GetInstance(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return inst.SnapshotTag
}

// waitSnapshotsDone waits until no snapshot holds the snapshot lock.
func waitSnapshotsDone(t *testing.T, d *db.DB) {
	ctx := context.Background()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		conn, err := d.Pool.Acquire(ctx)
		if err != nil {
			return
		}
		var ok bool
		err = conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, snapshotLock).Scan(&ok)
		if err == nil && ok {
			_, _ = conn.Exec(ctx, `select pg_advisory_unlock($1)`, snapshotLock)
		}
		conn.Release()
		if err != nil || ok {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("a snapshot was still running when the test ended")
}

// restoreDatabaseURL returns the URL of the second test database, creating it
// when missing.
func restoreDatabaseURL(t *testing.T) string {
	t.Helper()
	src := os.Getenv("ENVARK_TEST_DATABASE_URL")
	if src == "" {
		t.Skip("set ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL to run integration tests")
	}
	u, err := url.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/") + "_restore"
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var exists bool
	if err := conn.QueryRow(ctx, `select exists (select 1 from pg_database where datname = $1)`, name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		if _, err := conn.Exec(ctx, "create database "+pgx.Identifier{name}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}
	u.Path = "/" + name
	return u.String()
}

// backupAdmin is the instance administrator of a test instance.
type backupAdmin struct {
	c           *client
	org         string
	o           string // /orgs/<org>
	b           string // /orgs/<org>/instance/backup
	kit         string // text of the recovery kit
	fingerprint string
	// lastRun is when the last snapshot started; file names have whole seconds.
	lastRun *time.Time
}

func setupBackupAdmin(t *testing.T, srv *httptest.Server) backupAdmin {
	t.Helper()
	c := newClient(t, srv)
	var kit struct {
		SetupID     string `json:"setup_id"`
		Fingerprint string `json:"fingerprint"`
		Content     string `json:"content"`
	}
	c.must("POST", "/setup/recovery-kit", nil, &kit)
	c.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": backupPW},
	}, nil)
	c.login("alice", backupPW)
	return adminOf(c, kit.Content, kit.Fingerprint)
}

func adminOf(c *client, kit, fingerprint string) backupAdmin {
	c.t.Helper()
	var me struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	c.must("GET", "/me", nil, &me)
	if len(me.Orgs) != 1 {
		c.t.Fatalf("alice belongs to %d organizations", len(me.Orgs))
	}
	o := "/orgs/" + me.Orgs[0].Slug
	return backupAdmin{c: c, org: me.Orgs[0].Slug, o: o, b: o + "/instance/backup", kit: kit, fingerprint: fingerprint, lastRun: new(time.Time)}
}

type backupTarget struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Location  string    `json:"location"`
	Endpoint  string    `json:"endpoint"`
	Path      string    `json:"path"`
	Username  string    `json:"username"`
	HasSecret bool      `json:"has_secret"`
	CreatedAt time.Time `json:"created_at"`
}

type backupOverview struct {
	Targets       []backupTarget `json:"targets"`
	PublicKey     string         `json:"public_key"`
	IntervalHours int            `json:"interval_hours"`
	NextAt        *time.Time     `json:"next_at"`
	Running       bool           `json:"running"`
	Retention     int            `json:"retention"`
}

type backupSnapshot struct {
	ID             string     `json:"id"`
	RunID          string     `json:"run_id"`
	Origin         string     `json:"origin"`
	TargetName     string     `json:"target_name"`
	TargetKind     string     `json:"target_kind"`
	StartedAt      time.Time  `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at"`
	Status         string     `json:"status"`
	Size           *int64     `json:"size"`
	Object         string     `json:"object"`
	Encrypted      bool       `json:"encrypted"`
	ErrorCode      string     `json:"error_code"`
	PrunedAt       *time.Time `json:"pruned_at"`
	PruneErrorCode string     `json:"prune_error_code"`
}

type backupStatus struct {
	Failed   bool `json:"failed"`
	Failures []struct {
		TargetName string    `json:"target_name"`
		StartedAt  time.Time `json:"started_at"`
		ErrorCode  string    `json:"error_code"`
	} `json:"failures"`
}

func (a backupAdmin) overview() backupOverview {
	a.c.t.Helper()
	var ov backupOverview
	a.c.must("GET", a.b, nil, &ov)
	return ov
}

func (a backupAdmin) status() backupStatus {
	a.c.t.Helper()
	var st backupStatus
	a.c.must("GET", a.b+"/status", nil, &st)
	return st
}

func (a backupAdmin) snapshots() []backupSnapshot {
	a.c.t.Helper()
	var out struct {
		Snapshots []backupSnapshot `json:"snapshots"`
	}
	a.c.must("GET", a.b+"/snapshots", nil, &out)
	return out.Snapshots
}

// snapshot clicks 立即备份 and waits for the run to finish. It returns the
// run's snapshots by target name.
func (a backupAdmin) snapshot() map[string]backupSnapshot {
	t := a.c.t
	t.Helper()
	// Snapshot files are named to the second: start each run in a new one.
	time.Sleep(time.Until(a.lastRun.Truncate(time.Second).Add(time.Second)))
	var run struct {
		RunID string `json:"run_id"`
	}
	for i := 0; ; i++ {
		status, code := a.c.do("POST", a.b+"/snapshots", nil, &run)
		if status == http.StatusAccepted {
			break
		}
		// The previous run lets go of the lock just after its records are written.
		if code == backup.CodeBackupRunning && i < 100 {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		t.Fatalf("POST %s/snapshots: %d %s\n%s", a.b, status, code, a.c.lastError)
	}
	rows := a.waitRun(func(s backupSnapshot) bool { return s.RunID == run.RunID })
	*a.lastRun = rows[0].StartedAt
	return byTarget(rows)
}

// waitRun waits until the snapshots that match have all finished.
func (a backupAdmin) waitRun(match func(backupSnapshot) bool) []backupSnapshot {
	t := a.c.t
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		var rows []backupSnapshot
		done := true
		for _, s := range a.snapshots() {
			if match(s) {
				rows = append(rows, s)
				done = done && s.Status != backup.StatusRunning
			}
		}
		if done && len(rows) > 0 {
			return rows
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot not finished: %+v", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func byTarget(rows []backupSnapshot) map[string]backupSnapshot {
	out := map[string]backupSnapshot{}
	for _, r := range rows {
		out[r.TargetName] = r
	}
	return out
}

type auditEvent struct {
	Actor    string         `json:"actor"`
	Action   string         `json:"action"`
	Resource string         `json:"resource"`
	Result   string         `json:"result"`
	Detail   map[string]any `json:"detail"`
}

// audit lists the events of one action in the instance audit log (实例审计),
// where backup records go, newest first.
func (a backupAdmin) audit(action string) []auditEvent {
	a.c.t.Helper()
	return auditEvents(a.c, "/instance/audit", action)
}

// orgAudit lists the events of one action in the organization's audit log.
func (a backupAdmin) orgAudit(action string) []auditEvent {
	a.c.t.Helper()
	return auditEvents(a.c, a.o+"/audit", action)
}

// auditEvents lists the events of one action in an audit log, newest first.
func auditEvents(c *client, log, action string) []auditEvent {
	c.t.Helper()
	var out struct {
		Events []auditEvent `json:"events"`
	}
	c.must("GET", log+"?action="+url.QueryEscape(action), nil, &out)
	return out.Events
}

// fieldCode returns the code of the field error at location in the last error body.
func (c *client) fieldCode(location string) string {
	var p struct {
		Errors []struct {
			Location string `json:"location"`
			Code     string `json:"code"`
		} `json:"errors"`
	}
	_ = json.Unmarshal([]byte(c.lastError), &p)
	for _, e := range p.Errors {
		if e.Location == location {
			return e.Code
		}
	}
	return ""
}

// snapshotFiles lists the snapshot files EnvArk wrote to dir, oldest first.
// otherInstanceTag names the snapshot files of another instance writing to
// the same storage target.
const otherInstanceTag = "ba9876543210"

func snapshotFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && backup.IsSnapshotName(e.Name()) && !strings.Contains(e.Name(), otherInstanceTag) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

var objectName = regexp.MustCompile(`^envark-snapshot-\d{8}-\d{6}-[0-9a-f]{12}\.snap(\.age)?$`)

func TestIntegrationBackupSnapshots(t *testing.T) {
	s := startBackupServer(t, os.Getenv("ENVARK_TEST_DATABASE_URL"), true)
	a := setupBackupAdmin(t, s.Server)
	c := a.c

	// A new instance: no target, the default retention, nothing scheduled.
	ov := a.overview()
	if len(ov.Targets) != 0 || ov.Retention != backup.DefaultRetention || ov.IntervalHours != 24 || ov.NextAt != nil || ov.Running || ov.PublicKey != "" {
		t.Fatalf("overview = %+v", ov)
	}
	if st := a.status(); st.Failed || len(st.Failures) != 0 {
		t.Fatalf("status = %+v", st)
	}
	c.expect(http.StatusConflict, backup.CodeNoTarget, "POST", a.b+"/snapshots", nil)

	// 测试连接 writes and removes a probe file and saves nothing.
	dir := t.TempDir()
	local := map[string]any{"name": "local", "kind": "local", "path": dir}
	c.expect(http.StatusNoContent, "", "POST", a.b+"/targets/test", local)
	if names := dirNames(t, dir); len(names) != 0 {
		t.Fatalf("the connection test left %v", names)
	}
	c.expect(http.StatusUnprocessableEntity, backup.ReasonNotFound, "POST", a.b+"/targets/test",
		map[string]any{"name": "local", "kind": "local", "path": filepath.Join(dir, "missing")})
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.expect(http.StatusUnprocessableEntity, backup.ReasonNotFound, "POST", a.b+"/targets/test",
		map[string]any{"name": "local", "kind": "local", "path": file})
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", a.b+"/targets/test",
		map[string]any{"name": "local", "kind": "local", "path": "relative/dir"})
	if code := c.fieldCode("body.path"); code != backup.CodeInvalidPath {
		t.Fatalf("relative path: field code %q", code)
	}
	if ov := a.overview(); len(ov.Targets) != 0 {
		t.Fatalf("the connection test saved %+v", ov.Targets)
	}

	// Add the target; names are unique regardless of case.
	var target backupTarget
	c.must("POST", a.b+"/targets", local, &target)
	if target.Kind != "local" || target.Location != filepath.Clean(dir) || target.HasSecret {
		t.Fatalf("target = %+v", target)
	}
	c.expect(http.StatusConflict, "name_taken", "POST", a.b+"/targets", map[string]any{"name": "LOCAL", "kind": "local", "path": dir})
	ov = a.overview()
	if len(ov.Targets) != 1 || ov.NextAt == nil || !ov.NextAt.Equal(target.CreatedAt.Add(24*time.Hour)) {
		t.Fatalf("overview after adding a target = %+v (target created %s)", ov, target.CreatedAt)
	}

	// The backup public key, an age recipient.
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "PUT", a.b+"/public-key", map[string]string{"public_key": "age1notakey"})
	if code := c.fieldCode("body.public_key"); code != backup.CodeInvalidPublicKey {
		t.Fatalf("bad public key: field code %q", code)
	}
	c.must("PUT", a.b+"/public-key", map[string]string{"public_key": id.Recipient().String()}, nil)

	// The retention count, 1 to 1000.
	for _, n := range []int{0, 1001} {
		c.expect(http.StatusUnprocessableEntity, "validation_failed", "PUT", a.b+"/retention", map[string]int{"retention": n})
		if code := c.fieldCode("body.retention"); code != backup.CodeInvalidRetention {
			t.Fatalf("retention %d: field code %q", n, code)
		}
	}
	var ret struct {
		Retention int `json:"retention"`
	}
	c.must("PUT", a.b+"/retention", map[string]int{"retention": 5}, &ret)
	if ret.Retention != 5 || a.overview().Retention != 5 {
		t.Fatalf("retention = %d, overview %d", ret.Retention, a.overview().Retention)
	}

	// 立即备份: one encrypted snapshot file in the directory.
	run := a.snapshot()
	snap := run["local"]
	if len(run) != 1 || snap.Status != backup.StatusSuccess || snap.Origin != backup.OriginManual || !snap.Encrypted ||
		!objectName.MatchString(snap.Object) || !strings.HasSuffix(snap.Object, ".age") || snap.Size == nil || snap.FinishedAt == nil {
		t.Fatalf("snapshot = %+v", run)
	}
	if names := dirNames(t, dir); !slices.Equal(names, []string{snap.Object}) {
		t.Fatalf("directory holds %v, want only %s", names, snap.Object)
	}
	raw, err := os.ReadFile(filepath.Join(dir, snap.Object))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(raw)) != *snap.Size {
		t.Fatalf("file has %d bytes, the record says %d", len(raw), *snap.Size)
	}
	if !backup.IsEncrypted(raw) {
		t.Fatal("the snapshot file is not encrypted to the backup public key")
	}
	inner := decryptAge(t, raw, id)
	h := snapshotHeader(t, inner)
	if h.Fingerprint != a.fingerprint || h.ServerVersion != Version || !h.CreatedAt.Truncate(time.Microsecond).Equal(snap.StartedAt) {
		t.Fatalf("header = %+v, snapshot %+v", h, snap)
	}
	// The body is encrypted to the root key: no plaintext data in the file.
	if bytes.Contains(inner, []byte("alice")) || bytes.Contains(inner, []byte("Acme")) {
		t.Fatal("the snapshot body holds plaintext data")
	}
	if st := a.status(); st.Failed {
		t.Fatalf("status after a good run = %+v", st)
	}

	// One snapshot at a time: while one holds the lock, 立即备份 is refused.
	holdSnapshotLock(t, s.DB, func() {
		c.expect(http.StatusConflict, backup.CodeBackupRunning, "POST", a.b+"/snapshots", nil)
	})

	// A second target whose directory goes away fails; the other one is unaffected.
	dir2 := t.TempDir()
	var gone backupTarget
	c.must("POST", a.b+"/targets", map[string]any{"name": "gone", "kind": "local", "path": dir2}, &gone)
	if err := os.RemoveAll(dir2); err != nil {
		t.Fatal(err)
	}
	run = a.snapshot()
	if len(run) != 2 || run["local"].Status != backup.StatusSuccess ||
		run["gone"].Status != backup.StatusFailure || run["gone"].ErrorCode != backup.ReasonNotFound || run["gone"].Size != nil {
		t.Fatalf("run with a missing directory = %+v", run)
	}
	failedRun := run["gone"]
	st := a.status()
	if !st.Failed || len(st.Failures) != 1 || st.Failures[0].TargetName != "gone" || st.Failures[0].ErrorCode != backup.ReasonNotFound ||
		!st.Failures[0].StartedAt.Equal(failedRun.StartedAt) {
		t.Fatalf("status after a failed push = %+v", st)
	}
	// The notice stays while the next snapshot is being taken.
	ctx := context.Background()
	if _, err := s.DB.Pool.Exec(ctx, `
insert into backup_snapshots (id, run_id, origin, target_id, target_name, target_kind, started_at, status)
values (gen_random_uuid(), gen_random_uuid(), 'manual', $1, 'local', 'local', now(), 'running')`, target.ID); err != nil {
		t.Fatal(err)
	}
	if st := a.status(); !st.Failed || !a.overview().Running {
		t.Fatalf("status while a snapshot is running = %+v", st)
	}
	if _, err := s.DB.Pool.Exec(ctx, `delete from backup_snapshots where status = 'running'`); err != nil {
		t.Fatal(err)
	}

	// The next run succeeds everywhere and the notice goes away.
	if err := os.Mkdir(dir2, 0o700); err != nil {
		t.Fatal(err)
	}
	run = a.snapshot()
	if run["local"].Status != backup.StatusSuccess || run["gone"].Status != backup.StatusSuccess {
		t.Fatalf("run = %+v", run)
	}
	if st := a.status(); st.Failed || len(st.Failures) != 0 {
		t.Fatalf("status after a good run = %+v", st)
	}

	// Without the backup public key new snapshots are not encrypted to it;
	// the earlier ones stay as they are.
	c.must("DELETE", a.b+"/public-key", nil, nil)
	if ov := a.overview(); ov.PublicKey != "" {
		t.Fatalf("public key after clearing = %q", ov.PublicKey)
	}
	run = a.snapshot()
	plain := run["local"]
	if plain.Encrypted || strings.HasSuffix(plain.Object, ".age") || !objectName.MatchString(plain.Object) {
		t.Fatalf("snapshot without a public key = %+v", plain)
	}
	raw, err = os.ReadFile(filepath.Join(dir, plain.Object))
	if err != nil {
		t.Fatal(err)
	}
	if backup.IsEncrypted(raw) || snapshotHeader(t, raw).Fingerprint != a.fingerprint {
		t.Fatal("a snapshot without a public key should start with its plaintext header")
	}
	if bytes.Contains(raw, []byte("alice")) || bytes.Contains(raw, []byte("Acme")) {
		t.Fatal("the snapshot body holds plaintext data")
	}
	files := snapshotFiles(t, dir)
	if len(files) != 4 || !strings.HasSuffix(files[0], ".age") || !strings.HasSuffix(files[2], ".age") || strings.HasSuffix(files[3], ".age") {
		t.Fatalf("snapshot files = %v", files)
	}

	// Removing a target leaves its snapshots where they are, and their records.
	c.expect(http.StatusNoContent, "", "DELETE", a.b+"/targets/"+gone.ID, nil)
	if files := snapshotFiles(t, dir2); len(files) != 2 {
		t.Fatalf("the removed target's directory holds %v", files)
	}
	list := a.snapshots()
	if len(list) != 7 {
		t.Fatalf("%d snapshot records, want 7", len(list))
	}
	for i := 1; i < len(list); i++ {
		if list[i].StartedAt.After(list[i-1].StartedAt) {
			t.Fatalf("snapshots are not newest first: %+v", list)
		}
	}
	if n := len(slices.DeleteFunc(slices.Clone(list), func(s backupSnapshot) bool { return s.TargetName != "gone" })); n != 3 {
		t.Fatalf("%d records of the removed target, want 3", n)
	}
	run = a.snapshot()
	if len(run) != 1 || run["local"].Status != backup.StatusSuccess {
		t.Fatalf("run after removing a target = %+v", run)
	}

	// 备份与恢复, its failure notice included, is for instance administrators only.
	c.must("POST", a.o+"/members", map[string]any{"username": "bob", "password": backupPW}, nil)
	bob := newClient(t, s.Server)
	bob.login("bob", backupPW)
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"GET", a.b, nil}, {"GET", a.b + "/status", nil}, {"GET", a.b + "/snapshots", nil}, {"POST", a.b + "/snapshots", nil},
		{"POST", a.b + "/targets/test", local}, {"PUT", a.b + "/retention", map[string]int{"retention": 3}},
		{"DELETE", a.b + "/targets/" + target.ID, nil},
	} {
		bob.expect(http.StatusForbidden, "forbidden", r.method, r.path, r.body)
	}

	// The list pages through runs whose snapshots share a start time.
	if _, err := s.DB.Pool.Exec(ctx, `
insert into backup_snapshots (id, run_id, origin, target_name, target_kind, started_at, finished_at, status, object)
select gen_random_uuid(), r.id, 'schedule', 't' || t, 'local', r.at, r.at, 'success', 'old'
from (select gen_random_uuid() as id, now() - make_interval(days => n) as at from generate_series(1, 40) n) r,
     generate_series(1, 3) t`); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var last time.Time
	cursor := ""
	for pages := 0; ; pages++ {
		var page struct {
			Snapshots  []backupSnapshot `json:"snapshots"`
			NextCursor string           `json:"next_cursor"`
		}
		c.must("GET", a.b+"/snapshots?cursor="+url.QueryEscape(cursor), nil, &page)
		if len(page.Snapshots) > backup.SnapshotPageSize || pages > 5 {
			t.Fatalf("page of %d snapshots", len(page.Snapshots))
		}
		for _, s := range page.Snapshots {
			if seen[s.ID] || (!last.IsZero() && s.StartedAt.After(last)) {
				t.Fatalf("snapshot %s repeated or out of order", s.ID)
			}
			seen[s.ID], last = true, s.StartedAt
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	if len(seen) != 8+120 {
		t.Fatalf("paged through %d snapshots, want %d", len(seen), 8+120)
	}
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "GET", a.b+"/snapshots?cursor=bogus", nil)

	// Audit entries of every change in 实例审计, with alice as the actor, and
	// none in the log of the organization the page was opened from.
	for action, want := range map[string]int{
		"backup.target_create": 2, "backup.target_delete": 1, "backup.key_set": 1, "backup.key_clear": 1,
		"backup.retention_update": 1, "backup.snapshot": 5,
	} {
		events := a.audit(action)
		if len(events) != want {
			t.Fatalf("%d %s events, want %d: %+v", len(events), action, want, events)
		}
		for _, e := range events {
			if e.Actor != "alice" {
				t.Fatalf("%s by %q", action, e.Actor)
			}
		}
		if events := a.orgAudit(action); len(events) != 0 {
			t.Fatalf("%d %s events in the organization's log: %+v", len(events), action, events)
		}
	}
	if e := a.audit("backup.retention_update")[0]; e.Resource != "5" || e.Detail["previous_retention"] != float64(30) || e.Detail["retention"] != float64(5) {
		t.Fatalf("retention event = %+v", e)
	}
	if e := a.audit("backup.target_delete")[0]; e.Resource != "gone" {
		t.Fatalf("target delete event = %+v", e)
	}
	var failures []auditEvent
	for _, e := range a.audit("backup.snapshot") {
		if e.Result == "failure" {
			failures = append(failures, e)
		}
	}
	if len(failures) != 1 || failures[0].Resource != failedRun.Object || fmt.Sprint(failures[0].Detail["failed"]) != "[gone]" ||
		fmt.Sprint(failures[0].Detail["pushed"]) != "[local]" || failures[0].Detail["origin"] != "manual" {
		t.Fatalf("failed snapshot events = %+v", failures)
	}
}

// holdSnapshotLock runs fn while the snapshot lock is held, as it is while a
// snapshot is being taken.
func holdSnapshotLock(t *testing.T, d *db.DB, fn func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := d.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var ok bool
		if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, snapshotLock).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the snapshot lock stays taken")
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer func() { _, _ = conn.Exec(ctx, `select pg_advisory_unlock($1)`, snapshotLock) }()
	fn()
}

func decryptAge(t *testing.T, raw []byte, id age.Identity) []byte {
	t.Helper()
	r, err := age.Decrypt(bytes.NewReader(raw), id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// snapshotHeader reads the plaintext header of a snapshot that is not
// encrypted to a backup public key.
func snapshotHeader(t *testing.T, raw []byte) backup.Header {
	t.Helper()
	br := bufio.NewReader(bytes.NewReader(raw))
	magic, _ := br.ReadString('\n')
	if magic != "envark-snapshot 1\n" {
		t.Fatalf("snapshot starts with %q", magic)
	}
	line, err := br.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var h backup.Header
	if err := json.Unmarshal(line, &h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestIntegrationBackupRetention(t *testing.T) {
	s := startBackupServer(t, os.Getenv("ENVARK_TEST_DATABASE_URL"), true)
	a := setupBackupAdmin(t, s.Server)
	c := a.c

	// Files that EnvArk did not write, and snapshots in a subdirectory.
	dir := t.TempDir()
	foreign := []string{"notes.txt", "envark-snapshot-latest.snap", "envark-snapshot-20200101-000000.snap.bak", ".envark-snapshot-20200101-000000.snap",
		// Another instance's snapshot, older than any of this one's.
		backup.ObjectName(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), otherInstanceTag, false)}
	for _, n := range foreign {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, "archive")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(sub, "envark-snapshot-20200101-000000.snap")
	if err := os.WriteFile(old, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	keptForeign := func() {
		t.Helper()
		for _, n := range foreign {
			if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
				t.Fatalf("retention touched %s: %v", n, err)
			}
		}
		if _, err := os.Stat(old); err != nil {
			t.Fatalf("retention touched the subdirectory: %v", err)
		}
	}

	c.must("POST", a.b+"/targets", map[string]any{"name": "local", "kind": "local", "path": dir}, nil)
	c.must("PUT", a.b+"/retention", map[string]int{"retention": 2}, nil)

	// Three snapshots with room for two: the oldest file goes, its record stays as 已清理.
	r1, r2 := a.snapshot()["local"], a.snapshot()["local"]
	if files := snapshotFiles(t, dir); !slices.Equal(files, []string{r1.Object, r2.Object}) {
		t.Fatalf("files after two runs = %v", files)
	}
	r3 := a.snapshot()["local"]
	if files := snapshotFiles(t, dir); !slices.Equal(files, []string{r2.Object, r3.Object}) {
		t.Fatalf("files after three runs = %v, want %s and %s", files, r2.Object, r3.Object)
	}
	keptForeign()
	rows := byID(a.snapshots())
	if r := rows[r1.ID]; r.PrunedAt == nil || r.Status != backup.StatusSuccess {
		t.Fatalf("the oldest snapshot = %+v, want it marked 已清理", r)
	}
	if rows[r2.ID].PrunedAt != nil || rows[r3.ID].PrunedAt != nil || rows[r3.ID].PruneErrorCode != "" {
		t.Fatalf("kept snapshots = %+v %+v", rows[r2.ID], rows[r3.ID])
	}
	if e := a.audit("backup.snapshot")[0]; fmt.Sprint(e.Detail["pruned"]) != "map[local:1]" {
		t.Fatalf("snapshot event = %+v", e)
	}

	// Lowering the count removes nothing until the next successful push.
	c.must("PUT", a.b+"/retention", map[string]int{"retention": 1}, nil)
	if files := snapshotFiles(t, dir); len(files) != 2 {
		t.Fatalf("files right after lowering the count = %v", files)
	}

	// A failed push removes nothing: block the file names of the next seconds.
	var blocks []string
	for i := range 60 {
		name := filepath.Join(dir, "."+backup.ObjectName(time.Now().Add(time.Duration(i)*time.Second), snapshotTag(t, s.DB), false)+".partial")
		if err := os.Mkdir(name, 0o700); err == nil {
			blocks = append(blocks, name)
		}
	}
	failed := a.snapshot()["local"]
	if failed.Status != backup.StatusFailure || (failed.ErrorCode != backup.ReasonWriteFailed && failed.ErrorCode != backup.ReasonDenied) {
		t.Fatalf("blocked push = %+v", failed)
	}
	if files := snapshotFiles(t, dir); !slices.Equal(files, []string{r2.Object, r3.Object}) {
		t.Fatalf("a failed push removed files: %v", files)
	}
	for _, b := range blocks {
		_ = os.Remove(b)
	}

	r5 := a.snapshot()["local"]
	if files := snapshotFiles(t, dir); !slices.Equal(files, []string{r5.Object}) {
		t.Fatalf("files after lowering the count to 1 = %v, want %s", files, r5.Object)
	}
	keptForeign()
	rows = byID(a.snapshots())
	if rows[r2.ID].PrunedAt == nil || rows[r3.ID].PrunedAt == nil || rows[r5.ID].PrunedAt != nil || rows[failed.ID].PrunedAt != nil {
		t.Fatalf("records after pruning = %+v", rows)
	}
	if e := a.audit("backup.snapshot")[0]; fmt.Sprint(e.Detail["pruned"]) != "map[local:2]" {
		t.Fatalf("snapshot event = %+v", e)
	}
	if events := a.audit("backup.retention_update"); len(events) != 2 {
		t.Fatalf("%d retention events", len(events))
	}

	// A target that takes snapshots but refuses to delete them: the push
	// stands, the record shows why older snapshots stayed.
	dav, davFS := noDeleteDAV(t)
	c.must("POST", a.b+"/targets", map[string]any{"name": "nodelete", "kind": "webdav", "endpoint": dav.URL + "/"}, nil)
	d1 := a.snapshot()["nodelete"]
	d2 := a.snapshot()["nodelete"]
	if d1.Status != backup.StatusSuccess || d2.Status != backup.StatusSuccess || d2.PruneErrorCode != backup.ReasonDenied {
		t.Fatalf("snapshots of a target that refuses deletes = %+v %+v", d1, d2)
	}
	if rows := byID(a.snapshots()); rows[d1.ID].PrunedAt != nil {
		t.Fatalf("a snapshot that was not removed shows as removed: %+v", rows[d1.ID])
	}
	for _, s := range []backupSnapshot{d1, d2} {
		if _, err := davFS.Stat(context.Background(), "/"+s.Object); err != nil {
			t.Fatalf("%s: %v", s.Object, err)
		}
	}
	e := a.audit("backup.snapshot")[0]
	if e.Result != "success" || fmt.Sprint(e.Detail["prune_failed"]) != "[nodelete]" || fmt.Sprint(e.Detail["pruned"]) != "map[local:1]" {
		t.Fatalf("snapshot event = %+v", e)
	}
	if st := a.status(); st.Failed {
		t.Fatalf("a failed clean-up raised the failure notice: %+v", st)
	}
}

// noDeleteDAV is a WebDAV collection that refuses to delete snapshot files.
func noDeleteDAV(t *testing.T) (*httptest.Server, webdav.FileSystem) {
	fs := webdav.NewMemFS()
	h := &webdav.Handler{FileSystem: fs, LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && backup.IsSnapshotName(strings.TrimPrefix(r.URL.Path, "/")) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, fs
}

func byID(rows []backupSnapshot) map[string]backupSnapshot {
	out := map[string]backupSnapshot{}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

func TestIntegrationBackupScheduler(t *testing.T) {
	s := startBackupServer(t, os.Getenv("ENVARK_TEST_DATABASE_URL"), true)
	a := setupBackupAdmin(t, s.Server)
	dir := t.TempDir()
	var target backupTarget
	a.c.must("POST", a.b+"/targets", map[string]any{"name": "local", "kind": "local", "path": dir}, &target)

	// A snapshot left running by a server that stopped before it finished.
	ctx := context.Background()
	if _, err := s.DB.Pool.Exec(ctx, `
insert into backup_snapshots (id, run_id, origin, target_id, target_name, target_kind, started_at, status)
values (gen_random_uuid(), gen_random_uuid(), 'schedule', $1, 'local', 'local', now() - interval '1 hour', 'running')`, target.ID); err != nil {
		t.Fatal(err)
	}
	if !a.overview().Running {
		t.Fatal("the left-over snapshot does not show as running")
	}

	// Starting up marks it failed; within 24 hours of adding the target nothing is due.
	runScheduler := func(now func() time.Time) context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		(&backup.Service{DB: s.DB, Keys: s.Keys, Log: s.Log, Version: Version, Now: now}).Start(ctx)
		return cancel
	}
	stop := runScheduler(nil)
	rows := a.waitRun(func(backupSnapshot) bool { return true })
	// The first check for a due snapshot follows right after.
	time.Sleep(500 * time.Millisecond)
	stop()
	if len(rows) != 1 || rows[0].Status != backup.StatusFailure || rows[0].ErrorCode != backup.ReasonInterrupted {
		t.Fatalf("left-over snapshot after a restart = %+v", rows)
	}
	if st := a.status(); !st.Failed || len(st.Failures) != 1 || st.Failures[0].ErrorCode != backup.ReasonInterrupted {
		t.Fatalf("status = %+v", st)
	}
	waitSnapshotsDone(t, s.DB)
	if n := len(a.snapshots()); n != 1 {
		t.Fatalf("%d snapshots before the first one is due", n)
	}

	// 24 hours after the target was added the scheduler takes the first snapshot.
	later := time.Now().Add(25 * time.Hour)
	stop = runScheduler(func() time.Time { return later })
	run := byTarget(a.waitRun(func(s backupSnapshot) bool { return s.StartedAt.After(time.Now().Add(time.Hour)) }))
	stop()
	waitSnapshotsDone(t, s.DB)
	snap := run["local"]
	if snap.Status != backup.StatusSuccess || snap.Origin != backup.OriginSchedule || snap.Object != backup.ObjectName(later, snapshotTag(t, s.DB), false) {
		t.Fatalf("scheduled snapshot = %+v", run)
	}
	if files := snapshotFiles(t, dir); !slices.Equal(files, []string{snap.Object}) {
		t.Fatalf("files = %v", files)
	}
	// The next one is 24 hours after this one, and the failure notice is gone.
	if ov := a.overview(); ov.NextAt == nil || !ov.NextAt.Equal(snap.StartedAt.Add(24*time.Hour)) {
		t.Fatalf("next_at = %v, want 24 hours after %s", ov.NextAt, snap.StartedAt)
	}
	if st := a.status(); st.Failed {
		t.Fatalf("status after the scheduled snapshot = %+v", st)
	}

	// 立即备份 does not move the schedule.
	a.snapshot()
	if ov := a.overview(); !ov.NextAt.Equal(snap.StartedAt.Add(24 * time.Hour)) {
		t.Fatalf("next_at after 立即备份 = %v", ov.NextAt)
	}

	// The server stops while a scheduled snapshot is being pushed: the push
	// it cut short fails as interrupted, the finished one stands.
	dav, putStarted, release := blockingDAV(t)
	a.c.must("POST", a.b+"/targets", map[string]any{"name": "slow-dav", "kind": "webdav", "endpoint": dav.URL + "/"}, nil)
	evenLater := later.Add(25 * time.Hour)
	stop = runScheduler(func() time.Time { return evenLater })
	select {
	case <-putStarted:
	case <-time.After(30 * time.Second):
		t.Fatal("the scheduled snapshot did not reach the WebDAV target")
	}
	// The local target is recorded as soon as it is pushed: a server killed
	// now would leave only the WebDAV push unfinished.
	var localStatus string
	if err := s.DB.Pool.QueryRow(ctx, `select status from backup_snapshots where target_name = 'local' and started_at > $1`, later.Add(time.Hour)).Scan(&localStatus); err != nil || localStatus != backup.StatusSuccess {
		t.Fatalf("local target while WebDAV is still pushing: %q %v", localStatus, err)
	}
	stop()
	release()
	run = byTarget(a.waitRun(func(s backupSnapshot) bool { return s.StartedAt.After(later.Add(time.Hour)) }))
	waitSnapshotsDone(t, s.DB)
	if run["local"].Status != backup.StatusSuccess || run["slow-dav"].Status != backup.StatusFailure || run["slow-dav"].ErrorCode != backup.ReasonInterrupted {
		t.Fatalf("snapshot cut short by a stop = %+v", run)
	}
	if st := a.status(); !st.Failed || len(st.Failures) != 1 || st.Failures[0].TargetName != "slow-dav" || st.Failures[0].ErrorCode != backup.ReasonInterrupted {
		t.Fatalf("status = %+v", st)
	}

	// Scheduled snapshots are audited without an actor.
	var n int
	if err := s.DB.Pool.QueryRow(ctx, `select count(*) from audit_events where action = 'backup.snapshot' and actor_type = 'system'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("%d system backup.snapshot events, want 2", n)
	}
}

// A sealed server takes no snapshot and records no failure; a snapshot that
// came due meanwhile is taken after unsealing. A server holding a root key
// the instance replaced takes none either. Snapshots left running by a
// stopped replica are marked failed while the others run, and the failure
// notice follows the last run finished on every target.
func TestIntegrationBackupSealedAndInterrupted(t *testing.T) {
	s := startBackupServer(t, os.Getenv("ENVARK_TEST_DATABASE_URL"), true)
	a := setupBackupAdmin(t, s.Server)
	dir := t.TempDir()
	var target backupTarget
	a.c.must("POST", a.b+"/targets", map[string]any{"name": "local", "kind": "local", "path": dir}, &target)
	ctx := context.Background()
	count := func(where string, args ...any) int {
		t.Helper()
		var n int
		if err := s.DB.Pool.QueryRow(ctx, `select count(*) from backup_snapshots where `+where, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	runScheduler := func(keys *seal.Keyring, now time.Time) context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		(&backup.Service{DB: s.DB, Keys: keys, Log: s.Log, Version: Version, Now: func() time.Time { return now }, TickEvery: 50 * time.Millisecond}).Start(ctx)
		return func() {
			cancel()
			waitSnapshotsDone(t, s.DB)
		}
	}

	// Sealed and a snapshot due: nothing is taken or recorded.
	later := time.Now().Add(25 * time.Hour)
	keys := seal.NewSealedKeyring()
	stop := runScheduler(keys, later)
	time.Sleep(400 * time.Millisecond)
	if n := count(`true`); n != 0 {
		t.Fatalf("a sealed server recorded %d snapshots", n)
	}

	// Another replica stopped while taking a snapshot; this one, still
	// running, marks it failed.
	if _, err := s.DB.Pool.Exec(ctx, `
insert into backup_snapshots (id, run_id, origin, target_id, target_name, target_kind, started_at, status)
values (gen_random_uuid(), gen_random_uuid(), 'manual', $1, 'local', 'local', now() - interval '1 hour', 'running')`, target.ID); err != nil {
		t.Fatal(err)
	}
	waitFor("the left-over snapshot to fail", func() bool {
		return count(`status = 'failure' and error_code = $1`, backup.ReasonInterrupted) == 1
	})

	// Unsealed, the snapshot that came due is taken.
	keys.Unseal(s.root)
	run := byTarget(a.waitRun(func(r backupSnapshot) bool { return r.StartedAt.After(time.Now().Add(time.Hour)) }))
	stop()
	if run["local"].Status != backup.StatusSuccess || run["local"].Origin != backup.OriginSchedule {
		t.Fatalf("snapshot after unsealing = %+v", run)
	}

	// A server still holding the root key the instance replaced takes no
	// snapshot that its escrow would not open, records nothing and seals.
	staleKeys := seal.NewKeyring(crypto.NewKey())
	evenLater := later.Add(25 * time.Hour)
	stop = runScheduler(staleKeys, evenLater)
	waitFor("the stale server to seal", staleKeys.Sealed)
	stop()
	if n := count(`started_at > $1`, later.Add(time.Hour)); n != 0 {
		t.Fatalf("a server with a replaced root key recorded %d snapshots", n)
	}
	if files := snapshotFiles(t, dir); len(files) != 1 {
		t.Fatalf("files = %v", files)
	}

	// The failure notice: a run that failed stays the latest until the next
	// run has finished on every target.
	if _, err := s.DB.Pool.Exec(ctx, `
insert into backup_snapshots (id, run_id, origin, target_id, target_name, target_kind, started_at, status, finished_at, error_code)
values (gen_random_uuid(), '00000000-0000-7000-8000-000000000001', 'manual', $1, 'local', 'local', $2, 'failure', $2, 'write_failed'),
       (gen_random_uuid(), '00000000-0000-7000-8000-000000000002', 'manual', $1, 'local', 'local', $3, 'success', $3, null),
       (gen_random_uuid(), '00000000-0000-7000-8000-000000000002', 'manual', null, 'dav', 'webdav', $3, 'running', null, null)`,
		target.ID, evenLater, evenLater.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if st := a.status(); !st.Failed || len(st.Failures) != 1 || st.Failures[0].ErrorCode != "write_failed" {
		t.Fatalf("status while the next run is still pushing = %+v", st)
	}
	if _, err := s.DB.Pool.Exec(ctx, `update backup_snapshots set status = 'success', finished_at = now() where status = 'running'`); err != nil {
		t.Fatal(err)
	}
	if st := a.status(); st.Failed {
		t.Fatalf("status after the next run succeeded on every target = %+v", st)
	}
}

// blockingDAV is a WebDAV collection whose uploads wait until release is
// called and then fail.
func blockingDAV(t *testing.T) (srv *httptest.Server, putStarted <-chan struct{}, release func()) {
	started, done := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(done) }) }
	h := &webdav.Handler{FileSystem: webdav.NewMemFS(), LockSystem: webdav.NewMemLS()}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			h.ServeHTTP(w, r)
			return
		}
		select {
		case started <- struct{}{}:
		default:
		}
		<-done
		http.Error(w, "stopped", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(release)
	return srv, started, release
}

// recoveryCodeOf is the root key recovery code printed on a recovery kit.
func recoveryCodeOf(t *testing.T, kit string) string {
	t.Helper()
	for line := range strings.Lines(kit) {
		if code, ok := strings.CutPrefix(strings.TrimSpace(line), "Root key recovery code"); ok {
			return strings.TrimSpace(code)
		}
	}
	t.Fatal("no recovery code on the kit")
	return ""
}

// restoreUpload posts a restore the way the console does: the snapshot and
// the recovery kit as files, the backup private key as a text field. A kit
// given as "code:<recovery code>" is sent as the typed recovery code.
func (c *client) restoreUpload(snapshot []byte, kit, backupKey string) (int, string) {
	c.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if snapshot != nil {
		w, _ := mw.CreateFormFile("snapshot", "envark-snapshot.snap")
		_, _ = w.Write(snapshot)
	}
	if code, ok := strings.CutPrefix(kit, "code:"); ok {
		_ = mw.WriteField("recovery_code", code)
	} else if kit != "" {
		w, _ := mw.CreateFormFile("recovery_kit", "envark-recovery-kit.txt")
		_, _ = w.Write([]byte(kit))
	}
	if backupKey != "" {
		_ = mw.WriteField("backup_key", backupKey)
	}
	_ = mw.Close()
	req, err := http.NewRequest("POST", c.base+"/setup/restore", &body)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	c.lastError = string(raw)
	var p struct {
		Code string `json:"code"`
	}
	if resp.StatusCode >= 400 {
		_ = json.Unmarshal(raw, &p)
	}
	return resp.StatusCode, p.Code
}

func (c *client) expectRestore(wantStatus int, wantCode string, snapshot []byte, kit, backupKey string) {
	c.t.Helper()
	if status, code := c.restoreUpload(snapshot, kit, backupKey); status != wantStatus || code != wantCode {
		c.t.Fatalf("restore: got %d %q, want %d %q\n%s", status, code, wantStatus, wantCode, c.lastError)
	}
}

type restoreStatus struct {
	State         string `json:"state"`
	RowsWritten   int64  `json:"rows_written"`
	RowsTotal     int64  `json:"rows_total"`
	SourceVersion string `json:"source_version"`
	TargetVersion string `json:"target_version"`
	Upgrade       bool   `json:"upgrade"`
	Fingerprint   string `json:"fingerprint"`
	ErrorCode     string `json:"error_code"`
}

func (c *client) waitRestore() restoreStatus {
	c.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		var st restoreStatus
		c.must("GET", "/setup/restore", nil, &st)
		if st.State != backup.RestoreRunning {
			return st
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("restore still running: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (c *client) initialized() bool {
	c.t.Helper()
	var meta struct {
		Initialized bool `json:"initialized"`
	}
	c.must("GET", "/meta", nil, &meta)
	return meta.Initialized
}

// webdavServer is a WebDAV collection that takes one user and password.
func webdavServer(t *testing.T, user, password string) *httptest.Server {
	h := &webdav.Handler{FileSystem: webdav.NewMemFS(), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != user || p != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="envark"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// selfSigned returns a certificate with its private key in one PEM file.
func selfSigned(t *testing.T) (pemFile []byte, key *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "www.example.test"}, DNSNames: []string{"www.example.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pemFile = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return append(pemFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})...), key
}

func TestIntegrationBackupRestore(t *testing.T) {
	src := startBackupServer(t, os.Getenv("ENVARK_TEST_DATABASE_URL"), true)
	a := setupBackupAdmin(t, src.Server)
	c, o := a.c, a.o

	// Data worth restoring: secrets with history in two environments, a
	// member, a machine identity, a certificate and a command-line login.
	envs := []map[string]string{{"name": "dev", "color": "celadon"}, {"name": "prod", "color": "indigo"}}
	c.must("POST", o+"/projects", map[string]any{"name": "payment-api", "environments": envs}, nil)
	dev, prod := o+"/projects/payment-api/environments/dev", o+"/projects/payment-api/environments/prod"
	for _, env := range []string{dev, prod} {
		c.must("POST", env+"/folders", map[string]string{"parent": "/", "name": "db"}, nil)
	}
	c.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/db", "key": "DATABASE_URL", "value_type": "text", "value": "postgres://v1"},
		{"op": "create", "folder": "/", "key": "PORT", "value_type": "text", "value": "8080"},
	}}, nil)
	var view envView
	c.must("GET", dev, nil, &view)
	dbID, _ := view.secret("DATABASE_URL")
	portID, _ := view.secret("PORT")
	c.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": dbID, "expected_version": 1, "value_type": "text", "value": "postgres://v2"},
	}}, nil)
	// A large value spreads the snapshot over several encrypted chunks.
	blob := make([]byte, 150<<10)
	_, _ = rand.Read(blob)
	blobValue := fmt.Sprintf("%x", blob)
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/db", "key": "DATABASE_URL", "value_type": "text", "value": "postgres://prod"},
		{"op": "create", "folder": "/", "key": "BLOB", "value_type": "text", "value": blobValue},
	}}, nil)
	var prodView envView
	c.must("GET", prod, nil, &prodView)
	blobID, _ := prodView.secret("BLOB")
	c.must("POST", o+"/members", map[string]any{"username": "bob", "password": backupPW}, nil)

	var role struct {
		AppRole struct {
			ID       string `json:"id"`
			ClientID string `json:"client_id"`
		} `json:"approle"`
		Secret string `json:"secret"`
	}
	c.must("POST", o+"/approles", map[string]any{
		"name": "jenkins-deploy", "ip_allowlist": []string{"127.0.0.1"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 3,
	}, &role)
	c.must("POST", o+"/policies", map[string]any{
		"subject_type": "machine", "subject_id": role.AppRole.ID, "project": "payment-api", "scope": "prod:/db/*", "actions": []string{"list", "read"},
	}, nil)

	certFile, certKey := selfSigned(t)
	c.must("POST", o+"/projects/payment-api/certs", map[string]any{"name": "www", "category": "web", "file": certFile, "file_name": "www.pem"}, nil)

	cliToken := cliLogin(t, src.Server, c)
	machineClient(t, src.Server, cliToken).must("GET", "/auth/cli/whoami", nil, nil)

	// Storage targets, one with a password, the backup public key and the retention count.
	dav := webdavServer(t, "envark", "dav-password")
	davTarget := map[string]any{"name": "dav", "kind": "webdav", "endpoint": dav.URL + "/", "username": "envark", "secret": "dav-password"}
	c.expect(http.StatusNoContent, "", "POST", a.b+"/targets/test", davTarget)
	var davSaved backupTarget
	c.must("POST", a.b+"/targets", davTarget, &davSaved)
	// Changing it with the password left blank keeps the stored one; a wrong one is refused.
	davEdit := map[string]any{"name": "dav", "kind": "webdav", "endpoint": dav.URL + "/", "username": "envark"}
	c.must("PUT", a.b+"/targets/"+davSaved.ID, davEdit, &davSaved)
	if !davSaved.HasSecret {
		t.Fatalf("target after a change without a password = %+v", davSaved)
	}
	c.expect(http.StatusNoContent, "", "POST", a.b+"/targets/test", map[string]any{"id": davSaved.ID, "name": "dav", "kind": "webdav", "endpoint": dav.URL + "/", "username": "envark"})
	c.expect(http.StatusUnprocessableEntity, backup.ReasonDenied, "POST", a.b+"/targets/test", map[string]any{"name": "dav", "kind": "webdav", "endpoint": dav.URL + "/", "username": "envark", "secret": "wrong"})
	if e := a.audit("backup.target_update"); len(e) != 1 || e[0].Detail["secret_changed"] != false {
		t.Fatalf("target update events = %+v", e)
	}
	dir := t.TempDir()
	c.must("POST", a.b+"/targets", map[string]any{"name": "local", "kind": "local", "path": dir}, nil)
	c.must("PUT", a.b+"/retention", map[string]int{"retention": 7}, nil)

	// The source instance keeps its root key by manual unseal with shares;
	// the restored instance does not.
	if _, err := src.DB.Pool.Exec(context.Background(), `update instance set custody = 'manual', unseal_shares = 5, unseal_threshold = 3`); err != nil {
		t.Fatal(err)
	}
	plainRun := a.snapshot()
	// A post-quantum backup key here; the snapshot test uses a classic one.
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	c.must("PUT", a.b+"/public-key", map[string]string{"public_key": id.Recipient().String()}, nil)
	encRun := a.snapshot()
	for _, run := range []map[string]backupSnapshot{plainRun, encRun} {
		if run["local"].Status != backup.StatusSuccess || run["dav"].Status != backup.StatusSuccess {
			t.Fatalf("snapshot = %+v", run)
		}
	}
	plain, err := os.ReadFile(filepath.Join(dir, plainRun["local"].Object))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := os.ReadFile(filepath.Join(dir, encRun["local"].Object))
	if err != nil {
		t.Fatal(err)
	}

	// A new instance on an empty database, with a root key of its own.
	dst := startBackupServer(t, restoreDatabaseURL(t), false)
	n := newClient(t, dst.Server)
	if n.initialized() {
		t.Fatal("the new instance is initialized")
	}

	// Files that do not fit are refused before anything is written.
	other, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	var ownKit struct {
		Content string `json:"content"`
	}
	n.must("POST", "/setup/recovery-kit", nil, &ownKit)
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeSnapshotMissing, nil, a.kit, "")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeKitMissing, enc, "", "")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeKitInvalid, enc, "not a recovery kit", "")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeSnapshotInvalid, []byte("not a snapshot"), a.kit, "")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeBackupKeyRequired, enc, a.kit, "")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeBackupKeyInvalid, enc, a.kit, "not a key")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeBackupKeyMismatch, enc, a.kit, other.String())
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeKitMismatch, enc, ownKit.Content, id.String())
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeKitMismatch, plain, ownKit.Content, "")
	// The recovery code typed in place of the kit: of another instance, or not a code.
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeKitMismatch, plain, "code:"+recoveryCodeOf(t, ownKit.Content), "")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeKitCodeInvalid, plain, "code:not-a-code", "")
	n.expectRestore(http.StatusUnprocessableEntity, backup.CodeSnapshotTooNew, newerSnapshot(t, plain, src.root), a.kit, "")
	var st restoreStatus
	n.must("GET", "/setup/restore", nil, &st)
	if st.State != backup.RestoreIdle || n.initialized() {
		t.Fatalf("after refused uploads: restore %+v, initialized %v", st, n.initialized())
	}

	// A snapshot damaged halfway starts, fails and writes nothing; the
	// administrator can then choose other files.
	damaged := slices.Clone(plain)
	damaged[len(damaged)/2] ^= 0xff
	n.expectRestore(http.StatusAccepted, "", damaged, a.kit, "")
	if st := n.waitRestore(); st.State != backup.RestoreFailed || st.ErrorCode != backup.CodeSnapshotCorrupt {
		t.Fatalf("damaged snapshot: %+v", st)
	}
	if n.initialized() {
		t.Fatal("a failed restore initialized the instance")
	}
	var count int
	if err := dst.DB.Pool.QueryRow(context.Background(), `select (select count(*) from users) + (select count(*) from secrets) + (select count(*) from audit_events)`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("a failed restore wrote %d rows", count)
	}

	// The encrypted snapshot with its backup private key and the recovery
	// code, typed in lower case without separators.
	typed := "code:" + strings.ToLower(strings.ReplaceAll(recoveryCodeOf(t, a.kit), "-", ""))
	n.expectRestore(http.StatusAccepted, "", enc, typed, id.String())
	st = n.waitRestore()
	if st.State != backup.RestoreSucceeded || st.RowsTotal == 0 || st.RowsWritten != st.RowsTotal || st.Fingerprint != a.fingerprint ||
		st.SourceVersion != Version || st.TargetVersion != Version || st.Upgrade {
		t.Fatalf("restore = %+v", st)
	}
	if !n.initialized() {
		t.Fatal("the restored instance is not initialized")
	}
	n.expectRestore(http.StatusConflict, "already_initialized", enc, a.kit, id.String())
	n.expect(http.StatusConflict, "already_initialized", "POST", "/setup/recovery-kit", nil)

	// Everyone logs in again. Neither the old command-line login nor alice's
	// browser session carries over, though both instances share one Redis
	// here, as when only the database of an instance is lost.
	machineClient(t, dst.Server, cliToken).expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/cli/whoami", nil)
	stale := &client{t: t, base: dst.Server.URL + "/api/v1", http: c.http}
	stale.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	alice := newClient(t, dst.Server)
	alice.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	alice.login("alice", backupPW)
	ra := adminOf(alice, a.kit, a.fingerprint)
	if ra.org != a.org {
		t.Fatalf("restored organization %s, want %s", ra.org, a.org)
	}
	newClient(t, dst.Server).login("bob", backupPW)

	// The restored instance keeps its root key automatically and starts
	// again with the key its deployment sets.
	var rk rootKeyView
	alice.must("GET", "/instance/root-key", nil, &rk)
	if rk.Custody != "auto" || rk.Shares != 0 || rk.Threshold != 0 {
		t.Fatalf("custody after restore = %+v", rk)
	}
	if _, err := restart(t, dst.Deps.Config); err != nil {
		t.Fatalf("restart after restore: %v", err)
	}
	// Its snapshot files are named apart from the source instance's, which
	// may still push to the same storage targets.
	if snapshotTag(t, dst.DB) == snapshotTag(t, src.DB) {
		t.Fatal("the restored instance names its snapshots like the source instance")
	}

	// Secrets decrypt to the same values, with their history.
	if got := alice.reveal(a.org, dbID); got != "postgres://v2" {
		t.Fatalf("DATABASE_URL = %q", got)
	}
	if got := alice.reveal(a.org, portID); got != "8080" {
		t.Fatalf("PORT = %q", got)
	}
	if got := alice.reveal(a.org, blobID); got != blobValue {
		t.Fatalf("BLOB has %d characters, want %d", len(got), len(blobValue))
	}
	var hist struct {
		Entries []struct {
			Kind string `json:"kind"`
		} `json:"entries"`
	}
	alice.must("GET", dev+"/history", nil, &hist)
	if len(hist.Entries) != 2 {
		t.Fatalf("history has %d entries, want 2", len(hist.Entries))
	}

	// The machine identity logs in with its Secret and reads its values.
	anon := newClient(t, dst.Server)
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	anon.must("POST", "/auth/machine/approle", map[string]string{"client_id": role.AppRole.ClientID, "secret": role.Secret}, &tok)
	var values struct {
		Values []struct {
			Key   string  `json:"key"`
			Value *string `json:"value"`
		} `json:"values"`
	}
	machineClient(t, dst.Server, tok.AccessToken).must("POST", prod+"/values", map[string]any{}, &values)
	if len(values.Values) != 1 || values.Values[0].Value == nil || *values.Values[0].Value != "postgres://prod" {
		t.Fatalf("machine values = %+v", values)
	}

	// The certificate comes back with its private key.
	var export struct {
		Content    []byte `json:"content"`
		PrivateKey bool   `json:"private_key"`
	}
	alice.must("POST", o+"/projects/payment-api/certs/www/export", map[string]string{"format": "pem"}, &export)
	if !export.PrivateKey || !bytes.Contains(export.Content, certFile[:bytes.Index(certFile, []byte("-----END CERTIFICATE-----"))]) {
		t.Fatalf("exported certificate:\n%s", export.Content)
	}
	if got := exportedKey(t, export.Content); !got.Equal(certKey) {
		t.Fatal("the exported private key differs")
	}

	// Backup settings come along; the snapshot records do not.
	ov := ra.overview()
	if ov.Retention != 7 || ov.PublicKey != id.Recipient().String() || len(ov.Targets) != 2 || ov.Targets[0].Name != "dav" || ov.Targets[1].Name != "local" {
		t.Fatalf("restored backup settings = %+v", ov)
	}
	if list := ra.snapshots(); len(list) != 0 {
		t.Fatalf("restored %d snapshot records", len(list))
	}
	// The stored WebDAV password still opens under the new root key.
	davID := ov.Targets[0].ID
	alice.expect(http.StatusNoContent, "", "POST", ra.b+"/targets/test",
		map[string]any{"id": davID, "name": "dav", "kind": "webdav", "endpoint": dav.URL + "/", "username": "envark"})

	// 实例审计 and each organization's audit log record the restore.
	if events := ra.audit("instance.restore"); len(events) != 1 || events[0].Resource != a.fingerprint {
		t.Fatalf("restore events = %+v", events)
	}
	if events := ra.orgAudit("instance.restore"); len(events) != 1 || events[0].Resource != a.fingerprint {
		t.Fatalf("restore events of the organization = %+v", events)
	}

	// The restored instance takes snapshots that the same recovery kit opens.
	ra.lastRun = a.lastRun
	run := ra.snapshot()
	if run["local"].Status != backup.StatusSuccess || run["dav"].Status != backup.StatusSuccess || !run["local"].Encrypted {
		t.Fatalf("snapshot of the restored instance = %+v", run)
	}
	again, err := os.ReadFile(filepath.Join(dir, run["local"].Object))
	if err != nil {
		t.Fatal(err)
	}
	kit, err := backup.ParseKit(a.kit)
	if err != nil {
		t.Fatal(err)
	}
	r, err := backup.Open(bytes.NewReader(again), []age.Identity{id})
	if err != nil {
		t.Fatal(err)
	}
	if r.Header().Fingerprint != a.fingerprint {
		t.Fatalf("fingerprint after restore = %s", r.Header().Fingerprint)
	}
	root, err := r.Unlock(kit)
	if err != nil {
		t.Fatalf("the recovery kit does not open a snapshot of the restored instance: %v", err)
	}
	if !root.Equal(dst.root) {
		t.Fatal("the snapshot escrows another root key than the restored instance's")
	}
}

// newerSnapshot writes an empty snapshot whose schema is newer than this server's.
func newerSnapshot(t *testing.T, plain []byte, root crypto.Key) []byte {
	t.Helper()
	h := snapshotHeader(t, plain)
	h.SchemaVersion++
	var buf bytes.Buffer
	w, err := backup.NewWriter(&buf, h, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func exportedKey(t *testing.T, content []byte) *ecdsa.PrivateKey {
	t.Helper()
	for {
		var b *pem.Block
		b, content = pem.Decode(content)
		if b == nil {
			t.Fatal("no private key in the export")
		}
		if !strings.Contains(b.Type, "PRIVATE KEY") {
			continue
		}
		k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
		if err != nil {
			if ec, err2 := x509.ParseECPrivateKey(b.Bytes); err2 == nil {
				return ec
			}
			t.Fatal(err)
		}
		ec, ok := k.(*ecdsa.PrivateKey)
		if !ok {
			t.Fatalf("private key is %T", k)
		}
		return ec
	}
}

func TestIntegrationBackupRestoreOlderSnapshot(t *testing.T) {
	src := startBackupServer(t, os.Getenv("ENVARK_TEST_DATABASE_URL"), true)
	a := setupBackupAdmin(t, src.Server)
	c, o := a.c, a.o
	c.must("POST", o+"/projects", map[string]any{"name": "payment-api", "environments": []map[string]string{{"name": "dev", "color": "celadon"}}}, nil)
	dev := o + "/projects/payment-api/environments/dev"
	c.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "PORT", "value_type": "text", "value": "8080"},
	}}, nil)
	var view envView
	c.must("GET", dev, nil, &view)
	portID, _ := view.secret("PORT")
	dir := t.TempDir()
	c.must("POST", a.b+"/targets", map[string]any{"name": "local", "kind": "local", "path": dir}, nil)
	c.must("PUT", a.b+"/retention", map[string]int{"retention": 9}, nil)
	snap := a.snapshot()["local"]
	raw, err := os.ReadFile(filepath.Join(dir, snap.Object))
	if err != nil {
		t.Fatal(err)
	}

	// The same data as a server before the retention count would have written it.
	older := olderSnapshot(t, raw, a.kit, "backup_settings", "retention")

	dst := startBackupServer(t, restoreDatabaseURL(t), false)
	n := newClient(t, dst.Server)
	n.expectRestore(http.StatusAccepted, "", older, a.kit, "")
	st := n.waitRestore()
	if st.State != backup.RestoreSucceeded || !st.Upgrade {
		t.Fatalf("restore of an older snapshot = %+v", st)
	}
	alice := newClient(t, dst.Server)
	alice.login("alice", backupPW)
	ra := adminOf(alice, a.kit, a.fingerprint)
	if got := alice.reveal(ra.org, portID); got != "8080" {
		t.Fatalf("PORT = %q", got)
	}
	// The column the older snapshot lacks takes its default.
	if ov := ra.overview(); ov.Retention != backup.DefaultRetention || len(ov.Targets) != 1 {
		t.Fatalf("restored backup settings = %+v", ov)
	}
}

// olderSnapshot rewrites a snapshot as the schema version before the one
// that added column to table.
func olderSnapshot(t *testing.T, raw []byte, kitText, table, column string) []byte {
	t.Helper()
	kit, err := backup.ParseKit(kitText)
	if err != nil {
		t.Fatal(err)
	}
	r, err := backup.Open(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := r.Unlock(kit)
	if err != nil {
		t.Fatal(err)
	}
	body, err := r.Body(root)
	if err != nil {
		t.Fatal(err)
	}
	h := r.Header()
	h.SchemaVersion--
	var buf bytes.Buffer
	w, err := backup.NewWriter(&buf, h, root)
	if err != nil {
		t.Fatal(err)
	}
	current := ""
	for {
		rec, err := body.Next()
		if err != nil {
			t.Fatal(err)
		}
		switch rec.Kind {
		case 'T':
			current = rec.Section.Name
			cols := rec.Section.Columns
			if current == table {
				cols = slices.DeleteFunc(slices.Clone(cols), func(c string) bool { return c == column })
				if len(cols) == len(rec.Section.Columns) {
					t.Fatalf("%s has no column %s", table, column)
				}
			}
			if err := w.Table(current, cols); err != nil {
				t.Fatal(err)
			}
		case 'R':
			row := rec.Row
			if current == table {
				var m map[string]json.RawMessage
				if err := json.Unmarshal(row, &m); err != nil {
					t.Fatal(err)
				}
				delete(m, column)
				if row, err = json.Marshal(m); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Row(row); err != nil {
				t.Fatal(err)
			}
		case 'E':
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			return buf.Bytes()
		}
	}
}
