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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
)

func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv, _ := testServerDeps(t)
	return srv
}

// testServerDeps is testServer that also returns the server's dependencies,
// for tests that drive background jobs such as schedulers directly.
func testServerDeps(t *testing.T) (*httptest.Server, Deps) {
	t.Helper()
	dbURL, redisURL := os.Getenv("ENVARK_TEST_DATABASE_URL"), os.Getenv("ENVARK_TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("set ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL to run integration tests")
	}
	ctx := context.Background()
	// Warnings and errors go to the test log, shown when a test fails or with -v.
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
	testConfigs.Store(srv.URL, cfg)
	t.Cleanup(func() {
		srv.Close()
		closeAll()
	})
	return srv, d
}

// client is one browser: it keeps its own cookies.
type client struct {
	t    *testing.T
	base string
	http *http.Client
	// lastError is the body of the last failed response, for failure messages.
	lastError string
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
		c.lastError = string(raw)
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
		c.t.Fatalf("%s %s: %d %s\n%s", method, path, status, code, c.lastError)
	}
}

func (c *client) expect(wantStatus int, wantCode, method, path string, body any) {
	c.t.Helper()
	status, code := c.do(method, path, body, nil)
	if status != wantStatus || code != wantCode {
		c.t.Fatalf("%s %s: got %d %q, want %d %q\n%s", method, path, status, code, wantStatus, wantCode, c.lastError)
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
		Path     string `json:"path"`
		KeyCount int    `json:"key_count"`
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
	if !strings.Contains(kit.Content, "Root key recovery code") {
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
	alice.must("POST", dev+"/folders", map[string]string{"parent": "/", "name": "db"}, nil)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/db", "key": "DATABASE_URL", "value_type": "text", "value": "postgres://v1"},
		{"op": "create", "folder": "/", "key": "PORT", "value_type": "text", "value": "8080"},
	}}, nil)
	// A batch reports a conflict overall and key_exists on the change itself.
	alice.expect(http.StatusConflict, "conflict", "POST", dev+"/changes", map[string]any{"changes": []map[string]any{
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
	// A batch reports a conflict overall and stale on the change itself.
	alice.expect(http.StatusConflict, "conflict", "POST", dev+"/changes", update)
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

	// An empty folder deleted later comes back with a rollback.
	alice.must("POST", dev+"/folders", map[string]string{"parent": "/", "name": "empty"}, nil)
	time.Sleep(10 * time.Millisecond)
	withFolder := time.Now().UTC()
	time.Sleep(10 * time.Millisecond)
	alice.must("DELETE", dev+"/folders?path=/empty", nil, nil)
	folders := func() []string {
		var v struct {
			Folders []struct {
				Path string `json:"path"`
			} `json:"folders"`
		}
		alice.must("GET", dev, nil, &v)
		var out []string
		for _, f := range v.Folders {
			out = append(out, f.Path)
		}
		return out
	}
	if slices.Contains(folders(), "/empty") {
		t.Fatal("the folder is still there")
	}
	preview.Changes = nil
	alice.must("GET", dev+"/rollback?at="+withFolder.Format(time.RFC3339Nano), nil, &preview)
	if len(preview.Changes) != 1 || preview.Changes[0].Change != "restore_folder" {
		t.Fatalf("folder rollback preview = %+v", preview)
	}
	alice.must("POST", dev+"/rollback", map[string]string{"at": withFolder.Format(time.RFC3339Nano)}, nil)
	if !slices.Contains(folders(), "/empty") {
		t.Fatalf("folders after rollback = %v", folders())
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
	type envCount struct {
		Name     string `json:"name"`
		KeyCount int    `json:"key_count"`
	}
	var projects struct {
		Projects []struct {
			Name         string     `json:"name"`
			KeyCount     int        `json:"key_count"`
			Environments []envCount `json:"environments"`
		} `json:"projects"`
	}
	bobc.must("GET", o+"/projects", nil, &projects)
	if len(projects.Projects) != 1 || projects.Projects[0].Name != "payment-api" {
		t.Fatalf("bob sees projects %+v", projects.Projects)
	}
	// Counts take in only the keys bob may list, so they say nothing about
	// PORT beside /db.
	if pr := projects.Projects[0]; pr.KeyCount != 1 || !slices.Equal(pr.Environments, []envCount{{"dev", 1}}) {
		t.Fatalf("bob's project counts %+v", pr)
	}
	var bobProject struct {
		Environments []envCount `json:"environments"`
	}
	bobc.must("GET", o+"/projects/payment-api", nil, &bobProject)
	if !slices.Equal(bobProject.Environments, []envCount{{"dev", 1}}) {
		t.Fatalf("bob's environment counts %+v", bobProject.Environments)
	}
	var bobView envView
	bobc.must("GET", dev, nil, &bobView)
	if len(bobView.Secrets) != 1 || bobView.Secrets[0].Key != "DATABASE_URL" {
		t.Fatalf("bob sees secrets %+v", bobView.Secrets)
	}
	for _, f := range bobView.Folders {
		if want := map[string]int{"/": 0, "/db": 1}[f.Path]; f.KeyCount != want {
			t.Fatalf("bob's count of %s = %d", f.Path, f.KeyCount)
		}
	}
	alice.must("GET", o+"/projects", nil, &projects)
	for _, pr := range projects.Projects {
		if pr.Name == "payment-api" && pr.KeyCount <= 1 {
			t.Fatalf("alice's counts %+v", pr)
		}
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

	// Login method changes: not one's own, not to the same method, only to a provider that exists.
	newLocal := map[string]string{"login_method": "local", "password": "another horse battery"}
	alice.expect(http.StatusConflict, "self_not_allowed", "PUT", o+"/members/alice/login-method", newLocal)
	alice.expect(http.StatusConflict, "login_method_unchanged", "PUT", o+"/members/bob/login-method", newLocal)
	alice.expect(http.StatusUnprocessableEntity, "validation_failed", "PUT", o+"/members/bob/login-method", map[string]string{"login_method": "local", "password": "short"})
	alice.expect(http.StatusUnprocessableEntity, "validation_failed", "PUT", o+"/members/bob/login-method", map[string]string{"login_method": "sso", "idp": "0193a000-0000-7000-8000-00000000a001"})
	bobc.expect(http.StatusForbidden, "forbidden", "PUT", o+"/members/alice/login-method", newLocal)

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

// machineClient calls the API with a machine access token instead of cookies.
func machineClient(t *testing.T, srv *httptest.Server, token string) *client {
	c := newClient(t, srv)
	c.http.Transport = bearer{token: token}
	return c
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func TestIntegrationMachineIdentities(t *testing.T) {
	srv := testServer(t)
	const pw = "correct horse battery"
	alice := newClient(t, srv)
	var kit struct {
		SetupID string `json:"setup_id"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	alice.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": pw},
	}, nil)
	alice.login("alice", pw)
	var me struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &me)
	org := me.Orgs[0].Slug
	o := "/orgs/" + org
	alice.must("POST", o+"/projects", map[string]any{"name": "payment-api", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	prod := o + "/projects/payment-api/environments/prod"
	alice.must("POST", prod+"/folders", map[string]string{"parent": "/", "name": "db"}, nil)
	alice.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "PORT", "value_type": "text", "value": "8080"},
		{"op": "create", "folder": "/db", "key": "DATABASE_URL", "value_type": "text", "value": "postgres://prod"},
	}}, nil)

	// An AppRole reachable from this test only, with one renewal.
	type appRole struct {
		ID       string `json:"id"`
		ClientID string `json:"client_id"`
		Renewals int    `json:"renewals"`
	}
	var created struct {
		AppRole appRole `json:"approle"`
		Secret  string  `json:"secret"`
	}
	settings := map[string]any{"name": "jenkins-deploy", "ip_allowlist": []string{"127.0.0.1"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 1}
	alice.must("POST", o+"/approles", settings, &created)
	alice.expect(http.StatusConflict, "name_taken", "POST", o+"/approles", settings)
	if created.Secret == "" || created.AppRole.ClientID == "" {
		t.Fatalf("created = %+v", created)
	}
	var detail struct {
		AppRole map[string]any `json:"approle"`
	}
	alice.must("GET", o+"/approles/"+created.AppRole.ID, nil, &detail)
	if _, leaked := detail.AppRole["secret"]; leaked {
		t.Fatal("the Secret came back after creation")
	}
	// The validity and the renewal limit default to six months and 12.
	var defaulted struct {
		AppRole struct {
			ExpiresAt   time.Time `json:"expires_at"`
			MaxRenewals int       `json:"max_renewals"`
		} `json:"approle"`
	}
	alice.must("POST", o+"/approles", map[string]any{"name": "defaults", "ip_allowlist": []string{"10.0.0.0/8"}}, &defaulted)
	if want := time.Now().AddDate(0, 6, 0); defaulted.AppRole.MaxRenewals != 12 || defaulted.AppRole.ExpiresAt.Sub(want).Abs() > time.Minute {
		t.Fatalf("defaults = %+v", defaulted.AppRole)
	}

	anon := newClient(t, srv)
	creds := map[string]string{"client_id": created.AppRole.ClientID, "secret": created.Secret}
	anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/machine/approle", map[string]string{"client_id": created.AppRole.ClientID, "secret": "ars_wrong"})
	var tok struct {
		AccessToken string `json:"access_token"`
		Org         string `json:"org"`
		Renewable   bool   `json:"renewable"`
		ExpiresIn   int    `json:"expires_in"`
	}
	anon.must("POST", "/auth/machine/approle", creds, &tok)
	if tok.AccessToken == "" || tok.Org != org || !tok.Renewable {
		t.Fatalf("token = %+v", tok)
	}
	bot := machineClient(t, srv, tok.AccessToken)

	// Without a path policy the machine sees nothing; human-only operations refuse it.
	var projects struct {
		Projects []any `json:"projects"`
	}
	bot.must("GET", o+"/projects", nil, &projects)
	if len(projects.Projects) != 0 {
		t.Fatalf("the machine sees %d projects without a policy", len(projects.Projects))
	}
	bot.expect(http.StatusForbidden, "machine_not_allowed", "GET", "/me", nil)
	bot.expect(http.StatusForbidden, "machine_not_allowed", "POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "X", "value_type": "text", "value": "y"},
	}})
	bot.expect(http.StatusForbidden, "machine_not_allowed", "GET", o+"/machines", nil)

	alice.must("POST", o+"/policies", map[string]any{
		"subject_type": "machine", "subject_id": created.AppRole.ID, "project": "payment-api", "scope": "prod:/db/*", "actions": []string{"list", "read"},
	}, nil)
	var values struct {
		Values []struct {
			Key   string  `json:"key"`
			Value *string `json:"value"`
		} `json:"values"`
	}
	bot.must("POST", prod+"/values", map[string]any{}, &values)
	if len(values.Values) != 1 || values.Values[0].Key != "DATABASE_URL" || values.Values[0].Value == nil || *values.Values[0].Value != "postgres://prod" {
		t.Fatalf("values = %+v", values)
	}

	// One renewal adds an hour to the expiry, then the limit refuses both
	// renewals and logins.
	var renewed struct {
		ExpiresAt time.Time `json:"expires_at"`
	}
	issued := time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	bot.must("POST", "/auth/machine/renew", nil, &renewed)
	if d := renewed.ExpiresAt.Sub(issued.Add(time.Hour)); d.Abs() > 5*time.Second {
		t.Fatalf("renewed until %v, want an hour after %v", renewed.ExpiresAt, issued)
	}
	bot.expect(http.StatusForbidden, "renewal_limit_reached", "POST", "/auth/machine/renew", nil)
	anon.expect(http.StatusForbidden, "renewal_limit_reached", "POST", "/auth/machine/approle", creds)
	bot.must("GET", "/auth/machine/token", nil, nil)

	// A new Secret ends the old one and its tokens and starts the count over.
	var regenerated struct {
		Secret string `json:"secret"`
	}
	alice.must("POST", o+"/approles/"+created.AppRole.ID+"/secret", nil, &regenerated)
	bot.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/machine/token", nil)
	anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/machine/approle", creds)
	anon.must("POST", "/auth/machine/approle", map[string]string{"client_id": created.AppRole.ClientID, "secret": regenerated.Secret}, &tok)

	// Outside the allowlist the token stops working.
	alice.must("PATCH", o+"/approles/"+created.AppRole.ID, map[string]any{"ip_allowlist": []string{"192.0.2.0/24"}}, nil)
	machineClient(t, srv, tok.AccessToken).expect(http.StatusForbidden, "ip_not_allowed", "GET", "/auth/machine/token", nil)

	// Deleting the AppRole takes its policies with it.
	alice.must("DELETE", o+"/approles/"+created.AppRole.ID, nil, nil)
	var policies struct {
		Policies []struct {
			SubjectType string `json:"subject_type"`
		} `json:"policies"`
	}
	alice.must("GET", o+"/policies", nil, &policies)
	for _, p := range policies.Policies {
		// Alice keeps the policy she got for creating the project.
		if p.SubjectType == "machine" {
			t.Fatal("a policy outlived its AppRole")
		}
	}
}
