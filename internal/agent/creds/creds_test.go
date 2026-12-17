package creds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/FooFishes/EnvArk/internal/agent/api"
)

func TestKeychainRoundTrip(t *testing.T) {
	keyring.MockInit()
	const server = "https://envark.example.com"
	if _, err := Load(server); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("Load before login = %v", err)
	}
	if err := Save(server, Saved{Token: "evc_t", Username: "alice", DeviceID: "d", DeviceName: "laptop"}); err != nil {
		t.Fatal(err)
	}
	s, err := Load(server)
	if err != nil || s.Token != "evc_t" || s.Username != "alice" {
		t.Fatalf("Load = %+v, %v", s, err)
	}
	src := &KeychainToken{Server: server}
	if tok, err := src.Token(context.Background()); err != nil || tok != "evc_t" {
		t.Fatalf("Token = %q, %v", tok, err)
	}
	if err := Delete(server); err != nil {
		t.Fatal(err)
	}
	if err := Delete(server); err != nil {
		t.Fatalf("second Delete = %v", err)
	}
	src.Forget()
	if _, err := src.Token(context.Background()); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("Token after logout = %v", err)
	}
}

func TestNoKeychainRefusesToSave(t *testing.T) {
	keyring.MockInitWithError(errors.New("org.freedesktop.secrets was not provided by any .service files"))
	defer keyring.MockInit()
	err := Save("https://envark.example.com", Saved{Token: "evc_t"})
	if !errors.Is(err, ErrNoKeychain) {
		t.Fatalf("Save = %v", err)
	}
	if !strings.Contains(err.Error(), "org.freedesktop.secrets") {
		t.Fatalf("message %q lacks the cause", err)
	}
}

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestMachineModeOrder(t *testing.T) {
	c := api.New("https://envark.example.com", nil)
	if _, _, ok, err := Machine(env(nil), c, ""); ok || err != nil {
		t.Fatalf("no variables: ok=%v err=%v", ok, err)
	}
	src, kind, ok, _ := Machine(env(map[string]string{EnvToken: "evm_x", EnvClientID: "id", EnvClientSecret: "s"}), c, "")
	if !ok || kind != KindToken {
		t.Fatalf("token first: %v %v", kind, ok)
	}
	if tok, _ := src.Token(context.Background()); tok != "evm_x" {
		t.Fatalf("token %q", tok)
	}
	if _, _, _, err := Machine(env(map[string]string{EnvClientID: "id"}), c, ""); err == nil {
		t.Fatal("half an AppRole accepted")
	}
	gh := map[string]string{envGitHubRequestURL: "https://gh.example/token?x=1", envGitHubRequestToken: "rt"}
	if _, _, _, err := Machine(env(gh), c, ""); err == nil {
		t.Fatal("OIDC without an organization accepted")
	}
	if _, kind, ok, err := Machine(env(gh), c, "acme"); !ok || err != nil || kind != KindGitHub {
		t.Fatalf("OIDC: %v %v %v", kind, ok, err)
	}
}

func TestAppRoleLogsInAgainBeforeExpiry(t *testing.T) {
	logins := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.URL.Path != "/api/v1/auth/machine/approle" || in["client_id"] != "id" || in["secret"] != "s" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		logins++
		// The first token is about to expire, the second lasts.
		exp := time.Now().Add(30 * time.Second)
		if logins > 1 {
			exp = time.Now().Add(time.Hour)
		}
		fmt.Fprintf(w, `{"access_token":"evm_%d","expires_at":%q}`, logins, exp.Format(time.RFC3339))
	}))
	defer srv.Close()

	src, kind, ok, err := Machine(env(map[string]string{EnvClientID: "id", EnvClientSecret: "s"}), api.New(srv.URL, nil), "")
	if !ok || err != nil || kind != KindAppRole {
		t.Fatal(kind, ok, err)
	}
	ctx := context.Background()
	for i, want := range []string{"evm_1", "evm_2", "evm_2"} {
		if tok, err := src.Token(ctx); err != nil || tok != want {
			t.Fatalf("call %d: %q, %v", i, tok, err)
		}
	}
	src.Forget()
	if tok, _ := src.Token(ctx); tok != "evm_3" {
		t.Fatalf("after Forget: %q", tok)
	}
}

