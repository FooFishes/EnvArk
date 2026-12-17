package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
)

// fakeTokens knows one machine token.
type fakeTokens struct {
	token  string
	lastIP string
}

func (f *fakeTokens) Resolve(_ context.Context, token, ip string) (*auth.Principal, error) {
	f.lastIP = ip
	if token != f.token {
		return nil, apierr.Unauthenticated()
	}
	return &auth.Principal{Machine: &auth.Machine{ID: uuid.NewV7(), Name: "jenkins-deploy", Kind: auth.MachineAppRole}}, nil
}

type whoOutput struct {
	Body struct {
		Name    string `json:"name"`
		Machine bool   `json:"machine"`
	}
}

func bearerAPI(t *testing.T) (http.Handler, *fakeTokens) {
	t.Helper()
	r := chi.NewRouter()
	api := New(r, "test")
	tokens := &fakeTokens{token: "evm_good"}
	authn := &Authenticator{API: api, Machines: tokens}
	api.UseMiddleware(authn.Middleware)
	who := func(ctx context.Context, _ *struct{}) (*whoOutput, error) {
		p := auth.FromContext(ctx)
		out := &whoOutput{}
		out.Body.Name, out.Body.Machine = p.Name(), p.IsMachine()
		return out, nil
	}
	huma.Register(api.V1, huma.Operation{OperationID: "humanOnly", Method: http.MethodGet, Path: "/settings", Security: SessionAuth}, who)
	huma.Register(api.V1, huma.Operation{OperationID: "either", Method: http.MethodGet, Path: "/values", Security: SessionOrMachineAuth}, who)
	huma.Register(api.V1, huma.Operation{OperationID: "machineOnly", Method: http.MethodPost, Path: "/renew", Security: MachineAuth}, who)
	return r, tokens
}

