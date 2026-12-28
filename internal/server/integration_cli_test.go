package server

// End-to-end tests of the command-line login (envark login), the tokens it
// issues and the change stream envarkd follows, against real PostgreSQL and
// Redis. They skip without ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL,
// like the rest of the integration tests.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/testenv"
)

const cliPassword = "correct horse battery"

// testConfigs keeps the configuration of each test server by its URL, so a
// second instance can share its database, Redis and root key.
var testConfigs sync.Map

// replica starts another instance of the server srv, on the same database
// and Redis, as behind a load balancer.
func replica(t *testing.T, srv *httptest.Server) *httptest.Server {
	t.Helper()
	cfg, ok := testConfigs.Load(srv.URL)
	if !ok {
		t.Fatal("not a test server")
	}
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	d, closeAll, err := Open(context.Background(), cfg.(config.Config), log)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := Routes(d)
	other := httptest.NewServer(h)
	t.Cleanup(func() {
		other.Close()
		closeAll()
	})
	return other
}

// cliKit reaches into Redis and PostgreSQL where the API offers no way: to
// skip the polling pace, to move an expiry into the past and to check rows.
type cliKit struct {
	t   *testing.T
	rdb *redis.Client
	db  *db.DB
}

func newCLIKit(t *testing.T) *cliKit {
	t.Helper()
	opt, err := redis.ParseURL(testenv.Get(t).RedisURL)
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(opt)
	d, err := db.Open(context.Background(), testenv.Get(t).DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = rdb.Close()
		d.Close()
	})
	return &cliKit{t: t, rdb: rdb, db: d}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// cliDevice is a started envark login.
type cliDevice struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

type cliRequest struct {
	UserCode   string    `json:"user_code"`
	DeviceName string    `json:"device_name"`
	ExpiresAt  time.Time `json:"expires_at"`
	Status     string    `json:"status"`
}

type issuedCLILogin struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	User        struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
	Orgs []struct {
		Slug string `json:"slug"`
	} `json:"orgs"`
	Device struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"device"`
}

func startCLILogin(c *client, device string) cliDevice {
	c.t.Helper()
	var d cliDevice
	c.must("POST", "/auth/cli/device", map[string]string{"device_name": device}, &d)
	return d
}

// poll asks for the token right away: it clears the pace the server keeps,
// so the test need not wait the 5-second interval between polls.
func (k *cliKit) poll(c *client, d cliDevice, out any) (int, string) {
	k.t.Helper()
	if err := k.rdb.Del(context.Background(), "envark:cli-poll:"+sha256Hex(d.DeviceCode)).Err(); err != nil {
		k.t.Fatal(err)
	}
	return c.do("POST", "/auth/cli/token", map[string]string{"device_code": d.DeviceCode}, out)
}

func (k *cliKit) expectPoll(c *client, d cliDevice, wantStatus int, wantCode string) {
	k.t.Helper()
	if status, code := k.poll(c, d, nil); status != wantStatus || code != wantCode {
		k.t.Fatalf("poll: got %d %q, want %d %q\n%s", status, code, wantStatus, wantCode, c.lastError)
	}
}

// expire moves the expiry of a started login into the past, as if 10
// minutes had gone by.
func (k *cliKit) expire(d cliDevice) {
	k.t.Helper()
	ctx := context.Background()
	key := "envark:cli-request:" + sha256Hex(d.DeviceCode)
	raw, err := k.rdb.Get(ctx, key).Bytes()
	if err != nil {
		k.t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(raw, &r); err != nil {
		k.t.Fatal(err)
	}
	r["e"] = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(r)
	if err := k.rdb.Set(ctx, key, b, redis.KeepTTL).Err(); err != nil {
		k.t.Fatal(err)
	}
}

// loginCLI runs the whole device login: envark starts it, user allows it in
// the browser, envark collects the token.
func (k *cliKit) loginCLI(srv *httptest.Server, user *client, device string) issuedCLILogin {
	k.t.Helper()
	anon := newClient(k.t, srv)
	d := startCLILogin(anon, device)
	user.must("POST", "/auth/cli/requests/"+d.UserCode+"/allow", nil, nil)
	var l issuedCLILogin
	if status, code := k.poll(anon, d, &l); status != http.StatusOK {
		k.t.Fatalf("poll after allowing: %d %s\n%s", status, code, anon.lastError)
	}
	return l
}

// cliTokens counts the command-line logins a user has in the database.
func (k *cliKit) cliTokens(userID string) int {
	k.t.Helper()
	var n int
	if err := k.db.Pool.QueryRow(context.Background(), "select count(*) from cli_tokens where user_id = $1", userID).Scan(&n); err != nil {
		k.t.Fatal(err)
	}
	return n
}

type auditRow struct{ Action, Actor, Resource, Result string }

// auditCLI lists the cli.* records of the organization's audit log, as its
// administrator searches it, oldest first.
func auditCLI(admin *client, org string) []auditRow {
	admin.t.Helper()
	var page struct {
		Events []struct {
			Action   string `json:"action"`
			Actor    string `json:"actor"`
			Resource string `json:"resource"`
			Result   string `json:"result"`
		} `json:"events"`
	}
	admin.must("GET", "/orgs/"+org+"/audit?limit=200", nil, &page)
	var out []auditRow
	for _, e := range slices.Backward(page.Events) {
		if strings.HasPrefix(e.Action, "cli.") {
			out = append(out, auditRow{e.Action, e.Actor, e.Resource, e.Result})
		}
	}
	return out
}

// cliOrg initializes the instance with the administrator alice.
func cliOrg(t *testing.T, srv *httptest.Server) (*client, string) {
	t.Helper()
	alice := newClient(t, srv)
	var kit struct {
		SetupID string `json:"setup_id"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	alice.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": cliPassword},
	}, nil)
	alice.login("alice", cliPassword)
	var me struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &me)
	return alice, me.Orgs[0].Slug
}

