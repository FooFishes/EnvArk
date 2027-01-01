package server

// End-to-end test of external sync (外部同步) against real PostgreSQL and
// Redis and a fake GitHub Actions API. It skips without
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL, like the rest of the
// integration tests.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/nacl/box"

	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/extsync"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

// fakeGitHub keeps the Actions secrets of one repository, decrypted.
type fakeGitHub struct {
	srv     *httptest.Server
	pub     *[32]byte
	priv    *[32]byte
	mu      sync.Mutex
	secrets map[string]string
	puts    int
	deny    bool
	token   string // accepted
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{secrets: map[string]string{}, token: "ghp_test"}
	g.pub, g.priv, _ = box.GenerateKey(rand.Reader)
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.deny || r.Header.Get("Authorization") != "Bearer "+g.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		const prefix = "/repos/acme/web/actions/secrets/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		switch {
		case name == "public-key":
			_ = json.NewEncoder(w).Encode(map[string]string{"key_id": "k1", "key": base64.StdEncoding.EncodeToString(g.pub[:])})
		case r.Method == http.MethodPut:
			var body struct {
				Value string `json:"encrypted_value"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			sealed, _ := base64.StdEncoding.DecodeString(body.Value)
			plain, ok := box.OpenAnonymous(nil, sealed, g.pub, g.priv)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			g.secrets[name] = string(plain)
			g.puts++
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete:
			if _, ok := g.secrets[name]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(g.secrets, name)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) snapshot() (map[string]string, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return maps.Clone(g.secrets), g.puts
}

type syncTarget struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Location  string `json:"location"`
	ErrorCode string `json:"error_code"`
	Skipped   []struct {
		Folder string `json:"folder"`
		Key    string `json:"key"`
		Reason string `json:"reason"`
	} `json:"skipped"`
	NextRunAt     *time.Time `json:"next_run_at"`
	HasCredential bool       `json:"has_credential"`
}

// getTarget reads a target into a fresh value, so fields left out of the
// answer read as empty.
func getTarget(c *client, path string) syncTarget {
	c.t.Helper()
	var out syncTarget
	c.must("GET", path, nil, &out)
	return out
}

func TestIntegrationSync(t *testing.T) {
	t.Parallel()
	srv, d := testServerDeps(t)
	admin := setupBackupAdmin(t, srv)
	c, o := admin.c, admin.o
	gh := newFakeGitHub(t)
	worker := &extsync.Service{DB: d.DB, Keys: d.Keys, Secrets: &secrets.Service{DB: d.DB, Keys: d.Keys, Log: d.Log}, Providers: providers.Default(), Log: d.Log}
	ctx := context.Background()
	// runDue makes every dirty target due at once, skipping the gathering
	// delay, and runs them.
	runDue := func() {
		t.Helper()
		if _, err := d.DB.Pool.Exec(ctx, "update sync_targets set next_run_at = now() where dirty_at is not null"); err != nil {
			t.Fatal(err)
		}
		worker.RunDue(ctx)
	}

	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	prod := o + "/projects/web/environments/prod"
	c.must("POST", prod+"/folders", map[string]string{"parent": "/", "name": "db"}, nil)
	c.must("POST", prod+"/folders", map[string]string{"parent": "/", "name": "other"}, nil)
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "API_KEY", "value_type": "text", "value": "k1"},
		{"op": "create", "folder": "/", "key": "CERT", "value_type": "file", "file": []byte{1, 2, 3}, "file_name": "c.der"},
		{"op": "create", "folder": "/db", "key": "DATABASE_URL", "value_type": "text", "value": "postgres://a"},
		{"op": "create", "folder": "/db", "key": "DUP", "value_type": "text", "value": "x"},
		{"op": "create", "folder": "/other", "key": "DUP", "value_type": "text", "value": "y"},
		{"op": "create", "folder": "/", "key": "GITHUB_PAT", "value_type": "text", "value": "reserved"},
	}}, nil)
	// A secret someone added at GitHub by hand.
	gh.secrets["MANUAL"] = "kept"

	ts := o + "/sync/targets"
	body := map[string]any{
		"name": "web-prod", "provider": "github", "project": "web", "environment": "prod",
		"settings":   map[string]any{"github": map[string]string{"repository": "acme/web", "api_url": gh.srv.URL}},
		"credential": "ghp_test",
	}
	// 测试连接 with a wrong token, then the right one.
	c.expect(http.StatusUnprocessableEntity, "platform_denied", "POST", ts+"/test", map[string]any{"provider": "github", "settings": body["settings"], "credential": "wrong"})
	c.expect(http.StatusNoContent, "", "POST", ts+"/test", map[string]any{"provider": "github", "settings": body["settings"], "credential": "ghp_test"})
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", ts, map[string]any{
		"name": "bad name", "provider": "github", "project": "web", "environment": "prod",
		"settings": map[string]any{"github": map[string]string{"repository": "no-owner"}}, "credential": "x",
	})
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", ts, map[string]any{
		"name": "x", "provider": "github", "project": "web", "environment": "staging", "settings": body["settings"], "credential": "x",
	})

	var target syncTarget
	c.must("POST", ts, body, &target)
	if target.Status != "pending" || target.Location != "acme/web" || !target.HasCredential {
		t.Fatalf("new target = %+v", target)
	}
	c.expect(http.StatusConflict, "name_taken", "POST", ts, body)

	// The first run pushes every key in scope; duplicates and reserved names are left out.
	runDue()
	got, puts := gh.snapshot()
	want := map[string]string{"API_KEY": "k1", "CERT": "AQID", "DATABASE_URL": "postgres://a", "MANUAL": "kept"}
	if !maps.Equal(got, want) {
		t.Fatalf("GitHub has %v, want %v", got, want)
	}
	target = getTarget(c, ts+"/"+target.ID)
	if target.Status != "failure" || target.ErrorCode != "keys_skipped" || target.NextRunAt != nil {
		t.Fatalf("after first run: %+v", target)
	}
	var skipped []string
	for _, s := range target.Skipped {
		skipped = append(skipped, s.Folder+s.Key+":"+s.Reason)
	}
	slices.Sort(skipped)
	if !slices.Equal(skipped, []string{"/GITHUB_PAT:name_reserved", "/dbDUP:duplicate_name", "/otherDUP:duplicate_name"}) {
		t.Fatalf("skipped %v", skipped)
	}

	// Removing the clashes: the next run is clean. Unchanged values are not pushed again.
	var view envView
	c.must("GET", prod, nil, &view)
	pat, _ := view.secret("GITHUB_PAT")
	var dupOther string
	for _, s := range view.Secrets {
		if s.Key == "DUP" && s.Folder == "/other" {
			dupOther = s.ID
		}
	}
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "delete", "secret_id": pat, "expected_version": 1},
		{"op": "delete", "secret_id": dupOther, "expected_version": 1},
	}}, nil)
	runDue()
	got, puts2 := gh.snapshot()
	if got["DUP"] != "x" || puts2 != puts+1 {
		t.Fatalf("after removing clashes: %v, %d puts (was %d)", got, puts2, puts)
	}
	target = getTarget(c, ts+"/"+target.ID)
	if target.Status != "success" || len(target.Skipped) != 0 {
		t.Fatalf("after clean run: %+v", target)
	}

	// Changing a value pushes it; deleting a key deletes what EnvArk pushed.
	apiKey, v := view.secret("API_KEY")
	dbURL, _ := view.secret("DATABASE_URL")
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": apiKey, "expected_version": v, "value_type": "text", "value": "k2"},
		{"op": "delete", "secret_id": dbURL, "expected_version": 1},
	}}, nil)
	runDue()
	got, _ = gh.snapshot()
	want = map[string]string{"API_KEY": "k2", "CERT": "AQID", "DUP": "x", "MANUAL": "kept"}
	if !maps.Equal(got, want) {
		t.Fatalf("GitHub has %v, want %v", got, want)
	}

	// A reference elsewhere: changing the source pushes the referring key.
	c.must("POST", o+"/projects", map[string]any{"name": "shared", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	shared := o + "/projects/shared/environments/prod"
	c.must("POST", shared+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "OPENAI_API_KEY", "value_type": "text", "value": "sk-1"},
	}}, nil)
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "OPENAI", "value_type": "text", "value": "${shared.prod.OPENAI_API_KEY}"},
	}}, nil)
	runDue()
	var sharedView envView
	c.must("GET", shared, nil, &sharedView)
	src, sv := sharedView.secret("OPENAI_API_KEY")
	c.must("POST", shared+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": src, "expected_version": sv, "value_type": "text", "value": "sk-2"},
	}}, nil)
	runDue()
	if got, _ = gh.snapshot(); got["OPENAI"] != "sk-2" {
		t.Fatalf("referring key at GitHub = %q", got["OPENAI"])
	}

	// The platform refuses the token: the run fails and is retried later.
	gh.mu.Lock()
	gh.deny = true
	gh.mu.Unlock()
	c.must("POST", ts+"/"+target.ID+"/run", nil, nil)
	worker.RunDue(ctx)
	target = getTarget(c, ts+"/"+target.ID)
	if target.Status != "failure" || target.ErrorCode != "platform_denied" || target.NextRunAt == nil || time.Until(*target.NextRunAt) < 30*time.Second {
		t.Fatalf("after denied run: %+v", target)
	}
	gh.mu.Lock()
	gh.deny = false
	gh.mu.Unlock()

	// The retry, made due now, pushes every key again: someone may have
	// changed them at GitHub.
	_, before := gh.snapshot()
	if _, err := d.DB.Pool.Exec(ctx, "update sync_targets set next_run_at = now()"); err != nil {
		t.Fatal(err)
	}
	// A sealed server leaves the due target alone, without failing it.
	sealed := &extsync.Service{DB: d.DB, Keys: seal.NewSealedKeyring(), Secrets: worker.Secrets, Providers: providers.Default(), Log: d.Log}
	if n := sealed.RunDue(ctx); n != 0 {
		t.Fatalf("a sealed server ran %d targets", n)
	}
	worker.RunDue(ctx)
	if _, after := gh.snapshot(); after-before != 4 {
		t.Fatalf("retry pushed %d keys, want all 4", after-before)
	}
	if target = getTarget(c, ts+"/"+target.ID); target.Status != "success" || target.NextRunAt != nil {
		t.Fatalf("after retry: %+v", target)
	}

	// A run started by a change fails too: its retry also pushes every key,
	// not only the changed one.
	gh.mu.Lock()
	gh.deny = true
	gh.mu.Unlock()
	c.must("GET", shared, nil, &sharedView)
	src, sv = sharedView.secret("OPENAI_API_KEY")
	c.must("POST", shared+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": src, "expected_version": sv, "value_type": "text", "value": "sk-3"},
	}}, nil)
	if _, err := d.DB.Pool.Exec(ctx, "update sync_targets set next_run_at = now()"); err != nil {
		t.Fatal(err)
	}
	worker.RunDue(ctx)
	if target = getTarget(c, ts+"/"+target.ID); target.Status != "failure" {
		t.Fatalf("after denied change run: %+v", target)
	}
	gh.mu.Lock()
	gh.deny = false
	gh.mu.Unlock()
	_, before = gh.snapshot()
	if _, err := d.DB.Pool.Exec(ctx, "update sync_targets set next_run_at = now()"); err != nil {
		t.Fatal(err)
	}
	worker.RunDue(ctx)
	if got, after := gh.snapshot(); after-before != 4 || got["OPENAI"] != "sk-3" {
		t.Fatalf("retry of a change run pushed %d keys (OPENAI %q), want all 4", after-before, got["OPENAI"])
	}

	// Renaming keeps what was pushed; the credential stays when left empty.
	c.must("PATCH", ts+"/"+target.ID, map[string]any{"name": "web-production", "settings": body["settings"]}, nil)
	worker.RunDue(ctx)
	if target = getTarget(c, ts+"/"+target.ID); target.Status != "success" || target.Name != "web-production" {
		t.Fatalf("after rename: %+v", target)
	}

	// The environment cannot be deleted while a target is bound to it.
	c.expect(http.StatusConflict, "sync_targets_bound", "DELETE", prod, nil)
	c.expect(http.StatusConflict, "sync_targets_bound", "DELETE", o+"/projects/web", nil)

	// Deleting the target with remove_pushed deletes only what EnvArk pushed.
	c.expect(http.StatusNoContent, "", "DELETE", ts+"/"+target.ID+"?remove_pushed=true", nil)
	if got, _ = gh.snapshot(); !maps.Equal(got, map[string]string{"MANUAL": "kept"}) {
		t.Fatalf("GitHub after deleting the target: %v", got)
	}
	var list struct {
		Targets []syncTarget `json:"targets"`
	}
	c.must("GET", ts, nil, &list)
	if len(list.Targets) != 0 {
		t.Fatalf("targets left: %+v", list.Targets)
	}
	c.expect(http.StatusNoContent, "", "DELETE", prod, nil)
}
