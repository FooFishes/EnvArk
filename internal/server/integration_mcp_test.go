package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// Agents over MCP: the OAuth flow, what the tools may do and what they never
// tell, and the page on which the user enters values.

const agentRedirect = "http://127.0.0.1/callback"

// mcpFixture is an instance with the endpoint turned on. payment-api has dev,
// qa and the protected prod; shared has prod; hidden is never authorized.
type mcpFixture struct {
	*identityEnv
	t     *testing.T
	alice *client
	o     string
	org   string
	// web follows no redirects.
	web *http.Client
}

// secretValues are the values the fixture stores; no agent may ever see one.
var secretValues = []string{"value-port-1", "value-db-1", "value-stripe-1", "value-openai-1", "value-hidden-1"}

func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	f := &mcpFixture{identityEnv: identityServer(t), t: t, web: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	f.alice, f.o = f.setup(t)
	f.org = strings.TrimPrefix(f.o, "/orgs/")
	a := f.alice
	envs := []map[string]string{{"name": "dev", "color": "celadon"}, {"name": "qa", "color": "mist"}, {"name": "prod", "color": "clay"}}
	a.must("POST", f.o+"/projects", map[string]any{"name": "payment-api", "environments": envs}, nil)
	a.must("POST", f.o+"/projects", map[string]any{"name": "shared", "environments": envs[2:]}, nil)
	a.must("POST", f.o+"/projects", map[string]any{"name": "hidden", "environments": envs[:1]}, nil)
	a.must("POST", f.env("payment-api", "dev")+"/folders", map[string]string{"parent": "/", "name": "db"}, nil)
	f.create("payment-api", "dev", "/", "PORT", "value-port-1")
	f.create("payment-api", "dev", "/db", "DATABASE_URL", "value-db-1")
	f.create("payment-api", "prod", "/", "STRIPE_KEY", "value-stripe-1")
	f.create("shared", "prod", "/", "OPENAI_API_KEY", "value-openai-1")
	f.create("hidden", "dev", "/", "HIDDEN_KEY", "value-hidden-1")
	f.turn(true)
	return f
}

func (f *mcpFixture) env(project, env string) string {
	return f.o + "/projects/" + project + "/environments/" + env
}

func (f *mcpFixture) create(project, env, folder, key, value string) {
	f.t.Helper()
	f.alice.must("POST", f.env(project, env)+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": folder, "key": key, "value_type": "text", "value": value},
	}}, nil)
}

func (f *mcpFixture) value(project, env, key string) string {
	f.t.Helper()
	var v envView
	f.alice.must("GET", f.env(project, env), nil, &v)
	id, _ := v.secret(key)
	if id == "" {
		f.t.Fatalf("no key %s in %s/%s", key, project, env)
	}
	return f.alice.reveal(f.org, id)
}

// turn switches the endpoint on or off.
func (f *mcpFixture) turn(on bool) {
	f.t.Helper()
	var s struct {
		Enabled  bool            `json:"enabled"`
		Endpoint string          `json:"endpoint"`
		Version  json.RawMessage `json:"version"`
	}
	f.alice.must("GET", "/instance/mcp", nil, &s)
	f.alice.must("PUT", "/instance/mcp", map[string]any{"enabled": on, "version": s.Version}, &s)
	if s.Enabled != on || s.Endpoint != f.public+"/mcp" {
		f.t.Fatalf("settings = %+v", s)
	}
}

// post sends a form, as clients do to the token endpoint.
func (f *mcpFixture) post(path string, form url.Values) (int, map[string]any) {
	f.t.Helper()
	resp, err := f.web.PostForm(f.public+path, form)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (f *mcpFixture) register() string {
	f.t.Helper()
	resp, err := f.web.Post(f.public+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"Test\u202e Agent","redirect_uris":["`+agentRedirect+`"]}`))
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var c struct {
		ID   string `json:"client_id"`
		Name string `json:"client_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil || resp.StatusCode != http.StatusCreated || c.Name != "Test Agent" {
		f.t.Fatalf("register: %d %+v %v", resp.StatusCode, c, err)
	}
	return c.ID
}

const agentVerifier = "a-code-verifier-of-at-least-forty-three-characters"