// addUser creates a local user and returns its id and a logged-in client.
func addUser(srv *httptest.Server, admin *client, org, name string) (string, *client) {
	admin.t.Helper()
	var u struct {
		ID string `json:"id"`
	}
	admin.must("POST", "/orgs/"+org+"/members", map[string]any{"username": name, "email": name + "@example.com", "password": cliPassword}, &u)
	c := newClient(admin.t, srv)
	c.login(name, cliPassword)
	return u.ID, c
}

func randomCode(t *testing.T, taken ...string) string {
	const alphabet = "BCDFGHJKLMNPQRSTVWXZ"
	for {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		for i := range b {
			b[i] = alphabet[int(b[i])%len(alphabet)]
		}
		code := string(b[:4]) + "-" + string(b[4:])
		if !slices.Contains(taken, code) {
			return code
		}
	}
}

func TestIntegrationCLIDeviceLogin(t *testing.T) {
	t.Parallel()
	srv := testServer(t)
	k := newCLIKit(t)
	alice, org := cliOrg(t, srv)
	anon := newClient(t, srv)

	// envark starts the login: an 8-letter code in two groups, valid 10 minutes.
	d := startCLILogin(anon, "alice-laptop")
	if !regexp.MustCompile(`^[B-DF-HJ-NP-TV-XZ]{4}-[B-DF-HJ-NP-TV-XZ]{4}$`).MatchString(d.UserCode) {
		t.Fatalf("user code %q", d.UserCode)
	}
	if !strings.HasPrefix(d.DeviceCode, "evd_") || d.ExpiresIn != 600 || d.Interval != 5 ||
		d.VerificationURI != "/cli/confirm" || d.VerificationURIComplete != "/cli/confirm?code="+d.UserCode {
		t.Fatalf("start = %+v", d)
	}
	anon.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/auth/cli/device", map[string]string{"device_name": "bad\x07name"})

	// Nobody confirmed yet; polling faster than the interval slows envark down.
	k.expectPoll(anon, d, http.StatusBadRequest, "authorization_pending")
	anon.expect(http.StatusTooManyRequests, "slow_down", "POST", "/auth/cli/token", map[string]string{"device_code": d.DeviceCode})
	k.expectPoll(anon, cliDevice{DeviceCode: "evd_unknown"}, http.StatusGone, "expired_token")
	anon.expect(http.StatusBadRequest, "invalid_grant", "POST", "/auth/cli/token", map[string]string{"device_code": "nope"})

	// The confirmation page needs a logged-in user and reads the code in any case, without the hyphen.
	anon.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/cli/requests/"+d.UserCode, nil)
	var req cliRequest
	alice.must("GET", "/auth/cli/requests/"+strings.ToLower(strings.ReplaceAll(d.UserCode, "-", "")), nil, &req)
	if req.UserCode != d.UserCode || req.DeviceName != "alice-laptop" || req.Status != "pending" || time.Until(req.ExpiresAt) < 9*time.Minute {
		t.Fatalf("request = %+v", req)
	}

	// Allowed once; envark gets the token once.
	alice.must("POST", "/auth/cli/requests/"+d.UserCode+"/allow", nil, &req)
	if req.Status != "allowed" {
		t.Fatalf("after allowing: %+v", req)
	}
	alice.expect(http.StatusConflict, "cli_code_used", "POST", "/auth/cli/requests/"+d.UserCode+"/allow", nil)
	alice.expect(http.StatusConflict, "cli_code_used", "POST", "/auth/cli/requests/"+d.UserCode+"/deny", nil)
	var login issuedCLILogin
	if status, code := k.poll(anon, d, &login); status != http.StatusOK {
		t.Fatalf("poll: %d %s\n%s", status, code, anon.lastError)
	}
	if !strings.HasPrefix(login.AccessToken, "evc_") || login.TokenType != "Bearer" || login.User.Username != "alice" ||
		len(login.Orgs) != 1 || login.Orgs[0].Slug != org || login.Device.Name != "alice-laptop" {
		t.Fatalf("login = %+v", login)
	}
	k.expectPoll(anon, d, http.StatusBadRequest, "invalid_grant")

	cli := machineClient(t, srv, login.AccessToken)
	var who struct {
		User struct {
			Username string `json:"username"`
		} `json:"user"`
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
		Device struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"device"`
	}
	cli.must("GET", "/auth/cli/whoami", nil, &who)
	if who.User.Username != "alice" || len(who.Orgs) != 1 || who.Device.ID != login.Device.ID || who.Device.Name != "alice-laptop" {
		t.Fatalf("whoami = %+v", who)
	}
	var logins struct {
		Logins []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"logins"`
	}
	alice.must("GET", "/me/cli-logins", nil, &logins)
	if len(logins.Logins) != 1 || logins.Logins[0].ID != login.Device.ID {
		t.Fatalf("logins = %+v", logins)
	}

	// Denied: envark is told so, and the code cannot be allowed afterwards.
	d2 := startCLILogin(anon, "build-box")
	alice.must("POST", "/auth/cli/requests/"+d2.UserCode+"/deny", nil, &req)
	if req.Status != "denied" {
		t.Fatalf("after denying: %+v", req)
	}
	k.expectPoll(anon, d2, http.StatusForbidden, "access_denied")
	alice.expect(http.StatusConflict, "cli_code_used", "POST", "/auth/cli/requests/"+d2.UserCode+"/allow", nil)

	// Expired: the page says so, it cannot be allowed, envark gives up.
	d3 := startCLILogin(anon, "old-laptop")
	k.expire(d3)
	alice.must("GET", "/auth/cli/requests/"+d3.UserCode, nil, &req)
	if req.Status != "expired" {
		t.Fatalf("expired request = %+v", req)
	}
	alice.expect(http.StatusGone, "cli_code_expired", "POST", "/auth/cli/requests/"+d3.UserCode+"/allow", nil)
	k.expectPoll(anon, d3, http.StatusGone, "expired_token")

	// Wrong codes: after 10 within 15 minutes the account is refused, even with a right code.
	_, bob := addUser(srv, alice, org, "bob")
	d4 := startCLILogin(anon, "bob-laptop")
	taken := []string{d.UserCode, d2.UserCode, d3.UserCode, d4.UserCode}
	bob.expect(http.StatusNotFound, "cli_code_invalid", "GET", "/auth/cli/requests/AEIO-UAEI", nil)
	for range 9 {
		bob.expect(http.StatusNotFound, "cli_code_invalid", "POST", "/auth/cli/requests/"+randomCode(t, taken...)+"/allow", nil)
	}
	bob.expect(http.StatusTooManyRequests, "rate_limited", "GET", "/auth/cli/requests/"+d4.UserCode, nil)
	bob.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/cli/requests/"+d4.UserCode+"/allow", nil)
	alice.must("GET", "/auth/cli/requests/"+d4.UserCode, nil, &req)
	if req.Status != "pending" {
		t.Fatalf("another user's lookup: %+v", req)
	}

	// Logging out ends the login.
	cli.must("DELETE", "/auth/cli/token", nil, nil)
	cli.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/cli/whoami", nil)

	// The audit log names the user who allowed or denied, and the device.
	want := []auditRow{
		{"cli.login", "alice", "alice-laptop", "success"},
		{"cli.login_denied", "alice", "build-box", "denied"},
		{"cli.logout", "alice", "alice-laptop", "success"},
	}
	if got := auditCLI(alice, org); !slices.Equal(got, want) {
		t.Fatalf("audit = %+v, want %+v", got, want)
	}

	// One address may start 30 logins per 10 minutes; 4 were started above.
	for range 26 {
		startCLILogin(anon, "loop")
	}
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/cli/device", map[string]string{"device_name": "loop"})
}

