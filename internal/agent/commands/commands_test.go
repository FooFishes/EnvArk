package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/i18n"
)

// TestMain doubles as the program envark run starts.
func TestMain(m *testing.M) {
	if os.Getenv("ENVARK_TEST_HELPER") == "1" {
		for _, name := range strings.Split(os.Getenv("ENVARK_TEST_PRINT"), ",") {
			data := os.Getenv(name)
			if strings.HasSuffix(name, "_FILE") {
				b, err := os.ReadFile(data)
				if err != nil {
					data = "<unreadable>"
				} else {
					data = "file:" + string(b)
				}
			}
			os.Stdout.WriteString(name + "=" + data + "\n")
		}
		code, _ := strconv.Atoi(os.Getenv("ENVARK_TEST_EXIT"))
		os.Exit(code)
	}
	// The tests read the Chinese texts, whatever the language of the computer.
	i18n.Set(i18n.Chinese)
	keyring.MockInit()
	os.Exit(m.Run())
}

func str(s string) *string { return &s }

// ciServer serves acme/web/dev to the machine token evm_ci.
func ciServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer evm_ci" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"status":401,"code":"unauthenticated","title":"no"}`))
			return
		}
		if r.URL.Path != "/api/v1/orgs/acme/projects/web/environments/dev/values" {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":404,"code":"not_found","title":"no"}`))
			return
		}
		json.NewEncoder(w).Encode(api.Values{Project: "web", Environment: "dev", Folder: "/", Values: []api.Value{
			{Folder: "/", Key: "ENVARK_TEST_HELPER", ValueType: "text", Value: str("1")},
			{Folder: "/", Key: "ENVARK_TEST_PRINT", ValueType: "text", Value: str("API_KEY,TLS_FILE")},
			{Folder: "/", Key: "ENVARK_TEST_EXIT", ValueType: "text", Value: str("5")},
			{Folder: "/", Key: "API_KEY", ValueType: "text", Value: str("sk-'quoted' $x")},
			{Folder: "/", Key: "TLS_FILE", ValueType: "file", File: []byte("PEM"), FileName: str("tls.pem")},
		}, Unreadable: []api.Unreadable{{Folder: "/", Key: "SECRET", Reason: "forbidden"}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testEnv(t *testing.T, wd string, vars map[string]string) (*env, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return &env{
		getenv:      func(k string) string { return vars[k] },
		stdin:       strings.NewReader(""),
		stdout:      &out,
		stderr:      &errOut,
		wd:          func() (string, error) { return wd, nil },
		openBrowser: func(string) error { return errNoBrowser },
	}, &out, &errOut
}

func TestRunInMachineModeReturnsTheExitCode(t *testing.T) {
	srv := ciServer(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e, out, errOut := testEnv(t, t.TempDir(), map[string]string{creds.EnvServer: srv.URL, creds.EnvToken: "evm_ci", creds.EnvOrg: "acme"})
	code := e.execute(context.Background(), []string{"envark", "run", "-p", "web", "-e", "dev", "--", self})
	if code != 5 {
		t.Fatalf("exit code %d, stderr %s", code, errOut)
	}
	if !strings.Contains(out.String(), "API_KEY=sk-'quoted' $x\n") || !strings.Contains(out.String(), "TLS_FILE=file:PEM\n") {
		t.Fatalf("program output:\n%s", out)
	}
	if !strings.Contains(errOut.String(), "1 个键没有读取值的权限") {
		t.Fatalf("stderr:\n%s", errOut)
	}
}

func TestRunUsesTheBinding(t *testing.T) {
	srv := ciServer(t)
	dir := t.TempDir()
	if err := project.Save(dir, &project.Config{Server: srv.URL, Org: "acme", Project: "web", Environment: "dev"}); err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	e, _, errOut := testEnv(t, dir, map[string]string{creds.EnvToken: "evm_ci"})
	if code := e.execute(context.Background(), []string{"eva", "run", "--", self}); code != 5 {
		t.Fatalf("exit code %d, stderr %s", code, errOut)
	}
}

// A command-line login in one organization needs no --org; in several, the
// error lists them.
func TestRunTakesTheOnlyOrganizationOfTheLogin(t *testing.T) {
	orgs := `[{"slug":"acme","name":"Acme"}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer evc_user":
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"status":401,"code":"unauthenticated","title":"no"}`))
		case r.URL.Path == "/api/v1/auth/cli/whoami":
			w.Write([]byte(`{"user":{"username":"alice"},"orgs":` + orgs + `,"device":{"id":"d1","name":"laptop"}}`))
		case r.URL.Path == "/api/v1/orgs/acme/projects/web/environments/dev/values":
			json.NewEncoder(w).Encode(api.Values{Project: "web", Environment: "dev", Folder: "/", Values: []api.Value{
				{Folder: "/", Key: "ENVARK_TEST_HELPER", ValueType: "text", Value: str("1")},
				{Folder: "/", Key: "ENVARK_TEST_EXIT", ValueType: "text", Value: str("7")},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":404,"code":"not_found","title":"no"}`))
		}
	}))
	t.Cleanup(srv.Close)
	if err := creds.Save(srv.URL, creds.Saved{Token: "evc_user", Username: "alice"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = creds.Delete(srv.URL) })
	self, _ := os.Executable()
	args := []string{"envark", "run", "--server", srv.URL, "-p", "web", "-e", "dev", "--", self}
	e, _, errOut := testEnv(t, t.TempDir(), nil)
	if code := e.execute(context.Background(), args); code != 7 {
		t.Fatalf("exit code %d, stderr %s", code, errOut)
	}
	orgs = `[{"slug":"acme","name":"Acme"},{"slug":"beta","name":"Beta"}]`
	e, _, errOut = testEnv(t, t.TempDir(), nil)
	if code := e.execute(context.Background(), args); code != 1 || !strings.Contains(errOut.String(), "用 --org 指定组织：acme（Acme）、beta（Beta）") {
		t.Fatalf("several orgs: code %d, stderr %q", code, errOut)
	}
}

func TestRunRefusals(t *testing.T) {
	srv := ciServer(t)
	cases := []struct {
		name string
		vars map[string]string
		args []string
		want string
	}{
		{"no dash", map[string]string{creds.EnvServer: srv.URL, creds.EnvToken: "evm_ci"}, []string{"envark", "run", "--org", "acme", "-p", "web", "-e", "dev", "true"}, "命令写在 -- 之后"},
		{"no org", map[string]string{creds.EnvServer: srv.URL, creds.EnvToken: "evm_ci"}, []string{"envark", "run", "-p", "web", "-e", "dev", "--", "true"}, "没有组织"},
		{"bad server", map[string]string{creds.EnvToken: "evm_ci"}, []string{"envark", "run", "--server", "ftp://x", "--org", "acme", "-p", "web", "-e", "dev", "--", "true"}, "不是 http(s) 地址"},
		{"bad token", map[string]string{creds.EnvServer: srv.URL, creds.EnvToken: "evm_bad"}, []string{"envark", "run", "--org", "acme", "-p", "web", "-e", "dev", "--", "true"}, "登录已失效"},
		{"not logged in", map[string]string{creds.EnvServer: srv.URL}, []string{"envark", "run", "--org", "acme", "-p", "web", "-e", "dev", "--", "true"}, "先执行 envark login"},
		{"unknown env", map[string]string{creds.EnvServer: srv.URL, creds.EnvToken: "evm_ci"}, []string{"envark", "run", "--org", "acme", "-p", "web", "-e", "prod", "--", "true"}, "找不到组织 acme 中的项目 web 或环境 prod"},
	}
	for _, c := range cases {
		e, _, errOut := testEnv(t, t.TempDir(), c.vars)
		if code := e.execute(context.Background(), c.args); code != 1 || !strings.Contains(errOut.String(), c.want) {
			t.Errorf("%s: code %d, stderr %q", c.name, code, errOut)
		}
	}
}

func TestLoginStoresTheTokenAndShowsTheCode(t *testing.T) {
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/cli/device":
			w.Write([]byte(`{"device_code":"evd_x","user_code":"WDJB-MJHT","verification_uri":"/cli/confirm","verification_uri_complete":"/cli/confirm?code=WDJB-MJHT","expires_in":600,"interval":1}`))
		case "/api/v1/auth/cli/token":
			polls++
			w.Write([]byte(`{"access_token":"evc_new","token_type":"Bearer","user":{"id":"u","username":"alice","display_name":"Alice"},"orgs":[{"slug":"acme","name":"Acme"}],"device":{"id":"d","name":"laptop"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	e, out, errOut := testEnv(t, t.TempDir(), nil)
	code := e.execute(context.Background(), []string{"envark", "login", "--server", srv.URL, "--device", "laptop"})
	if code != 0 {
		t.Fatalf("code %d, stderr %s", code, errOut)
	}
	text := out.String()
	for _, want := range []string{srv.URL + "/cli/confirm", "WDJB-MJHT", "已登录 " + srv.URL + "，账号 alice（Alice）", "组织：acme（Acme）"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	saved, err := creds.Load(srv.URL)
	if err != nil || saved.Token != "evc_new" || saved.Username != "alice" {
		t.Fatalf("keychain: %+v, %v", saved, err)
	}
	if creds.LastServer() != srv.URL {
		t.Fatalf("last server %q", creds.LastServer())
	}
}

func TestLoginRefusesWithoutKeychain(t *testing.T) {
	keyring.MockInitWithError(errors.New("no secret service"))
	defer keyring.MockInit()
	e, _, errOut := testEnv(t, t.TempDir(), nil)
	code := e.execute(context.Background(), []string{"envark", "login", "--server", "https://e.example"})
	if code != 1 || !strings.Contains(errOut.String(), "登录凭据不会写入明文文件") {
		t.Fatalf("code %d, stderr %s", code, errOut)
	}
}
