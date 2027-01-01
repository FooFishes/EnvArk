package server

// End-to-end test of pushing with the instance's GitHub App, against real
// PostgreSQL and Redis and a fake GitHub that checks what EnvArk proves.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/extsync"
	"github.com/FooFishes/EnvArk/internal/providers/githubapp"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

const (
	appToken  = "ghs_short_lived"
	userToken = "ghu_member"
)

// fakeGitHubApp is GitHub around the app: creating it, a member authorizing
// it, and tokens of its installation 77, which reaches acme/web (id 501).
type fakeGitHubApp struct {
	srv       *httptest.Server
	secrets   *fakeGitHub
	key       *rsa.PrivateKey
	challenge string // of the last authorization
	revoked   int
	minted    []map[string]any
	gone      bool // uninstalled
}

func newFakeGitHubApp(t *testing.T) *fakeGitHubApp {
	g := &fakeGitHubApp{secrets: newFakeGitHub(t)}
	g.secrets.token = appToken
	g.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("POST /app-manifests/made/conversions", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		reply(w, map[string]any{
			"id": 42, "slug": "envark-acme", "name": "EnvArk acme", "owner": map[string]string{"login": "acme"},
			"html_url": "https://github.com/apps/envark-acme", "client_id": "Iv1.abc", "client_secret": "app-secret",
			"pem": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(g.key)})),
		})
	})
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("client_id") != "Iv1.abc" || r.FormValue("client_secret") != "app-secret" || r.FormValue("code") != "member" ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			reply(w, map[string]string{"error": "bad_verification_code"})
			return
		}
		reply(w, map[string]string{"access_token": userToken})
	})
	mux.HandleFunc("DELETE /applications/Iv1.abc/token", func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user == "Iv1.abc" && pass == "app-secret" {
			g.revoked++
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /user/installations", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+userToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reply(w, map[string]any{"installations": []map[string]any{
			{"id": 77, "suspended_at": nil}, {"id": 78, "suspended_at": "2026-01-01T00:00:00Z"},
		}})
	})
	mux.HandleFunc("GET /user/installations/77/repositories", func(w http.ResponseWriter, _ *http.Request) {
		repo := func(id int, name string, admin, archived bool) map[string]any {
			return map[string]any{"id": id, "full_name": name, "private": true, "archived": archived, "permissions": map[string]bool{"admin": admin, "push": true, "pull": true}}
		}
		reply(w, map[string]any{"repositories": []map[string]any{
			repo(501, "acme/web", true, false), repo(502, "acme/only-push", false, false), repo(503, "acme/old", true, true),
		}})
	})
	mux.HandleFunc("POST /app/installations/77/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		if g.gone || !g.signedByApp(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.minted = append(g.minted, body)
		w.WriteHeader(http.StatusCreated)
		reply(w, map[string]string{"token": appToken})
	})
	mux.Handle("/repos/", g.secrets.srv.Config.Handler)
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

// signedByApp checks the JWT the way GitHub does.
func (g *fakeGitHubApp) signedByApp(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&g.key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	var c struct {
		Iss      string
		Iat, Exp int64
	}
	b, _ := base64.RawURLEncoding.DecodeString(parts[1])
	return json.Unmarshal(b, &c) == nil && c.Iss == "42" && c.Exp-c.Iat <= 600
}

func stateOf(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil || u.Query().Get("state") == "" {
		t.Fatalf("no state in %q", raw)
	}
	return u.Query()
}