func call(t *testing.T, h http.Handler, method, path, bearer string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, Prefix+path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func TestHumanOnlyOperationsRejectMachines(t *testing.T) {
	h, _ := bearerAPI(t)
	status, body := call(t, h, http.MethodGet, "/settings", "evm_good")
	if status != http.StatusForbidden || body["code"] != CodeMachineNotAllowed {
		t.Fatalf("machine token on a human-only operation: %d %v", status, body)
	}
	// An unknown token is not authenticated at all.
	status, body = call(t, h, http.MethodGet, "/settings", "evm_bad")
	if status != http.StatusUnauthorized || body["code"] != apierr.CodeUnauthenticated {
		t.Fatalf("unknown token: %d %v", status, body)
	}
}

func TestMachineOperations(t *testing.T) {
	h, tokens := bearerAPI(t)
	status, body := call(t, h, http.MethodGet, "/values", "evm_good")
	if status != http.StatusOK || body["name"] != "jenkins-deploy" || body["machine"] != true {
		t.Fatalf("machine token on a shared operation: %d %v", status, body)
	}
	if tokens.lastIP != "192.0.2.1" {
		t.Fatalf("resolver saw client address %q", tokens.lastIP)
	}
	if status, _ := call(t, h, http.MethodPost, "/renew", "evm_good"); status != http.StatusOK {
		t.Fatalf("machine-only operation with a token: %d", status)
	}
	// Without a token, neither a machine-only nor a shared operation lets the caller in.
	if status, _ := call(t, h, http.MethodPost, "/renew", ""); status != http.StatusUnauthorized {
		t.Fatalf("machine-only operation without a token: %d", status)
	}
	if status, _ := call(t, h, http.MethodGet, "/values", ""); status != http.StatusUnauthorized {
		t.Fatalf("shared operation without credentials: %d", status)
	}
}

func TestBearerToken(t *testing.T) {
	cases := map[string]string{
		"Bearer abc":   "abc",
		"bearer  abc ": "abc",
		"Basic abc":    "",
		"Bearer":       "",
		"":             "",
	}
	for header, want := range cases {
		got, ok := BearerToken(header)
		if got != want || ok != (want != "") {
			t.Errorf("BearerToken(%q) = %q, %v", header, got, ok)
		}
	}
}

// fakeCLI knows one command-line login token.
type fakeCLI struct{ token string }

func (f *fakeCLI) Resolve(_ context.Context, token, _ string) (*auth.Principal, error) {
	if token != f.token {
		return nil, apierr.Unauthenticated()
	}
	return &auth.Principal{UserID: uuid.NewV7(), Username: "alice", CLI: &auth.CLILogin{ID: uuid.NewV7(), Device: "alice-laptop"}}, nil
}

func TestCLILogins(t *testing.T) {
	r := chi.NewRouter()
	api := New(r, "test")
	authn := &Authenticator{API: api, Machines: &fakeTokens{token: "evm_good"}, CLI: &fakeCLI{token: "evc_good"}}
	api.UseMiddleware(authn.Middleware)
	who := func(ctx context.Context, _ *struct{}) (*whoOutput, error) {
		p := auth.FromContext(ctx)
		out := &whoOutput{}
		out.Body.Name, out.Body.Machine = p.Name(), p.IsMachine()
		return out, nil
	}
	huma.Register(api.V1, huma.Operation{OperationID: "browserOnly", Method: http.MethodGet, Path: "/settings", Security: BrowserAuth}, who)
	huma.Register(api.V1, huma.Operation{OperationID: "user", Method: http.MethodGet, Path: "/projects", Security: SessionAuth}, who)
	huma.Register(api.V1, huma.Operation{OperationID: "either", Method: http.MethodGet, Path: "/values", Security: SessionOrMachineAuth}, who)
	huma.Register(api.V1, huma.Operation{OperationID: "machineOnly", Method: http.MethodPost, Path: "/renew", Security: MachineAuth}, who)
	huma.Register(api.V1, huma.Operation{OperationID: "cliOnly", Method: http.MethodDelete, Path: "/cli", Security: CLIAuth}, who)

	status, body := call(t, r, http.MethodGet, "/values", "evc_good")
	if status != http.StatusOK || body["name"] != "alice" || body["machine"] != false {
		t.Fatalf("CLI token on a reading operation: %d %v", status, body)
	}
	if status, body := call(t, r, http.MethodGet, "/projects", "evc_good"); status != http.StatusOK || body["name"] != "alice" {
		t.Fatalf("CLI token on a user operation: %d %v", status, body)
	}
	if status, _ := call(t, r, http.MethodDelete, "/cli", "evc_good"); status != http.StatusOK {
		t.Fatalf("CLI token on a CLI-only operation: %d", status)
	}
	for _, c := range []struct{ method, path string }{{http.MethodGet, "/settings"}, {http.MethodPost, "/renew"}} {
		status, body := call(t, r, c.method, c.path, "evc_good")
		if status != http.StatusForbidden || body["code"] != CodeCLINotAllowed {
			t.Fatalf("CLI token on %s: %d %v", c.path, status, body)
		}
	}
	// An unknown or revoked CLI token is not authenticated, and never tried as a machine token.
	status, body = call(t, r, http.MethodGet, "/values", "evc_revoked")
	if status != http.StatusUnauthorized || body["code"] != apierr.CodeUnauthenticated {
		t.Fatalf("unknown CLI token: %d %v", status, body)
	}
	// Machine tokens cannot call CLI-only operations.
	status, body = call(t, r, http.MethodDelete, "/cli", "evm_good")
	if status != http.StatusForbidden || body["code"] != CodeMachineNotAllowed {
		t.Fatalf("machine token on a CLI-only operation: %d %v", status, body)
	}
}

func TestCLITokensWithoutResolver(t *testing.T) {
	h, _ := bearerAPI(t)
	if status, _ := call(t, h, http.MethodGet, "/values", "evc_any"); status != http.StatusUnauthorized {
		t.Fatalf("CLI token without a resolver: %d", status)
	}
}
