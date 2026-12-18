package commands

// End-to-end tests of envark and envarkd against a real server on PostgreSQL
// and Redis. They run only when ENVARK_TEST_DATABASE_URL and
// ENVARK_TEST_REDIS_URL are set, and WIPE that database and Redis database,
// like internal/server/integration_test.go. The keychain is the in-memory
// mock TestMain installs (go-keyring's MockInit).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/daemon"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/secretstore"
	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/server"
)

const itPassword = "correct horse battery"

// itServer starts envark-server on a wiped database.
func itServer(t *testing.T) *httptest.Server {
	t.Helper()
	dbURL, redisURL := os.Getenv("ENVARK_TEST_DATABASE_URL"), os.Getenv("ENVARK_TEST_REDIS_URL")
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
	cfg := config.Config{
		DatabaseURL: dbURL, RedisURL: redisURL, MasterKey: crypto.NewKey().Base64(),
		SessionIdle: 30 * time.Minute, SessionMaxAge: 24 * time.Hour,
	}
	d, closeAll, err := server.Open(ctx, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Redis.FlushDB(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	h, _ := server.Routes(d)
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		closeAll()
	})
	return srv
}

// browser is the Web console of one user: it keeps the session cookie.
type browser struct {
	t    *testing.T
	base string
	http *http.Client
}

func newBrowser(t *testing.T, srv *httptest.Server) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, base: srv.URL + "/api/v1", http: &http.Client{Jar: jar}}
}

