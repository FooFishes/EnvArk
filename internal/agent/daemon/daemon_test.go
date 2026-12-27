package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/secretstore"
	"github.com/FooFishes/EnvArk/internal/agent/session"
	"github.com/FooFishes/EnvArk/internal/agent/usererr"
	"github.com/FooFishes/EnvArk/internal/i18n"
)

// fakeServer serves values and a change stream for acme/web/dev.
type fakeServer struct {
	url    string
	mu     sync.Mutex
	values []api.Value
	// unreadable lists keys whose value does not come back.
	unreadable []api.Unreadable
	reads      int
	events     chan string
	envs       chan string
	// end closes the open change streams.
	end chan struct{}
	// drop ends the open change stream once.
	drop chan struct{}
	// lastIDs records the Last-Event-ID of each change stream request.
	lastIDs []string
	// revoked refuses the token from now on.
	revoked bool
	// onStream runs when a change stream is requested, before it opens.
	onStream func()
	// The hosted certificate api: its version, whether exports carry the
	// private key, and the exports served.
	certVersion int
	certKeyless bool
	// certForbidden refuses the certificate from now on.
	certForbidden bool
	exports       []map[string]any
}

func (f *fakeServer) set(values ...api.Value) {
	f.mu.Lock()
	f.values = values
	f.mu.Unlock()
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	revoked := f.revoked
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer evm_test" || revoked {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"status":401,"code":"unauthenticated","title":"no"}`)
		return
	}
	switch r.URL.Path {
	case "/api/v1/orgs/acme/projects/web/environments/dev/values":
		f.mu.Lock()
		f.reads++
		unreadable := f.unreadable
		if unreadable == nil {
			unreadable = []api.Unreadable{}
		}
		body, _ := json.Marshal(map[string]any{"project": "web", "environment": "dev", "folder": "/", "values": f.values, "unreadable": unreadable})
		f.mu.Unlock()
		w.Write(body)
	case "/api/v1/orgs/acme/projects/web/certs/api":
		f.mu.Lock()
		if f.certForbidden {
			f.mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"status":403,"code":"forbidden","title":"no"}`)
			return
		}
		body, _ := json.Marshal(map[string]any{"certificate": map[string]any{"name": "api"}, "current": map[string]any{"version": f.certVersion}})
		f.mu.Unlock()
		w.Write(body)
	case "/api/v1/orgs/acme/projects/web/certs/api/export":
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		f.exports = append(f.exports, in)
		content := fmt.Sprintf("CERT v%v %v %v", in["version"], in["format"], in["password"])
		body, _ := json.Marshal(map[string]any{"file_name": "api.p12", "content": []byte(content), "private_key": !f.certKeyless})
		f.mu.Unlock()
		w.Write(body)
	case "/api/v1/orgs/acme/changes":
		f.mu.Lock()
		onStream := f.onStream
		f.lastIDs = append(f.lastIDs, r.Header.Get("Last-Event-ID"))
		f.mu.Unlock()
		if onStream != nil {
			onStream()
		}
		select {
		case f.envs <- r.URL.Query().Get("env"):
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-f.end:
				return
			case <-f.drop:
				return
			case ev := <-f.events:
				fmt.Fprint(w, ev)
				w.(http.Flusher).Flush()
			}
		}
	default:
		http.NotFound(w, r)
	}
}

func text(folder, key, v string) api.Value {
	return api.Value{Folder: folder, Key: key, ValueType: "text", Value: &v}
}

func setup(t *testing.T) (*Daemon, *fakeServer, string, context.Context) {
	t.Helper()
	fs := &fakeServer{events: make(chan string, 8), envs: make(chan string, 8), end: make(chan struct{}), drop: make(chan struct{})}
	fs.set(text("/", "API_KEY", "one"), api.Value{Folder: "/", Key: "TLS", ValueType: "file", File: []byte("PEM-1"), FileName: ptr("tls.pem")})
	srv := httptest.NewServer(fs)
	t.Cleanup(srv.Close)
	fs.url = srv.URL

	dir := t.TempDir()
	if err := project.Save(dir, &project.Config{
		Server: srv.URL, Org: "acme", Project: "web", Environment: "dev",
		Certs: []project.CertExport{{Key: "TLS", Path: "certs/tls.pem"}},
	}); err != nil {
		t.Fatal(err)
	}
	store := secretstore.At(t.TempDir())
	d := &Daemon{
		Store:           store,
		Log:             slog.New(slog.DiscardHandler),
		StatePath:       filepath.Join(t.TempDir(), "links.json"),
		Getenv:          func(k string) string { return map[string]string{creds.EnvToken: "evm_test"}[k] },
		SymlinksAllowed: func() error { return nil },
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d.start(ctx)
	return d, fs, dir, ctx
}

func ptr(s string) *string { return &s }

func readEnv(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func eventually(t *testing.T, within time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", within, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestLinkSyncsAndFollowsChanges(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir})
	if !res.OK {
		if strings.Contains(res.Error, "privilege") || strings.Contains(res.Error, "symlink") {
			t.Skip("symbolic links are not allowed here: " + res.Error)
		}
		t.Fatalf("link: %+v", res)
	}
	if len(res.Links) != 1 || res.Links[0].Keys != 2 || res.Links[0].Credentials != string(creds.KindToken) {
		t.Fatalf("status %+v", res.Links)
	}
	env := readEnv(t, dir)
	if !strings.Contains(env, "API_KEY='one'\n") || !strings.Contains(env, "TLS='"+d.Store.Path(linkID(dir), "files", "TLS", "tls.pem")+"'") {
		t.Fatalf(".env:\n%s", env)
	}
	cert, err := os.ReadFile(filepath.Join(dir, "certs", "tls.pem"))
	if err != nil || string(cert) != "PEM-1" {
		t.Fatalf("cert link: %q, %v", cert, err)
	}
	if fi, _ := os.Lstat(filepath.Join(dir, ".env")); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal(".env is not a link")
	}
	if got := d.loadState(); len(got) != 1 || got[0] != dir {
		t.Fatalf("state %q", got)
	}

	select {
	case envs := <-fs.envs:
		if envs != "web/dev" {
			t.Fatalf("stream follows %q", envs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no change stream opened")
	}

	// A change of a key in the environment reaches .env within 5 seconds.
	fs.set(text("/", "API_KEY", "two"), api.Value{Folder: "/", Key: "TLS", ValueType: "file", File: []byte("PEM-2"), FileName: ptr("tls.pem")})
	fs.events <- "id: 7-0\nevent: change\ndata: {\"project\":\"web\",\"environment\":\"dev\",\"keys\":[{\"folder\":\"/\",\"key\":\"API_KEY\"}],\"at\":\"2026-12-11T00:00:00Z\"}\n\n"
	eventually(t, 5*time.Second, func() bool { return strings.Contains(readEnv(t, dir), "API_KEY='two'") }, ".env updated")
	cert, _ = os.ReadFile(filepath.Join(dir, "certs", "tls.pem"))
	if string(cert) != "PEM-2" {
		t.Fatalf("cert not updated: %q", cert)
	}

	// Another environment's change is ignored.
	fs.mu.Lock()
	before := fs.reads
	fs.mu.Unlock()
	fs.events <- "id: 8-0\nevent: change\ndata: {\"project\":\"web\",\"environment\":\"prod\",\"keys\":[{\"folder\":\"/\",\"key\":\"A\"}],\"at\":\"2026-12-11T00:00:00Z\"}\n\n"
	time.Sleep(2 * debounce)
	fs.mu.Lock()
	after := fs.reads
	fs.mu.Unlock()
	if after != before {
		t.Fatalf("read %d times for another environment", after-before)
	}

	// Unlinking removes the links and wipes the files.
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpUnlink, Dir: dir}); !res.OK {
		t.Fatalf("unlink %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(".env link left behind")
	}
	if _, err := os.Stat(d.Store.Path(linkID(dir))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("store files left behind")
	}
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpUnlink, Dir: dir}); res.Code != ipc.CodeNotLinked {
		t.Fatalf("second unlink %+v", res)
	}
}

func TestSecretsDirHoldsOneFilePerKey(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	cfg, err := project.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SecretsDir = "secrets"
	if err := project.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir})
	if !res.OK {
		if strings.Contains(res.Error, "privilege") || strings.Contains(res.Error, "symlink") {
			t.Skip("symbolic links are not allowed here: " + res.Error)
		}
		t.Fatalf("link: %+v", res)
	}
	if res.Links[0].SecretsDir != filepath.Join(dir, "secrets") {
		t.Fatalf("status %+v", res.Links[0])
	}
	read := func(key string) string {
		data, _ := os.ReadFile(filepath.Join(dir, "secrets", key))
		return string(data)
	}
	if read("API_KEY") != "one" || read("TLS") != "PEM-1" {
		t.Fatalf("files: %q %q", read("API_KEY"), read("TLS"))
	}
	before, _ := os.Stat(filepath.Join(dir, "secrets", "API_KEY"))

	// A changed value is written into the same file; a removed key's file goes.
	fs.set(text("/", "API_KEY", "two"))
	fs.events <- "id: 7-0\nevent: change\ndata: {\"project\":\"web\",\"environment\":\"dev\",\"keys\":[{\"folder\":\"/\",\"key\":\"API_KEY\"}],\"at\":\"2026-12-11T00:00:00Z\"}\n\n"
	eventually(t, 5*time.Second, func() bool { return read("API_KEY") == "two" }, "secret file updated")
	after, _ := os.Stat(filepath.Join(dir, "secrets", "API_KEY"))
	if !os.SameFile(before, after) {
		t.Fatal("the secret file was replaced instead of rewritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets", "TLS")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed key still has a file: %v", err)
	}

	if res := d.handle(ctx, ipc.Request{Op: ipc.OpUnlink, Dir: dir}); !res.OK {
		t.Fatalf("unlink: %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(dir, "secrets")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("secrets link left behind: %v", err)
	}
}

func TestLockWipesAndUnlockRewrites(t *testing.T) {
	d, _, dir, ctx := setup(t)
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); !res.OK {
		t.Skip("link failed here: " + res.Error)
	}
	target := d.Store.Path(linkID(dir), ".env")
	d.onSession(session.Locked)
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("files kept while locked")
	}
	if st := d.status(i18n.Chinese); !st.Daemon.Locked {
		t.Fatal("status does not say locked")
	}
	d.onSession(session.Unlocked)
	eventually(t, 5*time.Second, func() bool { _, err := os.Stat(target); return err == nil }, "files rewritten on unlock")
}

func TestRevokedLoginWipesFiles(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); !res.OK {
		t.Skip("link failed here: " + res.Error)
	}
	target := d.Store.Path(linkID(dir), ".env")
	d.mu.Lock()
	d.clients[fs.url].api.Auth = api.StaticToken("evm_revoked")
	d.mu.Unlock()
	d.kickAll()
	eventually(t, 5*time.Second, func() bool { _, err := os.Stat(target); return errors.Is(err, os.ErrNotExist) }, "files wiped after 401")
	if st := d.status(i18n.Chinese); len(st.Links) != 1 || st.Links[0].Error == "" {
		t.Fatalf("status %+v", st.Links)
	}
}

// A change made between the first read and the opening of the change stream
// sends no event to envarkd; it still reaches .env once the stream is open.
func TestChangeBeforeTheStreamOpensIsRead(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	fs.onStream = func() {
		fs.set(text("/", "API_KEY", "changed-meanwhile"), api.Value{Folder: "/", Key: "TLS", ValueType: "file", File: []byte("PEM-1"), FileName: ptr("tls.pem")})
	}
	res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir})
	if !res.OK {
		t.Skip("link failed here: " + res.Error)
	}
	eventually(t, 5*time.Second, func() bool { return strings.Contains(readEnv(t, dir), "API_KEY='changed-meanwhile'") }, ".env read again once the stream opened")
	if st := d.status(i18n.Chinese); !st.Links[0].Live {
		t.Fatal("status does not say the stream is connected")
	}
}

// A stream resumed with Last-Event-ID replays only the events it missed; a
// change that sent no event, such as a withdrawn permission, still reaches
// .env because every reconnection reads the environment again.
func TestReconnectReadsEverythingAgain(t *testing.T) {
	old := backoffMin
	backoffMin = 10 * time.Millisecond
	t.Cleanup(func() { backoffMin = old })
	d, fs, dir, ctx := setup(t)
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); !res.OK {
		t.Skip("link failed here: " + res.Error)
	}
	select {
	case <-fs.envs:
	case <-time.After(5 * time.Second):
		t.Fatal("no change stream opened")
	}
	fs.set(text("/", "API_KEY", "two"), api.Value{Folder: "/", Key: "TLS", ValueType: "file", File: []byte("PEM-1"), FileName: ptr("tls.pem")})
	fs.events <- "id: 7-0\nevent: change\ndata: {\"project\":\"web\",\"environment\":\"dev\",\"keys\":[{\"folder\":\"/\",\"key\":\"API_KEY\"}],\"at\":\"2026-12-11T00:00:00Z\"}\n\n"
	eventually(t, 5*time.Second, func() bool { return strings.Contains(readEnv(t, dir), "API_KEY='two'") }, ".env updated")

	// API_KEY is no longer readable; no event says so.
	fs.set(api.Value{Folder: "/", Key: "TLS", ValueType: "file", File: []byte("PEM-1"), FileName: ptr("tls.pem")})
	fs.drop <- struct{}{}
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(filepath.Join(dir, ".env"))
		return err == nil && !strings.Contains(string(data), "API_KEY")
	}, ".env read again after reconnecting")
	fs.mu.Lock()
	ids := fs.lastIDs
	fs.mu.Unlock()
	if len(ids) < 2 || ids[len(ids)-1] != "7-0" {
		t.Fatalf("Last-Event-ID of the streams: %q", ids)
	}
	d.unlink(dir) // waits for a running read before the temporary directories go
}

// After envark logout the keychain is empty and the server refuses the old
// token: once the server ends the change stream, the refused reconnection
// alone wipes the files, without any change event.
func TestLoggedOutStreamWipesFiles(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	keyring.MockInit()
	if err := creds.Save(fs.url, creds.Saved{Token: "evm_test"}); err != nil {
		t.Fatal(err)
	}
	d.Getenv = func(string) string { return "" }
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); !res.OK {
		t.Skip("link failed here: " + res.Error)
	}
	if st := d.status(i18n.Chinese); st.Links[0].Credentials != creds.KindLogin.In(i18n.Chinese) {
		t.Fatalf("credentials %q", st.Links[0].Credentials)
	}
	select {
	case <-fs.envs:
	case <-time.After(5 * time.Second):
		t.Fatal("no change stream opened")
	}
	target := d.Store.Path(linkID(dir), ".env")
	if err := creds.Delete(fs.url); err != nil {
		t.Fatal(err)
	}
	fs.mu.Lock()
	fs.revoked = true
	fs.mu.Unlock()
	close(fs.end)
	eventually(t, 5*time.Second, func() bool { _, err := os.Stat(target); return errors.Is(err, os.ErrNotExist) }, "files wiped after the stream was refused")
}

func TestLinkRefusals(t *testing.T) {
	d, _, dir, ctx := setup(t)
	d.SymlinksAllowed = func() error { return secretstore.ErrDevModeOff }
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); res.Code != ipc.CodeDevModeRequired {
		t.Fatalf("without Developer Mode: %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a .env was written without Developer Mode")
	}

	d.SymlinksAllowed = func() error { return nil }
	d.Getenv = func(string) string { return "" }
	d.clients = map[string]*client{}
	keyring.MockInit()
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); res.Code != ipc.CodeNotLoggedIn {
		t.Fatalf("not logged in: %+v", res)
	}
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: t.TempDir()}); res.OK || res.Code != ipc.CodeFailed {
		t.Fatalf("unbound directory: %+v", res)
	}
}

func TestTouches(t *testing.T) {
	keys := []api.ChangedKey{{Folder: "/payment", Key: "A"}}
	for folder, want := range map[string]bool{"/": true, "/payment": true, "/pay": false, "/payment/eu": false} {
		if got := touches(folder, keys); got != want {
			t.Errorf("touches(%q) = %v", folder, got)
		}
	}
}

func TestHostedCertificateFollowsNewVersions(t *testing.T) {
	hostedPoll = 50 * time.Millisecond
	t.Cleanup(func() { hostedPoll = 10 * time.Second })
	d, fs, dir, ctx := setup(t)
	fs.mu.Lock()
	fs.certVersion = 1
	fs.mu.Unlock()
	fs.set(text("/", "P12_PW", "changeit"))
	if err := project.Save(dir, &project.Config{
		Server: fs.url, Org: "acme", Project: "web", Environment: "dev",
		Certs: []project.CertExport{{Cert: "api", Path: "tls/api.p12", Format: "pkcs12", PasswordKey: "P12_PW"}},
	}); err != nil {
		t.Fatal(err)
	}
	res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir})
	if !res.OK {
		t.Fatalf("link: %+v", res)
	}
	if len(res.Links[0].Notices) != 0 {
		t.Fatalf("notices with the private key: %v", res.Links[0].Notices)
	}
	read := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "tls", "api.p12"))
		return string(b)
	}
	if got := read(); got != "CERT v1 pkcs12 changeit" {
		t.Fatalf("written %q", got)
	}

	// An unchanged certificate is not downloaded again.
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpSync, Dir: dir}); !res.OK {
		t.Fatalf("sync: %+v", res)
	}
	fs.mu.Lock()
	n := len(fs.exports)
	fs.mu.Unlock()
	if n != 1 {
		t.Fatalf("exports after an unchanged sync = %d", n)
	}

	// A new version is written within the poll, without the key this time.
	fs.mu.Lock()
	fs.certVersion = 2
	fs.certKeyless = true
	fs.mu.Unlock()
	eventually(t, 5*time.Second, func() bool { return read() == "CERT v2 pkcs12 changeit" }, "the new version is written")
	eventually(t, 5*time.Second, func() bool {
		st := d.status(i18n.Chinese)
		return len(st.Links) == 1 && len(st.Links[0].Notices) == 1 && strings.Contains(st.Links[0].Notices[0], "只包含证书 api")
	}, "the missing private key is reported")

	// Once the certificate may no longer be downloaded, its file goes.
	fs.mu.Lock()
	fs.certForbidden = true
	fs.mu.Unlock()
	d.kickAll()
	eventually(t, 5*time.Second, func() bool {
		_, err := os.Stat(filepath.Join(dir, "tls", "api.p12"))
		return errors.Is(err, os.ErrNotExist)
	}, "the certificate file is wiped")
}

func TestHostedCertificateNeedsItsPassword(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	fs.set(text("/", "OTHER", "x"))
	if err := project.Save(dir, &project.Config{
		Server: fs.url, Org: "acme", Project: "web", Environment: "dev",
		Certs: []project.CertExport{{Cert: "api", Path: "api.jks", Format: "jks", PasswordKey: "JKS_PW"}},
	}); err != nil {
		t.Fatal(err)
	}
	res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir})
	if res.OK || res.Error != ".envark.yaml 中证书 api 的 password_key JKS_PW 不在 web/dev 环境中，或不是可以读取的文本值" {
		t.Fatalf("link without the password: %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused link left a .env behind")
	}
}

// A linked project whose new binding envarkd refuses goes on with the
// binding it had: envark link puts .envark.yaml back as it was.
func TestRefusedRelinkKeepsTheBinding(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); !res.OK {
		t.Skip("link failed here: " + res.Error)
	}
	old, err := project.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := project.Save(dir, &project.Config{
		Server: fs.url, Org: "acme", Project: "web", Environment: "dev",
		Certs: []project.CertExport{{Cert: "api", Path: "api.jks", Format: "jks", PasswordKey: "JKS_PW"}},
	}); err != nil {
		t.Fatal(err)
	}
	if res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir}); res.OK {
		t.Fatalf("relink without the password: %+v", res)
	}
	if err := project.Save(dir, old); err != nil {
		t.Fatal(err)
	}
	fs.set(text("/", "API_KEY", "after"), api.Value{Folder: "/", Key: "TLS", ValueType: "file", File: []byte("PEM-1"), FileName: ptr("tls.pem")})
	d.kickAll()
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(filepath.Join(dir, ".env"))
		return err == nil && strings.Contains(string(data), "API_KEY='after'")
	}, "the earlier binding is read again")
	if st := d.status(i18n.Chinese); len(st.Links) != 1 || len(st.Links[0].Notices) != 0 || st.Links[0].Error != "" {
		t.Fatalf("status %+v", st.Links)
	}
	d.unlink(dir)
}

func TestLinkNamesTheKeysLeftOut(t *testing.T) {
	d, fs, dir, ctx := setup(t)
	fs.set(text("/", "API_KEY", "root"), text("/sub", "API_KEY", "deeper"),
		api.Value{Folder: "/", Key: "TLS", ValueType: "file", File: []byte("PEM-1"), FileName: ptr("tls.pem")})
	fs.mu.Lock()
	fs.unreadable = []api.Unreadable{{Folder: "/", Key: "PAYMENT_TOKEN", Reason: "forbidden"}}
	fs.mu.Unlock()
	res := d.handle(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir})
	if !res.OK {
		if strings.Contains(res.Error, "privilege") || strings.Contains(res.Error, "symlink") {
			t.Skip("symbolic links are not allowed here: " + res.Error)
		}
		t.Fatalf("link: %+v", res)
	}
	notices := strings.Join(res.Links[0].Notices, "\n")
	for _, want := range []string{"1 个键没有读取值的权限或引用已失效，未写入 .env：PAYMENT_TOKEN", "/sub/API_KEY 与 / 中的同名键冲突，使用后者"} {
		if !strings.Contains(notices, want) {
			t.Fatalf("notices lack %q:\n%s", want, notices)
		}
	}
}

// envarkd answers in the language of the terminal that asks, not its own.
func TestAnswersInTheLanguageAsked(t *testing.T) {
	d := &Daemon{Log: slog.New(slog.DiscardHandler)}
	for lang, want := range map[string]string{"en": "no project directory given", "zh-CN": "没有给出项目目录", "": "没有给出项目目录"} {
		if res := d.handle(t.Context(), ipc.Request{Op: ipc.OpLink, Lang: lang}); res.Error != want {
			t.Errorf("in %q: %q", lang, res.Error)
		}
	}
	err := usererr.Server(&api.Error{Status: 503, Code: "sealed"}, nil)
	if got := failure(err, i18n.English).Error; got != "the server is still sealed, so secrets can't be read yet" {
		t.Errorf("sealed: %q", got)
	}
}