// cliFixture is an organization with two projects, keys in several folders,
// and bob, who may list and read dev:/db, list dev:/api and list qa.
type cliFixture struct {
	t     *testing.T
	srv   *httptest.Server
	k     *cliKit
	alice *client
	org   string
	o     string
	bobID string
	bob   *client
}

func newCLIFixture(t *testing.T) *cliFixture {
	t.Helper()
	srv := testServer(t)
	f := &cliFixture{t: t, srv: srv, k: newCLIKit(t)}
	f.alice, f.org = cliOrg(t, srv)
	f.o = "/orgs/" + f.org
	a := f.alice
	envs := []map[string]string{{"name": "dev", "color": "celadon"}, {"name": "prod", "color": "indigo"}, {"name": "qa", "color": "mist"}}
	a.must("POST", f.o+"/projects", map[string]any{"name": "payment-api", "environments": envs}, nil)
	a.must("POST", f.o+"/projects", map[string]any{"name": "shared", "environments": envs[1:2]}, nil)
	a.must("POST", f.env("payment-api", "dev")+"/folders", map[string]string{"parent": "/", "name": "db"}, nil)
	a.must("POST", f.env("payment-api", "dev")+"/folders", map[string]string{"parent": "/", "name": "api"}, nil)
	f.create("shared", "prod", "/", "OPENAI_API_KEY", "sk-shared-1")
	f.create("payment-api", "dev", "/", "PORT", "8080")
	f.create("payment-api", "dev", "/db", "DATABASE_URL", "postgres://dev-1")
	f.create("payment-api", "dev", "/db", "OPENAI", "${shared.prod.OPENAI_API_KEY}")
	f.create("payment-api", "dev", "/api", "API_TOKEN", "tok-dev-1")
	f.create("payment-api", "prod", "/", "STRIPE_KEY", "sk-prod-1")
	f.create("payment-api", "qa", "/", "QA_KEY", "qa-1")

	f.bobID, f.bob = addUser(srv, a, f.org, "bob")
	f.grant("user", f.bobID, "dev:/db/*", "list", "read")
	f.grant("user", f.bobID, "dev:/api/*", "list")
	f.grant("user", f.bobID, "qa:/*", "list")
	return f
}

func (f *cliFixture) env(project, env string) string {
	return f.o + "/projects/" + project + "/environments/" + env
}

func (f *cliFixture) grant(subjectType, subjectID, scope string, actions ...string) {
	f.t.Helper()
	f.alice.must("POST", f.o+"/policies", map[string]any{
		"subject_type": subjectType, "subject_id": subjectID, "project": "payment-api", "scope": scope, "actions": actions,
	}, nil)
}

func (f *cliFixture) create(project, env, folder, key, value string) {
	f.t.Helper()
	f.alice.must("POST", f.env(project, env)+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": folder, "key": key, "value_type": "text", "value": value},
	}}, nil)
}