func (f *mcpFixture) authorizeQuery(clientID string) url.Values {
	sum := sha256.Sum256([]byte(agentVerifier))
	return url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"http://127.0.0.1:5123/callback"}, "state": {"st&te"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"resource": {f.public + "/mcp"}, "scope": {"envark:read envark:write"},
	}
}

// open opens the authorization address and returns where it leads.
func (f *mcpFixture) open(q url.Values) *url.URL {
	f.t.Helper()
	resp, err := f.web.Get(f.public + "/oauth/authorize?" + q.Encode())
	if err != nil {
		f.t.Fatal(err)
	}
	resp.Body.Close()
	u, err := resp.Location()
	if err != nil || resp.StatusCode != http.StatusFound {
		f.t.Fatalf("authorize: %d %v", resp.StatusCode, err)
	}
	return u
}

type chosen struct {
	Project      string   `json:"project"`
	Environments []string `json:"environments"`
}

// allow answers the consent page as user and returns the code.
func (f *mcpFixture) allow(user *client, q url.Values, write bool, projects ...chosen) string {
	f.t.Helper()
	u := f.open(q)
	if u.Path != "/agents/authorize" || u.Query().Get("request") == "" {
		f.t.Fatalf("authorize leads to %s", u)
	}
	path := "/auth/agents/requests/" + u.Query().Get("request")
	var view struct {
		Name         string `json:"name"`
		Host         string `json:"host"`
		RedirectHost string `json:"redirect_host"`
		Local        bool   `json:"local"`
		AsksWrite    bool   `json:"asks_write"`
	}
	user.must("GET", path, nil, &view)
	if view.Name != "Test Agent" || view.Host != "" || view.RedirectHost != "127.0.0.1:5123" || !view.Local || !view.AsksWrite {
		f.t.Fatalf("consent = %+v", view)
	}
	var out struct {
		RedirectTo string `json:"redirect_to"`
	}
	body := map[string]any{"org": f.org, "projects": projects, "write": write}
	user.must("POST", path+"/allow", body, &out)
	user.expect(http.StatusConflict, "agent_request_answered", "POST", path+"/allow", body)
	back, err := url.Parse(out.RedirectTo)
	if err != nil || back.Host != "127.0.0.1:5123" || back.Query().Get("state") != "st&te" || back.Query().Get("iss") != f.public {
		f.t.Fatalf("redirect_to = %s", out.RedirectTo)
	}
	return back.Query().Get("code")
}

type agentTokens struct{ client, access, refresh string }

func (f *mcpFixture) exchange(clientID, code string) (int, map[string]any) {
	f.t.Helper()
	return f.post("/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "code_verifier": {agentVerifier},
		"redirect_uri": {"http://127.0.0.1:5123/callback"}, "resource": {f.public + "/mcp"},
	})
}

// connect takes an agent through the whole flow.
func (f *mcpFixture) connect(user *client, write bool, projects ...chosen) agentTokens {
	f.t.Helper()
	id := f.register()
	status, t := f.exchange(id, f.allow(user, f.authorizeQuery(id), write, projects...))
	if status != http.StatusOK {
		f.t.Fatalf("token: %d %v", status, t)
	}
	scope := "envark:read"
	if write {
		scope += " envark:write"
	}
	if t["token_type"] != "Bearer" || t["scope"] != scope {
		f.t.Fatalf("token = %v", t)
	}
	return agentTokens{id, t["access_token"].(string), t["refresh_token"].(string)}
}

// agent is a connected MCP client.
type agent struct {
	t *testing.T
	s *mcp.ClientSession
}

func (f *mcpFixture) agent(token string, opts *mcp.ClientOptions) *agent {
	f.t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, opts)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: f.public + "/mcp", HTTPClient: &http.Client{Transport: bearer{token}}, DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { s.Close() })
	return &agent{f.t, s}
}

// call runs a tool and returns everything the agent sees of it. No stored
// value may be in there, whatever the tool.
func (a *agent) call(name string, args map[string]any, out any) (string, bool) {
	a.t.Helper()
	r, err := a.s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		a.t.Fatalf("%s: %v", name, err)
	}
	b, _ := json.Marshal(r)
	for _, v := range secretValues {
		if strings.Contains(string(b), v) {
			a.t.Fatalf("%s told a value: %s", name, b)
		}
	}
	if out != nil && !r.IsError {
		s, _ := json.Marshal(r.StructuredContent)
		if err := json.Unmarshal(s, out); err != nil {
			a.t.Fatal(err)
		}
	}
	return string(b), r.IsError
}

