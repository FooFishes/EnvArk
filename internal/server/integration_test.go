package server

// End-to-end test of the HTTP API against real PostgreSQL and Redis.
//
// It runs only when ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL are
// set, and it WIPES that database and Redis database first. For example:
//
//	docker compose up -d postgres redis   (then expose their ports), or any
//	scratch PostgreSQL 16+ and Redis 7+, then
//	ENVARK_TEST_DATABASE_URL=postgres://... ENVARK_TEST_REDIS_URL=redis://... go test ./internal/server/

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
)

func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	dbURL, redisURL := os.Getenv("ENVARK_TEST_DATABASE_URL"), os.Getenv("ENVARK_TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("set ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL to run integration tests")
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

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

	cfg := config.Config{
		DatabaseURL: dbURL, RedisURL: redisURL, MasterKey: crypto.NewKey().Base64(),
		SessionIdle: 30 * time.Minute, SessionMaxAge: 24 * time.Hour,
	}
	d, closeAll, err := Open(ctx, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Redis.FlushDB(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	h, _ := Routes(d)
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		closeAll()
	})
	return srv
}

// client is one browser: it keeps its own cookies.
type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T, srv *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: srv.URL + "/api/v1", http: &http.Client{Jar: jar}}
}

// do sends a request and decodes the JSON answer into out (when not nil). It
// returns the status and the problem code, if any.
func (c *client) do(method, path string, body, out any) (int, string) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, r)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		var p struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(raw, &p)
		return resp.StatusCode, p.Code
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			c.t.Fatalf("%s %s: decode %s: %v", method, path, raw, err)
		}
	}
	return resp.StatusCode, ""
}

// must fails the test unless the request succeeds.
func (c *client) must(method, path string, body, out any) {
	c.t.Helper()
	if status, code := c.do(method, path, body, out); status >= 400 {
		c.t.Fatalf("%s %s: %d %s", method, path, status, code)
	}
}

func (c *client) expect(wantStatus int, wantCode, method, path string, body any) {
	c.t.Helper()
	status, code := c.do(method, path, body, nil)
	if status != wantStatus || code != wantCode {
		c.t.Fatalf("%s %s: got %d %q, want %d %q", method, path, status, code, wantStatus, wantCode)
	}
}

func (c *client) login(user, password string) {
	c.t.Helper()
	var out struct {
		MFARequired bool `json:"mfa_required"`
	}
	c.must("POST", "/auth/login", map[string]string{"username": user, "password": password}, &out)
	if out.MFARequired {
		c.t.Fatalf("%s: unexpected second factor", user)
	}
}

type envView struct {
	Folders []struct {
		Path string `json:"path"`
	} `json:"folders"`
	Secrets []struct {
		ID      string `json:"id"`
		Folder  string `json:"folder"`
		Key     string `json:"key"`
		Version int    `json:"version"`
	} `json:"secrets"`
}

func (e envView) secret(key string) (id string, version int) {
	for _, s := range e.Secrets {
		if s.Key == key {
			return s.ID, s.Version
		}
	}
	return "", 0
}

func (c *client) reveal(org, id string) string {
	c.t.Helper()
	var out struct {
		Value *string `json:"value"`
	}
	c.must("POST", "/orgs/"+org+"/secrets/"+id+"/reveal", map[string]string{"purpose": "show"}, &out)
	if out.Value == nil {
		c.t.Fatal("reveal returned no value")
	}
	return *out.Value
}

