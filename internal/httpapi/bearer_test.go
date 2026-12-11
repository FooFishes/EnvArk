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