// set updates keys of one environment, as alice, in one batch.
func (f *cliFixture) set(project, env string, kv ...string) {
	f.t.Helper()
	var view envView
	f.alice.must("GET", f.env(project, env), nil, &view)
	var changes []map[string]any
	for i := 0; i < len(kv); i += 2 {
		id, version := view.secret(kv[i])
		if id == "" {
			f.t.Fatalf("no key %s in %s/%s", kv[i], project, env)
		}
		changes = append(changes, map[string]any{"op": "update", "secret_id": id, "expected_version": version, "value_type": "text", "value": kv[i+1]})
	}
	f.alice.must("POST", f.env(project, env)+"/changes", map[string]any{"changes": changes}, nil)
}

func (f *cliFixture) remove(project, env, key string) {
	f.t.Helper()
	var view envView
	f.alice.must("GET", f.env(project, env), nil, &view)
	id, version := view.secret(key)
	f.alice.must("POST", f.env(project, env)+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "delete", "secret_id": id, "expected_version": version},
	}}, nil)
}

// approle creates an AppRole limited to 127.0.0.1 with the given scopes on
// payment-api, and returns an access token of it.
func (f *cliFixture) approle(name string, scopes ...string) string {
	f.t.Helper()
	var created struct {
		AppRole struct {
			ID       string `json:"id"`
			ClientID string `json:"client_id"`
		} `json:"approle"`
		Secret string `json:"secret"`
	}
	f.alice.must("POST", f.o+"/approles", map[string]any{
		"name": name, "ip_allowlist": []string{"127.0.0.1"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 1,
	}, &created)
	for _, s := range scopes {
		f.grant("machine", created.AppRole.ID, s, "list", "read")
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	newClient(f.t, f.srv).must("POST", "/auth/machine/approle", map[string]string{"client_id": created.AppRole.ClientID, "secret": created.Secret}, &tok)
	return tok.AccessToken
}

func TestIntegrationCLITokenAccess(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	login := f.k.loginCLI(f.srv, f.bob, "bob-laptop")
	bob := machineClient(t, f.srv, login.AccessToken)
	dev := f.env("payment-api", "dev")

	// Projects, environments, keys and values, within bob's path policies.
	var projects struct {
		Projects []struct {
			Name string `json:"name"`
		} `json:"projects"`
	}
	bob.must("GET", f.o+"/projects", nil, &projects)
	if len(projects.Projects) != 1 || projects.Projects[0].Name != "payment-api" {
		t.Fatalf("projects = %+v", projects)
	}
	var project struct {
		Environments []struct {
			Name string `json:"name"`
		} `json:"environments"`
	}
	bob.must("GET", f.o+"/projects/payment-api", nil, &project)
	var envNames []string
	for _, e := range project.Environments {
		envNames = append(envNames, e.Name)
	}
	if !slices.Contains(envNames, "dev") || slices.Contains(envNames, "prod") {
		t.Fatalf("environments = %v", envNames)
	}
	bob.expect(http.StatusNotFound, "not_found", "GET", f.o+"/projects/shared", nil)
	bob.expect(http.StatusNotFound, "not_found", "GET", f.env("payment-api", "prod"), nil)

	var view envView
	bob.must("GET", dev, nil, &view)
	var keys []string
	for _, s := range view.Secrets {
		keys = append(keys, s.Folder+" "+s.Key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"/api API_TOKEN", "/db DATABASE_URL", "/db OPENAI"}) {
		t.Fatalf("bob lists %v", keys)
	}
	var values struct {
		Values []struct {
			Key   string  `json:"key"`
			Value *string `json:"value"`
		} `json:"values"`
		Unreadable []struct {
			Key    string `json:"key"`
			Reason string `json:"reason"`
		} `json:"unreadable"`
	}
	bob.must("POST", dev+"/values", map[string]any{}, &values)
	got := map[string]string{}
	for _, v := range values.Values {
		if v.Value != nil {
			got[v.Key] = *v.Value
		}
	}
	if len(got) != 2 || got["DATABASE_URL"] != "postgres://dev-1" || got["OPENAI"] != "sk-shared-1" ||
		len(values.Unreadable) != 1 || values.Unreadable[0].Key != "API_TOKEN" || values.Unreadable[0].Reason != "forbidden" {
		t.Fatalf("values = %+v", values)
	}
	// keys reads only the keys named.
	values.Values, values.Unreadable = nil, nil
	bob.must("POST", dev+"/values", map[string]any{"keys": []string{"OPENAI", "API_TOKEN"}}, &values)
	if len(values.Values) != 1 || values.Values[0].Key != "OPENAI" || len(values.Unreadable) != 1 || values.Unreadable[0].Key != "API_TOKEN" {
		t.Fatalf("values of two keys = %+v", values)
	}
	dbID, _ := view.secret("DATABASE_URL")
	tokID, _ := view.secret("API_TOKEN")
	if v := bob.reveal(f.org, dbID); v != "postgres://dev-1" {
		t.Fatalf("reveal = %q", v)
	}
	bob.expect(http.StatusForbidden, "forbidden", "POST", f.o+"/secrets/"+tokID+"/reveal", map[string]string{"purpose": "show"})
	var all envView
	f.alice.must("GET", dev, nil, &all)
	portID, _ := all.secret("PORT")
	if status, _ := bob.do("POST", f.o+"/secrets/"+portID+"/reveal", map[string]string{"purpose": "show"}, nil); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("reading PORT: %d", status)
	}

	// A command-line login acts with the user's own permissions everywhere:
	// it gets what the Web console session of the same user gets.
	for _, r := range []struct{ method, path string }{
		{"GET", dev + "/history"},
		{"GET", f.o + "/secrets/" + dbID},
		{"GET", f.o + "/secrets/" + tokID},
		{"GET", f.o + "/projects/payment-api/compare?left=dev&right=prod"},
		{"GET", f.o},
		{"GET", f.o + "/members"},
		{"GET", f.o + "/policies"},
		{"GET", f.o + "/audit"},
		{"GET", f.o + "/machines"},
		{"GET", "/me"},
		{"GET", "/instance/root-key"},
	} {
		viaSession, _ := f.bob.do(r.method, r.path, nil, nil)
		viaCLI, _ := bob.do(r.method, r.path, nil, nil)
		if viaCLI != viaSession {
			t.Errorf("%s %s: command-line login got %d, the session %d", r.method, r.path, viaCLI, viaSession)
		}
	}
	// Writes too, under the user's name.
	aliceCLI := machineClient(t, f.srv, f.k.loginCLI(f.srv, f.alice, "alice-laptop").AccessToken)
	aliceCLI.must("POST", dev+"/folders", map[string]string{"parent": "/", "name": "from-cli"}, nil)
	// Operations that confirm identity again cannot be done from the command line.
	aliceCLI.expect(http.StatusForbidden, "reauth_required", "POST", "/instance/root-key/rotation", map[string]any{})

	// The login and account security stay with the Web console.
	refused := []struct{ method, path string }{
		{"POST", "/me/password"},
		{"DELETE", "/me/password"},
		{"POST", "/me/identities/" + login.Device.ID + "/start"},
		{"DELETE", "/me/identities/" + login.Device.ID},
		{"POST", "/me/email/code"},
		{"PUT", "/me/email"},
		{"DELETE", "/me/email"},
		{"PUT", "/me/language"},
		{"POST", "/me/totp"},
		{"GET", "/me/passkeys"},
		{"GET", "/me/cli-logins"},
		{"DELETE", "/me/cli-logins/" + login.Device.ID},
		{"GET", "/auth/cli/requests/BCDF-GHJK"},
		{"POST", "/auth/cli/requests/BCDF-GHJK/allow"},
		{"POST", "/auth/reauth"},
		{"POST", "/auth/logout"},
		{"POST", "/auth/machine/renew"},
		{"GET", "/auth/machine/token"},
	}
	for _, r := range refused {
		bob.expect(http.StatusForbidden, "cli_not_allowed", r.method, r.path, map[string]any{})
	}

	// The command-line endpoints refuse sessions, machine identities and unknown tokens.
	f.bob.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/cli/whoami", nil)
	bot := machineClient(t, f.srv, f.approle("ci", "dev:/db/*"))
	bot.expect(http.StatusForbidden, "machine_not_allowed", "GET", "/auth/cli/whoami", nil)
	bot.expect(http.StatusForbidden, "machine_not_allowed", "DELETE", "/auth/cli/token", nil)
	machineClient(t, f.srv, "evc_"+base64.RawURLEncoding.EncodeToString(make([]byte, 32))).
		expect(http.StatusUnauthorized, "unauthenticated", "GET", f.o+"/projects", nil)

	// Each value bob read is audited under his name.
	var events struct {
		Events []struct {
			ActorType string `json:"actor_type"`
			Actor     string `json:"actor"`
			Resource  string `json:"resource"`
		} `json:"events"`
	}
	f.alice.must("GET", f.o+"/audit?action=secret.read&actor=bob", nil, &events)
	reads := map[string]int{}
	for _, e := range events.Events {
		if e.ActorType != "user" || e.Actor != "bob" {
			t.Fatalf("read recorded as %+v", e)
		}
		reads[e.Resource]++
	}
	// The read of two keys records only OPENAI.
	if len(events.Events) != 4 || reads["payment-api/dev:/db/DATABASE_URL"] != 2 || reads["payment-api/dev:/db/OPENAI"] != 2 {
		t.Fatalf("secret.read events = %+v", events.Events)
	}
}

// expectGone checks that a token no longer works and its row is gone.
func (f *cliFixture) expectGone(token, userID, what string) {
	f.t.Helper()
	c := machineClient(f.t, f.srv, token)
	if status, code := c.do("GET", "/auth/cli/whoami", nil, nil); status != http.StatusUnauthorized || code != "unauthenticated" {
		f.t.Fatalf("%s: whoami %d %q", what, status, code)
	}
	c.expect(http.StatusUnauthorized, "unauthenticated", "POST", f.env("payment-api", "dev")+"/values", map[string]any{})
	if n := f.k.cliTokens(userID); n != 0 {
		f.t.Fatalf("%s: %d command-line logins left in the database", what, n)
	}
}

// insertToken stores a command-line login directly, as for a user of an
// identity provider, who cannot allow a device in this test.
func (f *cliFixture) insertToken(userID, device string) string {
	f.t.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := "evc_" + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	if _, err := f.k.db.Pool.Exec(context.Background(),
		"insert into cli_tokens (id, user_id, token_hash, device_name) values ($1, $2, $3, $4)",
		uuid.NewV7().String(), userID, sum[:], device); err != nil {
		f.t.Fatal(err)
	}
	return token
}

func (f *cliFixture) insertProvider(name string) string {
	f.t.Helper()
	id := uuid.NewV7().String()
	if _, err := f.k.db.Pool.Exec(context.Background(),
		"insert into identity_providers (id, name, issuer, client_id, client_secret, client_secret_key) values ($1, $2, $3, 'envark', '\\x00', '\\x00')",
		id, name, "https://"+name+".example.com"); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func TestIntegrationCLITokenEnds(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	alice := f.alice

	// Logging out on the device.
	tok := f.k.loginCLI(f.srv, f.bob, "laptop")
	machineClient(t, f.srv, tok.AccessToken).must("DELETE", "/auth/cli/token", nil, nil)
	f.expectGone(tok.AccessToken, f.bobID, "logout")

	// Revoking the device in 个人设置; another user's device id is unknown.
	tok = f.k.loginCLI(f.srv, f.bob, "desktop")
	other := f.k.loginCLI(f.srv, alice, "alice-box")
	var logins struct {
		Logins []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"logins"`
	}
	f.bob.must("GET", "/me/cli-logins", nil, &logins)
	if len(logins.Logins) != 1 || logins.Logins[0].Name != "desktop" {
		t.Fatalf("logins = %+v", logins)
	}
	f.bob.expect(http.StatusNotFound, "not_found", "DELETE", "/me/cli-logins/"+other.Device.ID, nil)
	f.bob.must("DELETE", "/me/cli-logins/"+logins.Logins[0].ID, nil, nil)
	f.expectGone(tok.AccessToken, f.bobID, "revoke")
	machineClient(t, f.srv, other.AccessToken).must("GET", "/auth/cli/whoami", nil, nil)

	// A new password ends every device: the users_end_cli_tokens trigger deletes the rows.
	tok = f.k.loginCLI(f.srv, f.bob, "laptop")
	tok2 := f.k.loginCLI(f.srv, f.bob, "desktop")
	f.bob.must("POST", "/me/password", map[string]string{"current": cliPassword, "new": "another horse battery"}, nil)
	f.expectGone(tok.AccessToken, f.bobID, "password change")
	f.expectGone(tok2.AccessToken, f.bobID, "password change")

	// Disabling the user, likewise.
	f.bob.login("bob", "another horse battery")
	tok = f.k.loginCLI(f.srv, f.bob, "laptop")
	alice.must("POST", f.o+"/members/bob/disable", nil, nil)
	f.expectGone(tok.AccessToken, f.bobID, "disable")
	alice.must("POST", f.o+"/members/bob/enable", nil, nil)

	// An administrator setting a new password ends them too, and so does
	// giving up a login method.
	f.bob.login("bob", "another horse battery")
	tok = f.k.loginCLI(f.srv, f.bob, "laptop")
	alice.must("PUT", f.o+"/members/bob/password", map[string]string{"password": "third horse battery"}, nil)
	f.expectGone(tok.AccessToken, f.bobID, "password reset")
	f.bob.login("bob", "third horse battery")
	tok = f.k.loginCLI(f.srv, f.bob, "laptop")
	okta := f.insertProvider("okta")
	if _, err := f.k.db.Pool.Exec(context.Background(), "insert into user_identities (user_id, idp_id, subject) values ($1, $2, 'bob')", f.bobID, okta); err != nil {
		t.Fatal(err)
	}
	f.bob.must("DELETE", "/me/identities/"+okta, nil, nil)
	f.expectGone(tok.AccessToken, f.bobID, "unbinding an identity")

	// The trigger itself, for any code path that changes the password.
	sso := f.insertToken(f.bobID, "sso-laptop")
	if _, err := f.k.db.Pool.Exec(context.Background(), "update users set password_hash = 'x' where id = $1", f.bobID); err != nil {
		t.Fatal(err)
	}
	f.expectGone(sso, f.bobID, "password set in SQL")

	// A login idle for 90 days ends and leaves the device list.
	tok = f.k.loginCLI(f.srv, alice, "idle-box")
	if _, err := f.k.db.Pool.Exec(context.Background(), "update cli_tokens set last_used_at = now() - interval '91 days', created_at = now() - interval '100 days' where device_name = 'idle-box'"); err != nil {
		t.Fatal(err)
	}
	alice.must("GET", "/me/cli-logins", nil, &logins)
	if len(logins.Logins) != 1 || logins.Logins[0].Name != "alice-box" {
		t.Fatalf("logins after idling = %+v", logins)
	}
	machineClient(t, f.srv, tok.AccessToken).expect(http.StatusUnauthorized, "unauthenticated", "GET", "/auth/cli/whoami", nil)

	var revokes int
	for _, r := range auditCLI(f.alice, f.org) {
		if r.Action == "cli.revoke" {
			revokes++
			if r.Actor != "bob" || r.Resource != "desktop" {
				t.Fatalf("revoke recorded as %+v", r)
			}
		}
	}
	if revokes != 1 {
		t.Fatalf("%d cli.revoke records", revokes)
	}
}

// sseEvent is one Server-Sent Event.
type sseEvent struct{ ID, Name, Data string }

// sseStream reads GET /orgs/{org}/changes.
type sseStream struct {
	t      *testing.T
	events chan sseEvent
	cancel context.CancelFunc
}

// openChanges opens the change stream of org with a bearer token. query is
// appended to the path; lastID resumes after an event.
func openChanges(t *testing.T, srv *httptest.Server, org, token, query, lastID string) *sseStream {
	t.Helper()
	s, status := tryChanges(t, srv, org, token, query, lastID)
	if status != http.StatusOK {
		t.Fatalf("open change stream: %d", status)
	}
	return s
}

func tryChanges(t *testing.T, srv *httptest.Server, org, token, query, lastID string) (*sseStream, int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/orgs/"+org+"/changes"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "text/event-stream")
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return nil, resp.StatusCode
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	s := &sseStream{t: t, events: make(chan sseEvent, 64), cancel: cancel}
	go func() {
		defer resp.Body.Close()
		defer close(s.events)
		sc := bufio.NewScanner(resp.Body)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if ev.Name != "" || ev.Data != "" {
					s.events <- ev
				}
				ev = sseEvent{}
				continue
			}
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "id":
				ev.ID = value
			case "event":
				ev.Name = value
			case "data":
				ev.Data += value
			}
		}
	}()
	t.Cleanup(cancel)
	return s, http.StatusOK
}

func (s *sseStream) close() { s.cancel() }

// next waits for the next event.
func (s *sseStream) next() sseEvent {
	s.t.Helper()
	select {
	case ev, ok := <-s.events:
		if !ok {
			s.t.Fatal("the change stream ended")
		}
		return ev
	case <-time.After(5 * time.Second):
		s.t.Fatal("no event within 5 seconds")
	}
	return sseEvent{}
}

// quiet checks that no event arrives for a moment.
func (s *sseStream) quiet(d time.Duration) {
	s.t.Helper()
	select {
	case ev, ok := <-s.events:
		if ok {
			s.t.Fatalf("unexpected event %+v", ev)
		}
	case <-time.After(d):
	}
}

// ended checks that the server ends the stream within d.
func (s *sseStream) ended(d time.Duration) {
	s.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case _, ok := <-s.events:
			if !ok {
				return
			}
		case <-deadline:
			s.t.Fatalf("the change stream is still open after %s", d)
		}
	}
}

type changeEvent struct {
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Keys        []struct {
		Folder string `json:"folder"`
		Key    string `json:"key"`
	} `json:"keys"`
	Deleted bool      `json:"deleted"`
	At      time.Time `json:"at"`
}

// change waits for a change event of project/env naming exactly keys, each
// written folder/KEY, and checks that the data carries no value.
func (s *sseStream) change(project, env string, keys ...string) sseEvent {
	s.t.Helper()
	ev := s.next()
	if ev.Name != "change" || ev.ID == "" {
		s.t.Fatalf("event %+v, want a change", ev)
	}
	var c changeEvent
	if err := json.Unmarshal([]byte(ev.Data), &c); err != nil {
		s.t.Fatalf("change data %s: %v", ev.Data, err)
	}
	var got []string
	for _, k := range c.Keys {
		got = append(got, strings.TrimSuffix(k.Folder, "/")+"/"+k.Key)
	}
	slices.Sort(got)
	slices.Sort(keys)
	if c.Project != project || c.Environment != env || c.Deleted || !slices.Equal(got, keys) || c.At.IsZero() {
		s.t.Fatalf("change %s, want %s/%s %v", ev.Data, project, env, keys)
	}
	var raw map[string]any
	_ = json.Unmarshal([]byte(ev.Data), &raw)
	for field := range raw {
		if !slices.Contains([]string{"project", "environment", "keys", "at"}, field) {
			s.t.Fatalf("change carries %q: %s", field, ev.Data)
		}
	}
	return ev
}

func TestIntegrationCLIChangeStream(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	login := f.k.loginCLI(f.srv, f.bob, "bob-laptop")
	bot := f.approle("envarkd", "dev:/db/*")

	// Unknown organizations, refused tokens and bad filters get no stream.
	if _, status := tryChanges(t, f.srv, "nope", login.AccessToken, "", ""); status != http.StatusNotFound && status != http.StatusForbidden {
		t.Fatalf("unknown org: %d", status)
	}
	if _, status := tryChanges(t, f.srv, f.org, "evc_nope", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("unknown token: %d", status)
	}
	if _, status := tryChanges(t, f.srv, f.org, login.AccessToken, "?env=nope", ""); status != http.StatusUnprocessableEntity {
		t.Fatalf("bad filter: %d", status)
	}

	bobS := openChanges(t, f.srv, f.org, login.AccessToken, "", "")
	botS := openChanges(t, f.srv, f.org, bot, "", "")
	qaS := openChanges(t, f.srv, f.org, login.AccessToken, "?env=payment-api/qa", "")

	// Another user changes keys: the event names the keys each client may list, never values.
	f.set("payment-api", "dev", "DATABASE_URL", "postgres://dev-2", "PORT", "9090")
	first := bobS.change("payment-api", "dev", "/db/DATABASE_URL")
	botS.change("payment-api", "dev", "/db/DATABASE_URL")
	if strings.Contains(first.Data, "postgres://") || strings.Contains(first.Data, "9090") || strings.Contains(first.Data, "PORT") {
		t.Fatalf("event leaks: %s", first.Data)
	}

	// Keys a client cannot list are never named: PORT alone, or prod, sends
	// bob nothing; API_TOKEN, which bob may only list, is named.
	f.set("payment-api", "dev", "PORT", "9091")
	f.set("payment-api", "prod", "STRIPE_KEY", "sk-prod-2")
	f.set("payment-api", "dev", "API_TOKEN", "tok-dev-2")
	bobS.change("payment-api", "dev", "/api/API_TOKEN")

	// A change to a referenced key reaches the environments that reference
	// it; the source environment stays hidden from clients that cannot see it.
	f.set("shared", "prod", "OPENAI_API_KEY", "sk-shared-2")
	bobS.change("payment-api", "dev", "/db/OPENAI")
	botS.change("payment-api", "dev", "/db/OPENAI")

	// Deleting a key names it.
	f.remove("payment-api", "dev", "DATABASE_URL")
	bobS.change("payment-api", "dev", "/db/DATABASE_URL")
	botS.change("payment-api", "dev", "/db/DATABASE_URL")

	// The env filter: the qa stream saw none of the above.
	f.set("payment-api", "qa", "QA_KEY", "qa-2")
	qaS.change("payment-api", "qa", "/QA_KEY")
	bobS.change("payment-api", "qa", "/QA_KEY")

	// Deleting an environment the client can see.
	f.alice.must("DELETE", f.env("payment-api", "qa"), nil, nil)
	ev := bobS.next()
	var c changeEvent
	_ = json.Unmarshal([]byte(ev.Data), &c)
	if ev.Name != "change" || c.Project != "payment-api" || c.Environment != "qa" || !c.Deleted || len(c.Keys) != 0 {
		t.Fatalf("environment deletion: %+v", ev)
	}
	if ev := qaS.next(); !strings.Contains(ev.Data, `"deleted":true`) {
		t.Fatalf("qa stream: %+v", ev)
	}
	botS.quiet(300 * time.Millisecond)

	// Resuming with Last-Event-ID replays what was missed, in order, then goes on live.
	bobS.close()
	f.set("payment-api", "dev", "API_TOKEN", "tok-dev-3")
	f.set("payment-api", "dev", "PORT", "9092")
	f.set("payment-api", "dev", "OPENAI", "sk-local")
	resumed := openChanges(t, f.srv, f.org, login.AccessToken, "", ev.ID)
	resumed.change("payment-api", "dev", "/api/API_TOKEN")
	last := resumed.change("payment-api", "dev", "/db/OPENAI")
	f.create("payment-api", "dev", "/db", "REDIS_URL", "redis://dev")
	resumed.change("payment-api", "dev", "/db/REDIS_URL")
	resumed.close()

	// Missed events that are no longer kept: resync.
	f.set("payment-api", "dev", "API_TOKEN", "tok-dev-4")
	f.set("payment-api", "dev", "REDIS_URL", "redis://dev-2")
	if err := f.k.rdb.XTrimMaxLen(context.Background(), "envark:changes", 1).Err(); err != nil {
		t.Fatal(err)
	}
	trimmed := openChanges(t, f.srv, f.org, login.AccessToken, "", last.ID)
	if ev := trimmed.next(); ev.Name != "resync" || ev.Data != `{"reason":"history_trimmed"}` {
		t.Fatalf("after trimming: %+v", ev)
	}
	f.set("payment-api", "dev", "API_TOKEN", "tok-dev-5")
	trimmed.change("payment-api", "dev", "/api/API_TOKEN")
	invalid := openChanges(t, f.srv, f.org, login.AccessToken, "", "garbage")
	if ev := invalid.next(); ev.Name != "resync" || ev.Data != `{"reason":"invalid_event_id"}` {
		t.Fatalf("invalid id: %+v", ev)
	}

	// Revoking the device ends its stream.
	var logins struct {
		Logins []struct {
			ID string `json:"id"`
		} `json:"logins"`
	}
	f.bob.must("GET", "/me/cli-logins", nil, &logins)
	f.bob.must("DELETE", "/me/cli-logins/"+logins.Logins[0].ID, nil, nil)
	trimmed.ended(30 * time.Second)
	if _, status := tryChanges(t, f.srv, f.org, login.AccessToken, "", ""); status != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", status)
	}
}

// Taking back a path policy sends no change event; at the next heartbeat the
// stream of the identity that held it says to read everything again, so
// envarkd drops what it may no longer read, and ends.
func TestIntegrationCLIChangeStreamAccessChanged(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	bot := f.approle("envarkd", "dev:/db/*")
	var bots struct {
		AppRoles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"approles"`
	}
	f.alice.must("GET", f.o+"/machines", nil, &bots)
	var botID string
	for _, a := range bots.AppRoles {
		if a.Name == "envarkd" {
			botID = a.ID
		}
	}
	var extra struct {
		ID string `json:"id"`
	}
	f.alice.must("POST", f.o+"/policies", map[string]any{
		"subject_type": "machine", "subject_id": botID, "project": "payment-api", "scope": "dev:/api/*", "actions": []string{"list", "read"},
	}, &extra)

	s := openChanges(t, f.srv, f.org, bot, "?env=payment-api/dev", "")
	f.alice.must("DELETE", f.o+"/policies/"+extra.ID, nil, nil)
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev, ok := <-s.events:
			if !ok {
				t.Fatal("the change stream ended")
			}
			if ev.Name == "resync" && ev.Data == `{"reason":"access_changed"}` {
				s.ended(5 * time.Second)
				return
			}
		case <-deadline:
			t.Fatal("no resync within 30 seconds of taking back a path policy")
		}
	}
}