func TestIntegrationSecretsAndMembers(t *testing.T) {
	srv := testServer(t)
	const pw = "correct horse battery"
	alice := newClient(t, srv)

	// First run: the instance is not initialized.
	var meta struct {
		Initialized bool `json:"initialized"`
		APIVersion  int  `json:"api_version"`
	}
	alice.must("GET", "/meta", nil, &meta)
	if meta.Initialized || meta.APIVersion != 1 {
		t.Fatalf("meta = %+v", meta)
	}
	var kit struct {
		SetupID string `json:"setup_id"`
		Content string `json:"content"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	if !strings.Contains(kit.Content, "根密钥恢复码") {
		t.Fatalf("recovery kit lacks the recovery code:\n%s", kit.Content)
	}
	alice.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": pw},
	}, nil)
	alice.expect(http.StatusConflict, "already_initialized", "POST", "/setup/recovery-kit", nil)

	alice.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "alice", "password": "wrong password"})
	alice.login("alice", pw)
	var me struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &me)
	if len(me.Orgs) != 1 {
		t.Fatalf("alice has %d organizations", len(me.Orgs))
	}
	org := me.Orgs[0].Slug
	o := "/orgs/" + org

	// Projects, environments and a first batch of changes.
	envs := []map[string]string{{"name": "dev", "color": "celadon"}, {"name": "prod", "color": "indigo"}}
	alice.must("POST", o+"/projects", map[string]any{"name": "payment-api", "environments": envs}, nil)
	alice.expect(http.StatusConflict, "name_taken", "POST", o+"/projects", map[string]any{"name": "payment-api", "environments": envs})
	alice.must("POST", o+"/projects", map[string]any{"name": "shared", "environments": envs[1:]}, nil)

	dev := o + "/projects/payment-api/environments/dev"
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/db", "key": "DATABASE_URL", "value_type": "text", "value": "postgres://v1"},
		{"op": "create", "folder": "/", "key": "PORT", "value_type": "text", "value": "8080"},
	}}, nil)
	alice.expect(http.StatusConflict, "key_exists", "POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "PORT", "value_type": "text", "value": "9090"},
	}})

	var view envView
	alice.must("GET", dev, nil, &view)
	dbID, dbVersion := view.secret("DATABASE_URL")
	portID, _ := view.secret("PORT")
	if dbID == "" || portID == "" || dbVersion != 1 {
		t.Fatalf("environment = %+v", view)
	}
	if got := alice.reveal(org, dbID); got != "postgres://v1" {
		t.Fatalf("DATABASE_URL = %q", got)
	}
	time.Sleep(20 * time.Millisecond)
	beforeUpdate := time.Now().UTC()
	time.Sleep(20 * time.Millisecond)

	// Update, then a stale update of the same version.
	update := map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": dbID, "expected_version": 1, "value_type": "text", "value": "postgres://v2"},
	}}
	alice.must("POST", dev+"/changes", update, nil)
	alice.expect(http.StatusConflict, "stale", "POST", dev+"/changes", update)
	if got := alice.reveal(org, dbID); got != "postgres://v2" {
		t.Fatalf("DATABASE_URL after update = %q", got)
	}

	// History and environment rollback.
	var hist struct {
		Entries []struct {
			Kind string `json:"kind"`
		} `json:"entries"`
	}
	alice.must("GET", dev+"/history", nil, &hist)
	if len(hist.Entries) != 2 {
		t.Fatalf("history has %d entries, want 2", len(hist.Entries))
	}
	at := beforeUpdate.Format(time.RFC3339Nano)
	var preview struct {
		Changes []struct {
			Key    string `json:"key"`
			Change string `json:"change"`
		} `json:"changes"`
	}
	alice.must("GET", dev+"/rollback?at="+at, nil, &preview)
	if len(preview.Changes) != 1 || preview.Changes[0].Key != "DATABASE_URL" || preview.Changes[0].Change != "update" {
		t.Fatalf("rollback preview = %+v", preview)
	}
	alice.must("POST", dev+"/rollback", map[string]string{"at": at}, nil)
	if got := alice.reveal(org, dbID); got != "postgres://v1" {
		t.Fatalf("DATABASE_URL after rollback = %q", got)
	}

	// A reference to another project.
	alice.must("POST", o+"/projects/shared/environments/prod/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "OPENAI_API_KEY", "value_type": "text", "value": "sk-test"},
	}}, nil)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "OPENAI", "value_type": "text", "value": "${shared.prod.OPENAI_API_KEY}"},
	}}, nil)
	alice.must("GET", dev, nil, &view)
	refID, _ := view.secret("OPENAI")
	if got := alice.reveal(org, refID); got != "sk-test" {
		t.Fatalf("reference reads %q", got)
	}

	// Members: bob may list and read /db in dev only, through a group.
	var bob struct {
		ID string `json:"id"`
	}
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": pw}, &bob)
	alice.expect(http.StatusConflict, "name_taken", "POST", o+"/members", map[string]any{"username": "BOB", "password": pw})
	var group struct {
		Group struct {
			ID          string `json:"id"`
			MemberCount int    `json:"member_count"`
		} `json:"group"`
	}
	alice.must("POST", o+"/groups", map[string]any{"name": "backend", "members": []string{"bob"}}, &group)
	if group.Group.MemberCount != 1 {
		t.Fatalf("group = %+v", group)
	}
	var scope struct {
		Count int `json:"count"`
	}
	alice.must("GET", o+"/scope-preview?project=payment-api&scope=dev:/db/*", nil, &scope)
	if scope.Count != 1 {
		t.Fatalf("scope dev:/db/* matches %d keys, want 1", scope.Count)
	}
	alice.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", o+"/policies", map[string]any{
		"subject_type": "group", "subject_id": group.Group.ID, "project": "payment-api", "scope": "qa:/*", "actions": []string{"list"},
	})
	alice.must("POST", o+"/policies", map[string]any{
		"subject_type": "group", "subject_id": group.Group.ID, "project": "payment-api", "scope": "dev:/db/*", "actions": []string{"list", "read"},
	}, nil)

	bobc := newClient(t, srv)
	bobc.login("bob", pw)
	var projects struct {
		Projects []struct {
			Name string `json:"name"`
		} `json:"projects"`
	}
	bobc.must("GET", o+"/projects", nil, &projects)
	if len(projects.Projects) != 1 || projects.Projects[0].Name != "payment-api" {
		t.Fatalf("bob sees projects %+v", projects.Projects)
	}
	var bobView envView
	bobc.must("GET", dev, nil, &bobView)
	if len(bobView.Secrets) != 1 || bobView.Secrets[0].Key != "DATABASE_URL" {
		t.Fatalf("bob sees secrets %+v", bobView.Secrets)
	}
	if got := bobc.reveal(org, dbID); got != "postgres://v1" {
		t.Fatalf("bob reads %q", got)
	}
	if status, _ := bobc.do("POST", o+"/secrets/"+portID+"/reveal", map[string]string{"purpose": "show"}, nil); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("bob reading PORT: %d", status)
	}
	if status, _ := bobc.do("POST", dev+"/changes", update, nil); status != http.StatusForbidden && status != http.StatusUnprocessableEntity {
		t.Fatalf("bob writing: %d", status)
	}
	bobc.expect(http.StatusForbidden, "forbidden", "GET", o+"/members", nil)

	// The last organization administrator cannot be removed.
	var detail struct {
		Member struct {
			Roles []struct {
				Role struct {
					ID string `json:"id"`
				} `json:"role"`
				BindingID string `json:"binding_id"`
			} `json:"roles"`
		} `json:"member"`
	}
	alice.must("GET", o+"/members/alice", nil, &detail)
	adminBinding := ""
	for _, r := range detail.Member.Roles {
		if r.Role.ID == "org_admin" {
			adminBinding = r.BindingID
		}
	}
	if adminBinding == "" {
		t.Fatalf("alice has no org_admin grant: %+v", detail)
	}
	alice.expect(http.StatusConflict, "last_org_admin", "DELETE", o+"/role-bindings/"+adminBinding, nil)
	alice.expect(http.StatusConflict, "self_not_allowed", "POST", o+"/members/alice/disable", nil)

	// Disabling bob ends his session.
	alice.must("POST", o+"/members/bob/disable", nil, nil)
	bobc.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	bobc.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "bob", "password": pw})

	// Reads are audited.
	var events struct {
		Events []struct {
			Action string `json:"action"`
		} `json:"events"`
	}
	alice.must("GET", o+"/audit?action=secret.read", nil, &events)
	if len(events.Events) < 4 {
		t.Fatalf("%d secret.read events, want at least 4", len(events.Events))
	}
	for _, e := range events.Events {
		if e.Action != "secret.read" {
			t.Fatalf("filter returned %q", e.Action)
		}
	}
}