func TestGitHubOIDC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gh-token":
			if r.Header.Get("Authorization") != "bearer rt" || r.URL.Query().Get("audience") != "custom" || r.URL.Query().Get("x") != "1" {
				http.Error(w, "bad", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"value":"jwt-from-github"}`)
		case "/api/v1/auth/machine/oidc":
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["org"] != "acme" || in["token"] != "jwt-from-github" || in["rule"] != "deploy" {
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"access_token":"evm_oidc","expires_at":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
		}
	}))
	defer srv.Close()
	vars := map[string]string{
		envGitHubRequestURL: srv.URL + "/gh-token?x=1", envGitHubRequestToken: "rt",
		EnvOIDCAudience: "custom", EnvOIDCRule: "deploy", EnvOrg: "acme",
	}
	src, _, _, err := Machine(env(vars), api.New(srv.URL, nil), "")
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := src.Token(context.Background()); err != nil || tok != "evm_oidc" {
		t.Fatalf("Token = %q, %v", tok, err)
	}

	// The organization of --org or .envark.yaml comes before ENVARK_ORG, as
	// in every command that picks the organization to read.
	vars[EnvOrg] = "other"
	src, _, _, err = Machine(env(vars), api.New(srv.URL, nil), "acme")
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := src.Token(context.Background()); err != nil || tok != "evm_oidc" {
		t.Fatalf("Token with .envark.yaml naming acme = %q, %v", tok, err)
	}
}

func TestDeviceName(t *testing.T) {
	n := DeviceName()
	if n == "" || len([]rune(n)) > 64 || strings.ContainsAny(n, "\n\r\t") {
		t.Fatalf("DeviceName = %q", n)
	}
}

func TestPipelineOIDCToken(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.URL.Path != "/api/v1/auth/machine/oidc" || in["org"] != "acme" || in["rule"] != "jenkins" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		got = append(got, in["token"])
		// Expired at once, so every Token call logs in again.
		fmt.Fprintf(w, `{"access_token":"evm_%s","expires_at":%q}`, in["token"], time.Now().Format(time.RFC3339))
	}))
	defer srv.Close()
	c := api.New(srv.URL, nil)

	// The token itself, taking precedence over GitHub Actions.
	src, kind, ok, err := Machine(env(map[string]string{
		EnvOIDCToken: "jwt-a", EnvOIDCRule: "jenkins",
		envGitHubRequestURL: srv.URL, envGitHubRequestToken: "rt",
	}), c, "acme")
	if !ok || err != nil || kind != KindOIDC {
		t.Fatalf("Machine = %v %v %v", kind, ok, err)
	}
	if tok, err := src.Token(context.Background()); err != nil || tok != "evm_jwt-a" {
		t.Fatalf("Token = %q, %v", tok, err)
	}

	// A file, read again at each login.
	file := filepath.Join(t.TempDir(), "id-token")
	if err := os.WriteFile(file, []byte("jwt-b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src, _, _, err = Machine(env(map[string]string{EnvOIDCTokenFile: file, EnvOIDCRule: "jenkins", EnvOrg: "acme"}), c, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("jwt-c"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tok, err := src.Token(context.Background()); err != nil || tok != "evm_jwt-c" {
		t.Fatalf("Token after the file changed = %q, %v", tok, err)
	}
	if !slices.Equal(got, []string{"jwt-a", "jwt-b", "jwt-c"}) {
		t.Fatalf("tokens sent %v", got)
	}

	// The organization is required; both variables at once are refused.
	if _, _, _, err := Machine(env(map[string]string{EnvOIDCToken: "x"}), c, ""); err == nil {
		t.Fatal("no organization accepted")
	}
	if _, _, _, err := Machine(env(map[string]string{EnvOIDCToken: "x", EnvOIDCTokenFile: file}), c, "acme"); err == nil {
		t.Fatal("both variables accepted")
	}
}