func TestIntegrationCLIChangeStreamReplicas(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	login := f.k.loginCLI(f.srv, f.bob, "bob-laptop")
	other := replica(t, f.srv)
	aliceOther := newClient(t, other)
	aliceOther.login("alice", cliPassword)

	// A change made through one instance reaches a client of the other, and
	// the other way round.
	onOther := openChanges(t, other, f.org, login.AccessToken, "", "")
	onFirst := openChanges(t, f.srv, f.org, login.AccessToken, "", "")
	f.set("payment-api", "dev", "DATABASE_URL", "postgres://dev-2")
	onOther.change("payment-api", "dev", "/db/DATABASE_URL")
	seen := onFirst.change("payment-api", "dev", "/db/DATABASE_URL")

	var view envView
	aliceOther.must("GET", f.env("payment-api", "dev"), nil, &view)
	id, version := view.secret("API_TOKEN")
	aliceOther.must("POST", f.env("payment-api", "dev")+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": id, "expected_version": version, "value_type": "text", "value": "tok-dev-2"},
	}}, nil)
	onFirst.change("payment-api", "dev", "/api/API_TOKEN")
	onOther.change("payment-api", "dev", "/api/API_TOKEN")

	// An event id from one instance resumes on the other: the history is shared.
	resumed := openChanges(t, other, f.org, login.AccessToken, "", seen.ID)
	resumed.change("payment-api", "dev", "/api/API_TOKEN")
	f.set("payment-api", "dev", "OPENAI", "sk-local")
	resumed.change("payment-api", "dev", "/db/OPENAI")
}