func (a *agent) must(name string, args map[string]any, out any) {
	a.t.Helper()
	if text, failed := a.call(name, args, out); failed {
		a.t.Fatalf("%s failed: %s", name, text)
	}
}

func (a *agent) refused(code, name string, args map[string]any) {
	a.t.Helper()
	if text, failed := a.call(name, args, nil); !failed || !strings.Contains(text, code) {
		a.t.Fatalf("%s: got %s, want %s", name, text, code)
	}
}

func (a *agent) tools() []string {
	a.t.Helper()
	var names []string
	for tool, err := range a.s.Tools(context.Background(), nil) {
		if err != nil {
			a.t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	return names
}

func inEnv(project, env string, more ...any) map[string]any {
	m := map[string]any{"project": project, "environment": env}
	for i := 0; i < len(more); i += 2 {
		m[more[i].(string)] = more[i+1]
	}
	return m
}

func TestIntegrationMCPAuthorization(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)

	get := func(path, token string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", f.public+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := f.web.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	// Discovery, as a client does it: 401, resource metadata, server metadata.
	resp := get("/mcp", "")
	if h := resp.Header.Get("WWW-Authenticate"); resp.StatusCode != 401 || !strings.Contains(h, f.public+"/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("no token: %d %q", resp.StatusCode, h)
	}
	var prm struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	_ = json.NewDecoder(get("/.well-known/oauth-protected-resource/mcp", "").Body).Decode(&prm)
	if prm.Resource != f.public+"/mcp" || !slices.Equal(prm.Servers, []string{f.public}) {
		t.Fatalf("resource metadata = %+v", prm)
	}
	var asm struct {
		Issuer  string   `json:"issuer"`
		Methods []string `json:"code_challenge_methods_supported"`
	}
	_ = json.NewDecoder(get("/.well-known/oauth-authorization-server", "").Body).Decode(&asm)
	if asm.Issuer != f.public || !slices.Equal(asm.Methods, []string{"S256"}) {
		t.Fatalf("server metadata = %+v", asm)
	}

	// Problems with the client stay in the console; others go back to it.
	id := f.register()
	for _, c := range []struct{ key, value, want string }{
		{"client_id", "0190a5a0-0000-7000-8000-000000000000", "/agents/authorize?error=agent_client_unknown"},
		{"redirect_uri", "https://evil.example/callback", "/agents/authorize?error=agent_redirect_invalid"},
		{"response_type", "token", "error=unsupported_response_type"},
		{"code_challenge_method", "plain", "error=invalid_request"},
		{"resource", "https://other.example/mcp", "error=invalid_target"},
	} {
		q := f.authorizeQuery(id)
		q.Set(c.key, c.value)
		if u := f.open(q).String(); !strings.Contains(u, c.want) || strings.Contains(u, "evil") {
			t.Fatalf("%s=%s leads to %s", c.key, c.value, u)
		}
	}

	// A code works once, and only with its verifier.
	all := chosen{Project: "payment-api"}
	code := f.allow(f.alice, f.authorizeQuery(id), false, all)
	if status, out := f.post("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {id}, "code_verifier": {"wrong"}}); status != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier: %d %v", status, out)
	}
	if status, _ := f.exchange(id, code); status != 400 {
		t.Fatalf("code after a failed exchange: %d", status)
	}

	// Refusing sends the user back without a code.
	u := f.open(f.authorizeQuery(id))
	var denied struct {
		RedirectTo string `json:"redirect_to"`
	}
	f.alice.must("POST", "/auth/agents/requests/"+u.Query().Get("request")+"/deny", nil, &denied)
	if !strings.Contains(denied.RedirectTo, "error=access_denied") {
		t.Fatalf("denied: %s", denied.RedirectTo)
	}

	// The tokens open the endpoint and nothing else; no other token opens it.
	tok := f.connect(f.alice, false, all)
	f.agent(tok.access, nil).must("list_projects", nil, nil)
	for _, secret := range []string{tok.access, tok.refresh} {
		machineClient(t, f.srv, secret).expect(401, "unauthenticated", "GET", f.o+"/projects", nil)
	}
	if got := get("/mcp", tok.refresh).StatusCode; got != 401 {
		t.Fatalf("refresh token at the endpoint: %d", got)
	}
	// Nor does a browser session.
	req, _ := http.NewRequest("POST", f.public+"/mcp", strings.NewReader("{}"))
	sess, err := f.alice.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	sess.Body.Close()
	if sess.StatusCode != 401 {
		t.Fatalf("session at the endpoint: %d", sess.StatusCode)
	}

	// Refreshing: the old token still works for a moment; later its use ends
	// the authorization.
	refresh := func(token string) (int, map[string]any) {
		return f.post("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {tok.client}})
	}
	status, first := refresh(tok.refresh)
	if status != 200 || first["refresh_token"] == tok.refresh {
		t.Fatalf("refresh: %d %v", status, first)
	}
	if status, _ := refresh(tok.refresh); status != 200 {
		t.Fatalf("refresh twice at once: %d", status)
	}
	f.agent(first["access_token"].(string), nil)
	sum := sha256.Sum256([]byte(tok.refresh))
	if _, err := f.deps.DB.Pool.Exec(context.Background(), "update agent_tokens set used_at = now() - interval '1 minute' where token_hash = $1", sum[:]); err != nil {
		t.Fatal(err)
	}
	if status, out := refresh(tok.refresh); status != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("stolen refresh token: %d %v", status, out)
	}
	if status, _ := refresh(first["refresh_token"].(string)); status != 400 {
		t.Fatalf("refresh after theft: %d", status)
	}
	if got := get("/mcp", first["access_token"].(string)).StatusCode; got != 401 {
		t.Fatalf("access after theft: %d", got)
	}

	// The list, and every way an authorization ends.
	tok = f.connect(f.alice, true, all, chosen{"shared", []string{"prod"}})
	var list struct {
		Agents []struct {
			ID       string   `json:"id"`
			Write    bool     `json:"write"`
			Projects []chosen `json:"projects"`
		} `json:"agents"`
	}
	f.alice.must("GET", "/me/agents", nil, &list)
	if len(list.Agents) != 1 || !list.Agents[0].Write || len(list.Agents[0].Projects) != 2 {
		t.Fatalf("agents = %+v", list)
	}
	_, bob := addUserWith(f, "bob")
	bob.expect(404, "not_found", "DELETE", "/me/agents/"+list.Agents[0].ID, nil)
	f.alice.must("DELETE", "/me/agents/"+list.Agents[0].ID, nil, nil)
	if got := get("/mcp", tok.access).StatusCode; got != 401 {
		t.Fatalf("after revoking: %d", got)
	}
	tok = f.connect(f.alice, false, all)
	if status, _ := f.post("/oauth/revoke", url.Values{"token": {tok.refresh}}); status != 200 {
		t.Fatalf("revoke: %d", status)
	}
	if got := get("/mcp", tok.access).StatusCode; got != 401 {
		t.Fatalf("after the agent disconnected: %d", got)
	}

	// Turned off, nothing answers; authorizations work again afterwards.
	tok = f.connect(f.alice, false, all)
	f.turn(false)
	if got := get("/mcp", tok.access).StatusCode; got != 404 {
		t.Fatalf("turned off: %d", got)
	}
	if u := f.open(f.authorizeQuery(id)).String(); !strings.Contains(u, "error=agent_off") {
		t.Fatalf("authorize while off: %s", u)
	}
	f.turn(true)
	f.agent(tok.access, nil)

	// A new password ends them.
	f.alice.must("POST", "/me/password", map[string]string{"current": identityPW, "new": identityPW + " 2"}, nil)
	if got := get("/mcp", tok.access).StatusCode; got != 401 {
		t.Fatalf("after changing the password: %d", got)
	}

	bob.expect(403, "forbidden", "GET", "/instance/mcp", nil)
	bob.expect(403, "forbidden", "PUT", "/instance/mcp", map[string]any{"enabled": false, "version": "x"})
}

// addUserWith adds a member without any permission.
func addUserWith(f *mcpFixture, name string) (string, *client) {
	return addUser(f.srv, f.alice, f.org, name)
}

func TestIntegrationMCPTools(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	rw := f.agent(f.connect(f.alice, true, chosen{Project: "payment-api"}, chosen{"shared", []string{"prod"}}).access, nil)
	ro := f.agent(f.connect(f.alice, false, chosen{"payment-api", []string{"dev"}}).access, nil)

	// Each operation the tools use exists, and none has gone by another name.
	_, api := Routes(f.deps)
	ids := map[string]bool{}
	for _, p := range api.OpenAPI().Paths {
		for _, op := range []*huma.Operation{p.Get, p.Post, p.Put, p.Patch, p.Delete} {
			if op != nil {
				ids[op.OperationID] = true
			}
		}
	}
	for id := range httpapi.AgentOperations {
		if !ids[id] {
			t.Errorf("no operation %s", id)
		}
	}

	// Reading.
	var projects struct {
		Projects []struct {
			Name         string `json:"name"`
			Environments []struct {
				Name string `json:"name"`
			} `json:"environments"`
		} `json:"projects"`
	}
	rw.must("list_projects", nil, &projects)
	if len(projects.Projects) != 2 {
		t.Fatalf("projects = %+v", projects)
	}
	ro.must("list_projects", nil, &projects)
	if len(projects.Projects) != 1 || len(projects.Projects[0].Environments) != 1 {
		t.Fatalf("projects of dev only = %+v", projects)
	}
	var auth struct {
		CanWrite bool `json:"can_write"`
	}
	ro.must("get_authorization", nil, &auth)
	if auth.CanWrite {
		t.Fatal("read-only authorization says it can write")
	}
	var keys struct {
		Keys []struct {
			Key       string `json:"key"`
			Reference string `json:"reference"`
		} `json:"keys"`
	}
	rw.must("list_keys", inEnv("payment-api", "dev"), &keys)
	if len(keys.Keys) != 2 {
		t.Fatalf("keys = %+v", keys)
	}
	ro.refused("not_found", "list_keys", inEnv("payment-api", "prod"))
	ro.refused("not_found", "list_keys", inEnv("hidden", "dev"))
	rw.refused("not_found", "list_keys", inEnv("hidden", "dev"))
	for _, text := range []string{"hidden", "HIDDEN_KEY"} {
		if got, _ := rw.call("search", map[string]any{"text": text}, nil); strings.Contains(strings.ToLower(got), "hidden") {
			t.Fatalf("search finds what is not authorized: %s", got)
		}
	}
	if got, _ := ro.call("compare_environments", map[string]any{"project": "payment-api"}, nil); strings.Contains(got, "prod") || strings.Contains(got, "STRIPE") {
		t.Fatalf("compare shows other environments: %s", got)
	}
	for _, a := range []*agent{ro, rw} {
		a.must("list_changes", inEnv("payment-api", "dev"), nil)
		a.must("list_certificates", nil, nil)
		a.must("list_approval_requests", nil, nil)
	}

	// Every project: also those created later, and only what the user sees.
	whole := f.agent(f.connect(f.alice, true).access, nil)
	f.alice.must("POST", f.o+"/projects", map[string]any{"name": "later", "environments": []map[string]any{{"name": "dev", "color": "celadon"}}}, nil)
	whole.must("list_projects", nil, &projects)
	if len(projects.Projects) != 4 {
		t.Fatalf("every project = %+v", projects)
	}
	whole.must("list_keys", inEnv("later", "dev"), nil)
	rw.refused("not_found", "list_keys", inEnv("later", "dev"))
	var scope struct {
		AllProjects bool     `json:"all_projects"`
		Projects    []chosen `json:"projects"`
	}
	whole.must("get_authorization", nil, &scope)
	if !scope.AllProjects || len(scope.Projects) != 0 {
		t.Fatalf("authorization for every project = %+v", scope)
	}
	var mine struct {
		Agents []struct {
			Projects []chosen `json:"projects"`
		} `json:"agents"`
	}
	f.alice.must("GET", "/me/agents", nil, &mine)
	if len(mine.Agents) != 3 || mine.Agents[0].Projects != nil || mine.Agents[1].Projects == nil {
		t.Fatalf("agents = %+v", mine)
	}
	_, lender := addUserWith(f, "lender")
	none := f.agent(f.connect(lender, true).access, nil)
	none.must("list_projects", nil, &projects)
	if len(projects.Projects) != 0 {
		t.Fatalf("a user without permissions lends their agent %+v", projects)
	}
	none.refused("not_found", "list_keys", inEnv("later", "dev"))
	f.alice.must("DELETE", f.o+"/projects/later", nil, nil)

	// Read-only: write tools are neither listed nor callable.
	if slices.Contains(ro.tools(), "generate_key_value") || !slices.Contains(rw.tools(), "generate_key_value") {
		t.Fatalf("tools: %v, %v", ro.tools(), rw.tools())
	}
	if _, err := ro.s.CallTool(context.Background(), &mcp.CallToolParams{Name: "generate_key_value", Arguments: inEnv("payment-api", "dev", "key", "X")}); err == nil {
		t.Fatal("a read-only agent called a write tool")
	}

	// Writing.
	var saved struct {
		Status   string `json:"status"`
		Approval int    `json:"approval_request"`
	}
	rw.must("create_environment", map[string]any{"project": "payment-api", "name": "staging", "copy_from": "dev"}, nil)
	rw.refused("forbidden", "create_environment", map[string]any{"project": "shared", "name": "staging"})
	rw.must("create_folder", inEnv("payment-api", "dev", "path", "/db/replica"), nil)
	rw.must("generate_key_value", inEnv("payment-api", "dev", "key", "JWT_SECRET", "length", 48, "alphabet", "hex"), &saved)
	first := f.value("payment-api", "dev", "JWT_SECRET")
	if saved.Status != "saved" || len(first) != 48 || strings.Trim(first, "0123456789abcdef") != "" {
		t.Fatalf("generated %q: %+v", first, saved)
	}
	rw.refused("key_exists", "generate_key_value", inEnv("payment-api", "dev", "key", "JWT_SECRET"))
	rw.must("generate_key_value", inEnv("payment-api", "dev", "key", "JWT_SECRET", "replace", true), nil)
	if f.value("payment-api", "dev", "JWT_SECRET") == first {
		t.Fatal("the value was not replaced")
	}
	ref := inEnv("payment-api", "dev", "key", "OPENAI", "source_project", "shared", "source_environment", "prod", "source_key", "OPENAI_API_KEY")
	rw.must("set_key_to_reference", ref, nil)
	if got := f.value("payment-api", "dev", "OPENAI"); got != "value-openai-1" {
		t.Fatalf("reference gives %q", got)
	}
	ref["source_project"], ref["source_environment"], ref["source_key"], ref["key"] = "hidden", "dev", "HIDDEN_KEY", "OTHER"
	rw.refused("not_found", "set_key_to_reference", ref)
	// A reference to something outside the authorization is not named.
	if got, _ := ro.call("list_keys", inEnv("payment-api", "dev"), nil); strings.Contains(got, "shared.prod") || !strings.Contains(got, "outside this authorization") {
		t.Fatalf("foreign reference: %s", got)
	}

	// A protected environment: the change waits for a person.
	f.alice.must("PUT", f.o+"/approval-protection/environments/payment-api/prod", map[string]bool{"protected": true}, nil)
	rw.must("generate_key_value", inEnv("payment-api", "prod", "key", "JWT_SECRET", "note", "for login"), &saved)
	if saved.Status != "waiting_approval" || saved.Approval == 0 {
		t.Fatalf("protected: %+v", saved)
	}
	if got, _ := rw.call("get_approval_request", map[string]any{"number": saved.Approval}, nil); !strings.Contains(got, `"status":"pending"`) {
		t.Fatalf("approval: %s", got)
	}
	ro.refused("not_found", "get_approval_request", map[string]any{"number": saved.Approval})

	// The agent has no more than its user: bob may list /db and write nothing.
	bobID, bob := addUserWith(f, "bob")
	f.alice.must("POST", f.o+"/policies", map[string]any{"subject_type": "user", "subject_id": bobID, "project": "payment-api", "scope": "dev:/db/*", "actions": []string{"list"}}, nil)
	b := f.agent(f.connect(bob, true, chosen{"payment-api", []string{"dev"}}).access, nil)
	b.must("list_keys", inEnv("payment-api", "dev"), &keys)
	if len(keys.Keys) != 1 || keys.Keys[0].Key != "DATABASE_URL" {
		t.Fatalf("keys of bob = %+v", keys)
	}
	b.refused("forbidden", "generate_key_value", inEnv("payment-api", "dev", "folder", "/db", "key", "NEW"))
	b.refused("forbidden", "request_key_values", inEnv("payment-api", "dev", "keys", []map[string]string{{"folder": "/db", "key": "NEW"}}))

	// The audit log tells the agent's work from the user's own.
	var log struct {
		Events []struct {
			Action string         `json:"action"`
			Actor  string         `json:"actor"`
			Detail map[string]any `json:"detail"`
		} `json:"events"`
	}
	f.alice.must("GET", f.o+"/audit?limit=200", nil, &log)
	byAgent := 0
	for _, e := range log.Events {
		if e.Detail["agent"] == "Test Agent" && e.Actor == "alice" {
			byAgent++
		}
	}
	if byAgent < 5 {
		t.Fatalf("%d audit records name the agent: %+v", byAgent, log.Events)
	}
}

type inputStatus struct {
	ID       string `json:"request_id"`
	Status   string `json:"status"`
	URL      string `json:"url"`
	Approval *int   `json:"approval_request"`
}

func TestIntegrationMCPInput(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	a := f.agent(f.connect(f.alice, true, chosen{Project: "payment-api"}).access, nil)
	other := f.agent(f.connect(f.alice, true, chosen{Project: "payment-api"}).access, nil)
	_, bob := addUserWith(f, "bob")

	ask := func(env string, keys ...string) (inputStatus, string) {
		t.Helper()
		var list []map[string]string
		for _, k := range keys {
			list = append(list, map[string]string{"key": k})
		}
		var r inputStatus
		a.must("request_key_values", inEnv("payment-api", env, "keys", list, "note", "From the Stripe dashboard"), &r)
		if r.Status != "waiting" || r.URL != f.public+"/agents/input/"+r.ID {
			t.Fatalf("request = %+v", r)
		}
		return r, "/agent-inputs/" + r.ID
	}
	status := func(r inputStatus) inputStatus {
		t.Helper()
		var out inputStatus
		a.must("get_input_status", map[string]any{"request_id": r.ID}, &out)
		return out
	}
	fill := func(values ...string) map[string]any { return map[string]any{"values": values} }

	// One new key, one that exists; a value of several lines is kept.
	r, path := ask("dev", "STRIPE", "PORT")
	var page struct {
		Agent  string `json:"agent"`
		Note   string `json:"note"`
		Status string `json:"status"`
		Keys   []struct {
			Key    string `json:"key"`
			Exists bool   `json:"exists"`
		} `json:"keys"`
	}
	f.alice.must("GET", path, nil, &page)
	if page.Agent != "Test Agent" || page.Note == "" || len(page.Keys) != 2 || page.Keys[0].Exists || !page.Keys[1].Exists {
		t.Fatalf("page = %+v", page)
	}
	newClient(t, f.srv).expect(401, "unauthenticated", "GET", path, nil)
	bob.expect(403, "agent_input_other_user", "GET", path, nil)
	bob.expect(403, "agent_input_other_user", "POST", path, fill("a", "b"))
	other.refused("not_found", "get_input_status", map[string]any{"request_id": r.ID})
	f.alice.expect(422, "validation_failed", "POST", path, fill("only one"))
	f.alice.expect(422, "validation_failed", "POST", path, fill("a", ""))
	f.alice.must("POST", path, fill("line 1\nline 2", "9090"), nil)
	if got := f.value("payment-api", "dev", "STRIPE"); got != "line 1\nline 2" {
		t.Fatalf("STRIPE = %q", got)
	}
	if got := f.value("payment-api", "dev", "PORT"); got != "9090" {
		t.Fatalf("PORT = %q", got)
	}
	if got := status(r); got.Status != "filled" || got.URL != "" {
		t.Fatalf("status = %+v", got)
	}
	f.alice.expect(409, "agent_input_answered", "POST", path, fill("x", "y"))

	// Refused by the user.
	r, path = ask("dev", "OTHER")
	f.alice.must("POST", path+"/decline", nil, nil)
	if got := status(r); got.Status != "declined" {
		t.Fatalf("status = %+v", got)
	}
	f.alice.expect(409, "agent_input_answered", "POST", path, fill("x"))

	// Too late.
	r, path = ask("dev", "OTHER")
	f.expireInput(r.ID)
	f.alice.expect(410, "agent_input_expired", "POST", path, fill("x"))
	if got := status(r); got.Status != "expired" {
		t.Fatalf("status = %+v", got)
	}

	// Protected: entering is not approving.
	f.alice.must("PUT", f.o+"/approval-protection/environments/payment-api/prod", map[string]bool{"protected": true}, nil)
	r, path = ask("prod", "STRIPE_KEY")
	f.alice.must("POST", path, fill("sk-new"), nil)
	if got := status(r); got.Status != "waiting_approval" || got.Approval == nil {
		t.Fatalf("status = %+v", got)
	}
	if got := f.value("payment-api", "prod", "STRIPE_KEY"); got != "value-stripe-1" {
		t.Fatalf("changed before approval: %q", got)
	}

	// Nothing that could not be saved is asked for.
	one := func(folder, key string) []map[string]string {
		return []map[string]string{{"folder": folder, "key": key}}
	}
	a.refused("folder_not_found", "request_key_values", inEnv("payment-api", "dev", "keys", one("/nope", "A")))
	a.refused("invalid_key", "request_key_values", inEnv("payment-api", "dev", "keys", one("/", "1 A")))
	a.refused("not_found", "request_key_values", inEnv("shared", "prod", "keys", one("/", "A")))

	// Revoking the agent closes its pages.
	_, path = ask("dev", "LATE")
	var list struct {
		Agents []struct {
			ID string `json:"id"`
		} `json:"agents"`
	}
	f.alice.must("GET", "/me/agents", nil, &list)
	for _, g := range list.Agents {
		f.alice.must("DELETE", "/me/agents/"+g.ID, nil, nil)
	}
	f.alice.expect(410, "agent_input_expired", "POST", path, fill("x"))
}

// expireInput moves the end of a request for values into the past.
func (f *mcpFixture) expireInput(id string) {
	f.t.Helper()
	ctx := context.Background()
	raw, err := f.deps.Redis.Get(ctx, "envark:agent-input:"+id).Bytes()
	if err != nil {
		f.t.Fatal(err)
	}
	var r map[string]any
	_ = json.Unmarshal(raw, &r)
	r["expires_at"] = time.Now().Add(-time.Second)
	b, _ := json.Marshal(r)
	if err := f.deps.Redis.Set(ctx, "envark:agent-input:"+id, b, time.Hour).Err(); err != nil {
		f.t.Fatal(err)
	}
}

// A client that can show links gets one from the server and, once the user
// saved the values, the outcome in the same call.
func TestIntegrationMCPInputElicitation(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	var opened *mcp.ElicitParams
	action := "accept"
	opts := &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
		ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			opened = r.Params
			if action == "accept" {
				path := "/agent-inputs/" + r.Params.URL[strings.LastIndexByte(r.Params.URL, '/')+1:]
				if status, code := f.alice.do("POST", path, map[string]any{"values": []string{"typed"}}, nil); status != 200 {
					return nil, fmt.Errorf("fill: %d %s", status, code)
				}
			}
			return &mcp.ElicitResult{Action: action}, nil
		},
	}
	a := f.agent(f.connect(f.alice, true, chosen{Project: "payment-api"}).access, opts)
	args := inEnv("payment-api", "dev", "keys", []map[string]string{{"key": "TYPED"}})
	var got inputStatus
	a.must("request_key_values", args, &got)
	if opened == nil || opened.Mode != "url" || !strings.Contains(opened.Message, "TYPED") || got.Status != "filled" {
		t.Fatalf("opened %+v, got %+v", opened, got)
	}
	if v := f.value("payment-api", "dev", "TYPED"); v != "typed" {
		t.Fatalf("TYPED = %q", v)
	}
	action = "decline"
	a.refused("declined", "request_key_values", args)
}