func TestIntegrationGitHubApp(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHubApp(t)
	_, d := testServerDeps(t)
	d.Config.PublicURL = "https://envark.example.com"
	d.GitHub = githubapp.Endpoints{Web: gh.srv.URL, API: gh.srv.URL}
	h, _ := Routes(d)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	admin := setupBackupAdmin(t, srv)
	c, o := admin.c, admin.o
	ctx := context.Background()
	worker := &extsync.Service{
		DB: d.DB, Keys: d.Keys, Secrets: &secrets.Service{DB: d.DB, Keys: d.Keys, Log: d.Log}, Providers: providers.Default(), Log: d.Log, GitHub: githubTokens(d),
	}
	c.must("POST", o+"/members", map[string]any{"username": "bob", "password": "correct horse bob", "roles": []string{}, "groups": []string{}}, nil)
	bob := newClient(t, srv)
	bob.login("bob", "correct horse bob")

	const app, repos = "/instance/github-app", "/sync/github"
	type appView struct {
		App *struct {
			Name        string `json:"name"`
			Public      bool   `json:"public"`
			TargetCount int    `json:"target_count"`
		} `json:"app"`
	}
	var view appView
	var list struct {
		Available    bool `json:"available"`
		Repositories []struct {
			ID          int64  `json:"id"`
			Name        string `json:"name"`
			TargetCount int    `json:"target_count"`
		} `json:"repositories"`
	}
	c.must("GET", app, nil, &view)
	c.must("GET", o+repos, nil, &list)
	if view.App != nil || list.Available {
		t.Fatalf("an app before there is one: %+v %+v", view, list)
	}
	c.expect(http.StatusConflict, "github_app_missing", "POST", o+repos+"/authorization", nil)

	// The administrator creates the app.
	bob.expect(http.StatusForbidden, "forbidden", "GET", app, nil)
	bob.expect(http.StatusForbidden, "forbidden", "POST", app+"/registration", map[string]any{"public": false})
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", app+"/registration", map[string]any{"public": true, "organization": "a/b"})
	var form struct{ URL, Manifest string }
	c.must("POST", app+"/registration", map[string]any{"public": true, "organization": "acme"}, &form)
	if !strings.HasPrefix(form.URL, gh.srv.URL+"/organizations/acme/settings/apps/new?state=") {
		t.Fatalf("form goes to %s", form.URL)
	}
	var m struct {
		RedirectURL string            `json:"redirect_url"`
		Public      bool              `json:"public"`
		Permissions map[string]string `json:"default_permissions"`
	}
	if err := json.Unmarshal([]byte(form.Manifest), &m); err != nil || m.RedirectURL != "https://envark.example.com/github/registered" || !m.Public ||
		!maps.Equal(m.Permissions, map[string]string{"metadata": "read", "secrets": "write", "environments": "write"}) {
		t.Fatalf("manifest %s: %v", form.Manifest, err)
	}
	state := stateOf(t, form.URL).Get("state")
	c.expect(http.StatusConflict, "github_state_invalid", "POST", app, map[string]string{"state": "other", "code": "made"})
	c.must("POST", app, map[string]string{"state": state, "code": "made"}, &view)
	if view.App == nil || view.App.Name != "EnvArk acme" || !view.App.Public {
		t.Fatalf("app = %+v", view.App)
	}
	c.expect(http.StatusConflict, "github_state_invalid", "POST", app, map[string]string{"state": state, "code": "made"})
	c.expect(http.StatusConflict, "github_app_exists", "POST", app+"/registration", map[string]any{"public": false})
	var stored []byte
	if err := d.DB.Pool.QueryRow(ctx, "select credentials from github_app").Scan(&stored); err != nil || strings.Contains(string(stored), "app-secret") {
		t.Fatalf("credentials are stored in the clear: %v", err)
	}

	// A member connects repositories they administer; nobody else can finish
	// what they started.
	bob.expect(http.StatusForbidden, "forbidden", "POST", o+repos+"/authorization", nil)
	begin := func() string {
		t.Helper()
		var out struct{ URL string }
		c.must("POST", o+repos+"/authorization", nil, &out)
		q := stateOf(t, out.URL)
		gh.challenge = q.Get("code_challenge")
		return q.Get("state")
	}
	bob.expect(http.StatusConflict, "github_state_invalid", "POST", repos+"/authorization", map[string]string{"state": begin(), "code": "member"})
	c.expect(http.StatusUnprocessableEntity, "platform_denied", "POST", repos+"/authorization", map[string]string{"state": begin(), "code": "stolen"})
	var offer struct {
		Authorization string `json:"authorization"`
		Repositories  []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"repositories"`
	}
	c.must("POST", repos+"/authorization", map[string]string{"state": begin(), "code": "member"}, &offer)
	if len(offer.Repositories) != 1 || offer.Repositories[0].Name != "acme/web" || gh.revoked != 1 {
		t.Fatalf("offered %+v, revoked %d tokens", offer.Repositories, gh.revoked)
	}
	pick := func(id int64) map[string]any {
		return map[string]any{"authorization": offer.Authorization, "repositories": []int64{id}}
	}
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", o+repos+"/repositories", pick(502))
	target := map[string]any{
		"name": "web-prod", "provider": "github", "project": "web", "environment": "prod",
		"settings": map[string]any{"github": map[string]any{"repository": "anything/else", "auth": "app", "repository_id": 501}},
	}
	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	c.must("POST", o+"/projects/web/environments/prod/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "API_KEY", "value_type": "text", "value": "k1"},
	}}, nil)
	ts := o + "/sync/targets"
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", ts, target) // not connected yet
	c.must("POST", o+repos+"/repositories", pick(501), nil)
	c.expect(http.StatusConflict, "github_state_invalid", "POST", o+repos+"/repositories", pick(501))

	// The target needs no credential, and takes the name GitHub gave.
	c.expect(http.StatusNoContent, "", "POST", ts+"/test", map[string]any{"provider": "github", "settings": target["settings"]})
	var made syncTarget
	c.must("POST", ts, target, &made)
	if made.Location != "acme/web" || made.HasCredential {
		t.Fatalf("target = %+v", made)
	}
	worker.RunDue(ctx)
	if got, _ := gh.secrets.snapshot(); !maps.Equal(got, map[string]string{"API_KEY": "k1"}) {
		t.Fatalf("GitHub has %v", got)
	}
	last := gh.minted[len(gh.minted)-1]
	if ids := last["repository_ids"].([]any); len(ids) != 1 || ids[0] != float64(501) || len(last["permissions"].(map[string]any)) != 1 {
		t.Fatalf("token reaches too much: %v", last)
	}

	// In use, neither the repository nor the app can go.
	c.must("GET", o+repos, nil, &list)
	if len(list.Repositories) != 1 || list.Repositories[0].TargetCount != 1 {
		t.Fatalf("repositories = %+v", list)
	}
	c.expect(http.StatusConflict, "github_repository_in_use", "DELETE", o+repos+"/repositories/501", nil)
	c.expect(http.StatusConflict, "github_app_in_use", "DELETE", app, nil)

	// Uninstalled at GitHub: the run fails like a refused token.
	gh.gone = true
	c.must("POST", ts+"/"+made.ID+"/run", nil, nil)
	worker.RunDue(ctx)
	if got := getTarget(c, ts+"/"+made.ID); got.Status != "failure" || got.ErrorCode != "platform_denied" {
		t.Fatalf("after uninstalling: %+v", got)
	}
	gh.gone = false

	// Going over to an access token needs one, and keeps what was pushed.
	toToken := map[string]any{"name": "web-prod", "settings": map[string]any{"github": map[string]any{"repository": "acme/web"}}}
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "PATCH", ts+"/"+made.ID, toToken)
	c.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", ts+"/test", map[string]any{"id": made.ID, "provider": "github", "settings": toToken["settings"]})
	toToken["credential"] = "ghp_x"
	c.must("PATCH", ts+"/"+made.ID, toToken, &made)
	var kept int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from sync_pushed").Scan(&kept); err != nil || kept != 1 || !made.HasCredential {
		t.Fatalf("after going over to a token: %d pushed, %+v, %v", kept, made, err)
	}

	// Free again, both can go.
	c.expect(http.StatusNoContent, "", "DELETE", o+repos+"/repositories/501", nil)
	c.expect(http.StatusNotFound, "not_found", "DELETE", o+repos+"/repositories/501", nil)
	c.expect(http.StatusNoContent, "", "DELETE", app, nil)
	view = appView{}
	c.must("GET", app, nil, &view)
	if view.App != nil {
		t.Fatalf("app after deleting it: %+v", view.App)
	}
}