func (b *browser) must(method, path string, body, out any) {
	b.t.Helper()
	var r io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, b.base+path, r)
	if err != nil {
		b.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 400 {
		b.t.Fatalf("%s %s: %d\n%s", method, path, res.StatusCode, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			b.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// itOrg sets the instance up with the administrator alice and the project
// web, whose dev environment holds the given text keys under /app.
func itOrg(t *testing.T, srv *httptest.Server, keys map[string]string) (*browser, string) {
	t.Helper()
	alice := newBrowser(t, srv)
	var kit struct {
		SetupID string `json:"setup_id"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	alice.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": itPassword},
	}, nil)
	alice.must("POST", "/auth/login", map[string]string{"username": "alice", "password": itPassword}, nil)
	var me struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &me)
	org := me.Orgs[0].Slug
	alice.must("POST", "/orgs/"+org+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "dev", "color": "celadon"}}}, nil)
	dev := "/orgs/" + org + "/projects/web/environments/dev"
	alice.must("POST", dev+"/folders", map[string]string{"parent": "/", "name": "app"}, nil)
	var changes []map[string]any
	for k, v := range keys {
		changes = append(changes, map[string]any{"op": "create", "folder": "/app", "key": k, "value_type": "text", "value": v})
	}
	alice.must("POST", dev+"/changes", map[string]any{"changes": changes}, nil)
	return alice, org
}

// setKey updates a key of web/dev as alice.
func setKey(b *browser, org, key, value string) {
	b.t.Helper()
	dev := "/orgs/" + org + "/projects/web/environments/dev"
	var view struct {
		Secrets []struct {
			ID      string `json:"id"`
			Key     string `json:"key"`
			Version int    `json:"version"`
		} `json:"secrets"`
	}
	b.must("GET", dev, nil, &view)
	for _, s := range view.Secrets {
		if s.Key == key {
			b.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
				{"op": "update", "secret_id": s.ID, "expected_version": s.Version, "value_type": "text", "value": value},
			}}, nil)
			return
		}
	}
	b.t.Fatalf("no key %s", key)
}

func TestIntegrationCLIToolsRun(t *testing.T) {
	srv := itServer(t)
	alice, org := itOrg(t, srv, map[string]string{
		"ENVARK_TEST_HELPER": "1",
		"ENVARK_TEST_PRINT":  "API_KEY,TLS_FILE,ENVARK_CLIENT_SECRET",
		"ENVARK_TEST_EXIT":   "5",
		"API_KEY":            "sk-'quoted' $x",
	})
	dev := "/orgs/" + org + "/projects/web/environments/dev"
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/app", "key": "TLS_FILE", "value_type": "file", "file": []byte("PEM"), "file_name": "tls.pem"},
		{"op": "create", "folder": "/", "key": "LOCKED", "value_type": "text", "value": "no"},
	}}, nil)

	// An AppRole for this host that may read /app and only list the rest.
	var created struct {
		AppRole struct {
			ID       string `json:"id"`
			ClientID string `json:"client_id"`
		} `json:"approle"`
		Secret string `json:"secret"`
	}
	alice.must("POST", "/orgs/"+org+"/approles", map[string]any{
		"name": "ci", "ip_allowlist": []string{"127.0.0.1"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 1,
	}, &created)
	for scope, actions := range map[string][]string{"dev:/*": {"list"}, "dev:/app/*": {"list", "read"}} {
		alice.must("POST", "/orgs/"+org+"/policies", map[string]any{
			"subject_type": "machine", "subject_id": created.AppRole.ID, "project": "web", "scope": scope, "actions": actions,
		}, nil)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The Secret is in envark's own environment too: it must not reach the program.
	t.Setenv(creds.EnvClientSecret, created.Secret)

	run := func(vars map[string]string, args ...string) (int, string, string) {
		e, out, errOut := testEnv(t, t.TempDir(), vars)
		code := e.execute(context.Background(), append([]string{"envark", "run"}, args...))
		return code, out.String(), errOut.String()
	}
	check := func(how string, code int, out, errOut string) {
		t.Helper()
		if code != 5 {
			t.Fatalf("%s: exit code %d\nstdout %s\nstderr %s", how, code, out, errOut)
		}
		for _, want := range []string{"API_KEY=sk-'quoted' $x\n", "TLS_FILE=file:PEM\n", "ENVARK_CLIENT_SECRET=\n"} {
			if !strings.Contains(out, want) {
				t.Fatalf("%s: output lacks %q:\n%s", how, want, out)
			}
		}
		if !strings.Contains(errOut, "1 个键没有读取值的权限或引用已失效，未注入：LOCKED") {
			t.Fatalf("%s: stderr %s", how, errOut)
		}
	}

	// Machine mode with an AppRole.
	approle := map[string]string{
		creds.EnvServer: srv.URL, creds.EnvOrg: org,
		creds.EnvClientID: created.AppRole.ClientID, creds.EnvClientSecret: created.Secret,
	}
	code, out, errOut := run(approle, "-p", "web", "-e", "dev", "--", self)
	check("AppRole", code, out, errOut)

	// Machine mode with ENVARK_TOKEN.
	anon := newBrowser(t, srv)
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	anon.must("POST", "/auth/machine/approle", map[string]string{"client_id": created.AppRole.ClientID, "secret": created.Secret}, &tok)
	token := map[string]string{creds.EnvServer: srv.URL, creds.EnvOrg: org, creds.EnvToken: tok.AccessToken}
	code, out, errOut = run(token, "-p", "web", "-e", "dev", "--", self)
	check("ENVARK_TOKEN", code, out, errOut)

	// A missing program exits with 127; refusals name their cause.
	if code, _, errOut := run(token, "-p", "web", "-e", "dev", "--", "envark-no-such-program"); code != 127 {
		t.Fatalf("missing program: %d %s", code, errOut)
	}
	if code, _, errOut := run(token, "-p", "web", "-e", "prod", "--", self); code != 1 || !strings.Contains(errOut, "找不到组织 "+org+" 中的项目 web 或环境 prod") {
		t.Fatalf("unknown environment: %d %s", code, errOut)
	}
	wrong := map[string]string{creds.EnvServer: srv.URL, creds.EnvOrg: org, creds.EnvClientID: created.AppRole.ClientID, creds.EnvClientSecret: "ars_wrong"}
	if code, _, errOut := run(wrong, "-p", "web", "-e", "dev", "--", self); code != 1 || !strings.Contains(errOut, "Client ID 或 Secret 不正确") {
		t.Fatalf("wrong secret: %d %s", code, errOut)
	}
	alice.must("PATCH", "/orgs/"+org+"/approles/"+created.AppRole.ID, map[string]any{"ip_allowlist": []string{"192.0.2.0/24"}}, nil)
	if code, _, errOut := run(approle, "-p", "web", "-e", "dev", "--", self); code != 1 || !strings.Contains(errOut, "IP 白名单") {
		t.Fatalf("outside the allowlist: %d %s", code, errOut)
	}

	// Every value read is audited under the machine identity: 5 readable
	// values in each of the three runs that read them.
	var events struct {
		Events []struct {
			ActorType string `json:"actor_type"`
			Actor     string `json:"actor"`
		} `json:"events"`
	}
	alice.must("GET", "/orgs/"+org+"/audit?action=secret.read", nil, &events)
	if len(events.Events) != 3*5 {
		t.Fatalf("%d secret.read events, want 15", len(events.Events))
	}
	for _, e := range events.Events {
		if e.ActorType != "machine" || e.Actor != "ci" {
			t.Fatalf("read recorded as %+v", e)
		}
	}
}

// startDaemon runs envarkd in this process on the user's real pipe, with its
// secret files in a temporary directory.
func startTestDaemon(t *testing.T) (*daemon.Daemon, string) {
	t.Helper()
	store := t.TempDir()
	d := &daemon.Daemon{
		Store:     secretstore.At(store),
		Log:       slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelDebug})),
		Version:   "test",
		StatePath: filepath.Join(t.TempDir(), "links.json"),
		Getenv:    func(string) string { return "" },
	}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- d.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-errc:
		case <-time.After(10 * time.Second):
			t.Error("envarkd did not stop")
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case err := <-errc:
			t.Skipf("envarkd cannot listen here (another envarkd runs?): %v", err)
		default:
		}
		res, err := ipc.Call(ctx, ipc.Request{Op: ipc.OpStatus})
		if err == nil {
			if res.Daemon == nil || res.Daemon.PID != os.Getpid() || res.Daemon.Store != store {
				t.Skipf("another envarkd answers on this computer: %+v", res.Daemon)
			}
			return d, store
		}
		if time.Now().After(deadline) {
			t.Fatalf("envarkd does not answer: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func eventually(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", within, what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestIntegrationCLIToolsLink(t *testing.T) {
	if err := secretstore.SymlinksAllowed(); err != nil {
		t.Skip("Windows Developer Mode is off (HKLM\\SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\AppModelUnlock\\AllowDevelopmentWithoutDevLicense is not 1), so the .env link cannot be made: " + err.Error())
	}
	srv := itServer(t)
	alice, org := itOrg(t, srv, map[string]string{"API_KEY": "one", "PORT": "8080"})
	// envark remembers the last server in the user's settings directory.
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	_, store := startTestDaemon(t)

	// envark login: the browser page is "opened" by allowing the code as alice.
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	e, out, errOut := testEnv(t, repo, nil)
	allowed := make(chan error, 1)
	e.openBrowser = func(page string) error {
		u, err := url.Parse(page)
		if err != nil {
			return err
		}
		go func() {
			defer func() { allowed <- nil }()
			alice.must("POST", "/auth/cli/requests/"+u.Query().Get("code")+"/allow", nil, nil)
		}()
		return nil
	}
	if code := e.execute(context.Background(), []string{"envark", "login", "--server", srv.URL, "--device", "test-box"}); code != 0 {
		t.Fatalf("login: %d\n%s\n%s", code, out, errOut)
	}
	<-allowed
	if !strings.Contains(out.String(), "已登录 "+srv.URL+"，账号 alice") {
		t.Fatalf("login output:\n%s", out)
	}
	saved, err := creds.Load(srv.URL)
	if err != nil || !strings.HasPrefix(saved.Token, "evc_") {
		t.Fatalf("keychain: %+v %v", saved, err)
	}
	out.Reset()
	if code := e.execute(context.Background(), []string{"envark", "whoami"}); code != 0 || !strings.Contains(out.String(), "账号：alice") {
		t.Fatalf("whoami: %d\n%s\n%s", code, out, errOut)
	}

	// A regular .env stays, and envark link writes nothing at all.
	own := filepath.Join(repo, ".env")
	if err := os.WriteFile(own, []byte("MINE=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	errOut.Reset()
	if code := e.execute(context.Background(), []string{"envark", "link", "--org", org, "-p", "web", "-e", "dev"}); code == 0 || !strings.Contains(errOut.String(), "项目中已有同名的普通文件") {
		t.Fatalf("link over a regular .env: %d\n%s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(repo, ".envark.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(".envark.yaml written although link failed")
	}
	if exclude, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude")); strings.Contains(string(exclude), "/.env") {
		t.Fatalf("the developer's .env is excluded from Git:\n%s", exclude)
	}
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}

	// envarkd refuses the binding, here a hosted certificate the project does
	// not have: the terminal names it, and every file stays as it was.
	if err := project.Save(repo, &project.Config{
		Server: srv.URL, Org: org, Project: "web", Environment: "dev",
		Certs: []project.CertExport{{Cert: "nope", Path: "tls/nope.pem"}},
	}); err != nil {
		t.Fatal(err)
	}
	yamlBefore, _ := os.ReadFile(filepath.Join(repo, ".envark.yaml"))
	excludeBefore, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	out.Reset()
	errOut.Reset()
	if code := e.execute(context.Background(), []string{"envark", "link", "--env-file", "local.env"}); code == 0 ||
		!strings.Contains(errOut.String(), "找不到项目 web 中的托管证书 nope") || strings.Contains(errOut.String(), "envarkd：") {
		t.Fatalf("link to a missing certificate: %d\n%s\n%s", code, out, errOut)
	}
	if strings.Contains(out.String(), "已写入") {
		t.Fatalf("a refused link reports files written:\n%s", out)
	}
	if yamlAfter, _ := os.ReadFile(filepath.Join(repo, ".envark.yaml")); string(yamlAfter) != string(yamlBefore) {
		t.Fatalf(".envark.yaml changed by a refused link:\n%s", yamlAfter)
	}
	if excludeAfter, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude")); string(excludeAfter) != string(excludeBefore) {
		t.Fatalf(".git/info/exclude changed by a refused link:\n%s", excludeAfter)
	}
	for _, p := range []string{"local.env", ".env", "tls"} {
		if _, err := os.Lstat(filepath.Join(repo, p)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s left behind by a refused link", p)
		}
	}
	if err := os.Remove(filepath.Join(repo, ".envark.yaml")); err != nil {
		t.Fatal(err)
	}

	// envark link: .envark.yaml, the exclude rules, a .env link into the store
	// and a directory of one file per key for Docker Compose.
	out.Reset()
	if code := e.execute(context.Background(), []string{"envark", "link", "--org", org, "-p", "web", "-e", "dev", "--secrets-dir", "./secrets"}); code != 0 {
		t.Fatalf("link: %d\n%s\n%s", code, out, errOut)
	}
	if !strings.Contains(out.String(), "已绑定 "+org+"/web 的 dev 环境（文件夹 /），2 个键") {
		t.Fatalf("link output:\n%s", out)
	}
	// A change right after linking still reaches .env within 5 seconds.
	setKey(alice, org, "API_KEY", "two")

	envLink := filepath.Join(repo, ".env")
	target, err := os.Readlink(envLink)
	if err != nil {
		t.Fatalf(".env is not a link: %v", err)
	}
	if rel, err := filepath.Rel(store, target); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf(".env points to %s, outside the store %s", target, store)
	}
	if _, err := os.Stat(filepath.Join(repo, ".envark.yaml")); err != nil {
		t.Fatal(err)
	}
	exclude, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if !strings.Contains(string(exclude), "/.env") || !strings.Contains(string(exclude), "/secrets") {
		t.Fatalf(".git/info/exclude:\n%s", exclude)
	}
	read := func() string {
		data, _ := os.ReadFile(envLink)
		return string(data)
	}
	eventually(t, 5*time.Second, ".env shows the change made right after linking", func() bool { return strings.Contains(read(), "API_KEY='two'") })
	eventually(t, 5*time.Second, "secrets/API_KEY holds the value", func() bool {
		data, _ := os.ReadFile(filepath.Join(repo, "secrets", "API_KEY"))
		return string(data) == "two"
	})
	if cfg, _ := os.ReadFile(filepath.Join(repo, ".envark.yaml")); !strings.Contains(string(cfg), "secrets_dir: secrets\n") {
		t.Fatalf(".envark.yaml:\n%s", cfg)
	}

	// Later changes, too.
	setKey(alice, org, "PORT", "9090")
	eventually(t, 5*time.Second, ".env shows the new PORT", func() bool { return strings.Contains(read(), "PORT='9090'") })

	out.Reset()
	if code := e.execute(context.Background(), []string{"envark", "status"}); code != 0 {
		t.Fatalf("status: %d\n%s", code, errOut)
	}
	for _, want := range []string{"凭据：命令行登录，账号 alice，设备 test-box", "项目：" + org + "/web，默认环境 dev", "2 个键", "实时同步已连接", "Docker Compose 文件密钥："} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status lacks %q:\n%s", want, out)
		}
	}

	// Revoking the device in 个人设置 wipes the files.
	var logins struct {
		Logins []struct {
			ID string `json:"id"`
		} `json:"logins"`
	}
	alice.must("GET", "/me/cli-logins", nil, &logins)
	alice.must("DELETE", "/me/cli-logins/"+logins.Logins[0].ID, nil, nil)
	eventually(t, 30*time.Second, "files wiped after the login was revoked", func() bool {
		_, err := os.Stat(target)
		return errors.Is(err, os.ErrNotExist)
	})

	// envark unlink removes the link and keeps the binding.
	out.Reset()
	if code := e.execute(context.Background(), []string{"envark", "unlink"}); code != 0 {
		t.Fatalf("unlink: %d\n%s\n%s", code, out, errOut)
	}
	if _, err := os.Lstat(envLink); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(".env link left behind")
	}
	if _, err := os.Stat(filepath.Join(repo, ".envark.yaml")); err != nil {
		t.Fatal(".envark.yaml removed")
	}

	// envark logout deletes the keychain item, even when the server already
	// ended the login.
	out.Reset()
	if code := e.execute(context.Background(), []string{"envark", "logout"}); code != 0 || !strings.Contains(out.String(), "已退出 "+srv.URL) {
		t.Fatalf("logout: %d\n%s\n%s", code, out, errOut)
	}
	if _, err := creds.Load(srv.URL); !errors.Is(err, creds.ErrNotLoggedIn) {
		t.Fatalf("keychain after logout: %v", err)
	}
}
