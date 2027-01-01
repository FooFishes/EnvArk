package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// Everything else EnvArk does, as actions of agents: what they run
// themselves, what the user confirms, and what stays with the user.

// secretName matches fields that hold a secret. (secret_id is the id of a key.)
var secretName = regexp.MustCompile(`(?i)^(values?|secret|plaintext|content|file|key_file|(.*_)?password|(.*_)?token|private_key|credential|root_key|shares|kit|client_secret)$`)

// notSecret are fields that only look like it, by operation.
var notSecret = map[string][]string{
	// What the agent itself encrypts or signs.
	"kmsEncrypt": {"plaintext"},
	// Whether to include the key in the file.
	"exportCertificate": {"private_key"},
}

// secretFields lists the paths of fields of a schema that look like secrets.
func secretFields(reg huma.Registry, s *huma.Schema, at string, seen []string) []string {
	if s == nil {
		return nil
	}
	if s.Ref != "" {
		if slices.Contains(seen, s.Ref) {
			return nil
		}
		return secretFields(reg, reg.SchemaFromRef(s.Ref), at, append(slices.Clone(seen), s.Ref))
	}
	out := secretFields(reg, s.Items, at+"[]", seen)
	for name, p := range s.Properties {
		path := strings.TrimPrefix(at+"."+name, ".")
		plain := p
		for plain.Ref != "" {
			plain = reg.SchemaFromRef(plain.Ref)
		}
		// Parts of a certificate, which is public.
		public := strings.HasSuffix(at, ".attributes[]") || strings.HasSuffix(at, ".extensions[]")
		if secretName.MatchString(name) && plain.Type == huma.TypeString && !public {
			out = append(out, path)
		}
		out = append(out, secretFields(reg, p, path, seen)...)
	}
	return out
}

func content(c map[string]*huma.MediaType) *huma.Schema {
	if c["application/json"] == nil {
		return nil
	}
	return c["application/json"].Schema
}

// Every operation says how agents use it, and none that takes or returns a
// secret is open to them without the user.
func TestIntegrationMCPActionsComplete(t *testing.T) {
	t.Parallel()
	f := identityServer(t)
	_, api := Routes(f.deps)
	spec := api.OpenAPI()
	known := map[string]bool{}
	for path, item := range spec.Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op == nil || !strings.HasPrefix(path, httpapi.Prefix) {
				continue
			}
			id := op.OperationID
			known[id] = true
			use, ok := httpapi.AgentOperations[id]
			if !ok {
				t.Errorf("httpapi.AgentOperations does not say how agents use %s", id)
			}
			if use.Mode == httpapi.AgentConsole && use.Why == "" {
				t.Errorf("%s: no reason", id)
			}
			if use.Mode < httpapi.AgentRead || use.Tool {
				continue
			}
			var takes, gives []string
			if op.RequestBody != nil {
				takes = secretFields(spec.Components.Schemas, content(op.RequestBody.Content), "", nil)
			}
			for status, r := range op.Responses {
				if strings.HasPrefix(status, "2") {
					gives = append(gives, secretFields(spec.Components.Schemas, content(r.Content), "", nil)...)
				}
			}
			for _, x := range takes {
				if !slices.Contains(use.Secrets, x) && !slices.Contains(notSecret[id], x) {
					t.Errorf("%s takes %s from agents", id, x)
				}
			}
			for _, x := range gives {
				if !slices.Contains(use.Hides, x) && !slices.Contains(notSecret[id], x) {
					t.Errorf("%s returns %s to agents", id, x)
				}
			}
			for _, x := range use.Secrets {
				if !slices.Contains(takes, x) {
					t.Errorf("%s: no secret %s in the body", id, x)
				}
			}
			for _, x := range use.Hides {
				if !slices.Contains(gives, x) {
					t.Errorf("%s: no secret %s in the result", id, x)
				}
			}
			if len(use.Secrets)+len(use.Hides) > 0 && use.Mode != httpapi.AgentConfirm {
				t.Errorf("%s has secrets and is not confirmed", id)
			}
			for _, p := range op.Parameters {
				if use.Mode == httpapi.AgentConfirm && p.Schema != nil && p.Schema.Format == "uuid" && use.IDs[p.Name] == "" {
					t.Errorf("%s: the user would see the bare id %s", id, p.Name)
				}
			}
		}
	}
	for id, use := range httpapi.AgentOperations {
		if !known[id] {
			t.Errorf("no operation %s", id)
		}
		for _, source := range use.IDs {
			if source != httpapi.AgentSubjects && httpapi.AgentOperations[source].Mode != httpapi.AgentRead {
				t.Errorf("%s: agents cannot read %s", id, source)
			}
		}
	}
}

type foundActions struct {
	Actions []struct {
		Action string `json:"action"`
		Use    string `json:"use"`
	} `json:"actions"`
}

func (r foundActions) use(id string) string {
	for _, a := range r.Actions {
		if a.Action == id {
			return a.Use
		}
	}
	return ""
}

// run is the arguments of read_data and run_action.
func run(action string, params, body map[string]any) map[string]any {
	m := map[string]any{"action": action}
	if params != nil {
		m["parameters"] = params
	}
	if body != nil {
		m["body"] = body
	}
	return m
}

type actionPage struct {
	Agent     string `json:"agent"`
	Operation string `json:"operation"`
	Status    string `json:"status"`
	Hides     bool   `json:"hides"`
	Approval  *int   `json:"approval"`
	Fields    []struct {
		Name   string   `json:"name"`
		Values []string `json:"values"`
	} `json:"fields"`
	Secrets []struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Required bool   `json:"required"`
		For      string `json:"for"`
	} `json:"secrets"`
	Results []struct {
		Name     string `json:"name"`
		Value    string `json:"value"`
		Secret   bool   `json:"secret"`
		FileName string `json:"file_name"`
	} `json:"results"`
}

func (p actionPage) field(name string) string {
	for _, f := range p.Fields {
		if f.Name == name {
			return strings.Join(f.Values, ",")
		}
	}
	return "missing"
}

func (p actionPage) result(name string) string {
	for _, r := range p.Results {
		if r.Name == name {
			return r.Value
		}
	}
	return ""
}

// prepare has the agent prepare an action and the user open its page.
func (f *mcpFixture) prepare(a *agent, tool string, args map[string]any) (string, actionPage) {
	f.t.Helper()
	var r inputStatus
	a.must(tool, args, &r)
	if r.Status != "waiting" || r.URL != f.public+"/agents/confirm/"+r.ID {
		f.t.Fatalf("%v: %+v", args, r)
	}
	var page actionPage
	f.alice.must("GET", "/agent-actions/"+r.ID, nil, &page)
	if page.Agent != "Test Agent" || page.Status != "waiting" || len(page.Results) != 0 {
		f.t.Fatalf("page = %+v", page)
	}
	return r.ID, page
}

func (f *mcpFixture) confirm(id string, secrets map[string]string) actionPage {
	f.t.Helper()
	var page actionPage
	f.alice.must("POST", "/agent-actions/"+id, map[string]any{"secrets": secrets}, &page)
	return page
}

// outcome is what the agent learns, as JSON.
func (a *agent) outcome(id, status string) string {
	a.t.Helper()
	var s inputStatus
	text, failed := a.call("get_input_status", map[string]any{"request_id": id}, &s)
	if failed || s.Status != status {
		a.t.Fatalf("status: %s, want %s", text, status)
	}
	return text
}

func TestIntegrationMCPActions(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	some := f.agent(f.connect(f.alice, true, chosen{Project: "payment-api"}, chosen{"shared", []string{"prod"}}).access, nil)
	ro := f.agent(f.connect(f.alice, false).access, nil)
	all := f.agent(f.connect(f.alice, true).access, nil)
	f.manage = true
	admin := f.agent(f.connect(f.alice, true).access, nil)
	viewer := f.agent(f.connect(f.alice, false).access, nil)
	_, bob := addUserWith(f, "bob")
	dev := map[string]any{"project": "payment-api", "env": "dev"}

	// What each authorization is told it can do.
	var found foundActions
	admin.must("find_actions", nil, &found)
	for id, want := range map[string]string{
		"listMembers": "read_data", "updateProject": "run_action", "deleteProject": "run_action, then the user confirms",
		"revealSecret": "only the user, in the EnvArk console", "login": "",
	} {
		if got := found.use(id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	all.must("find_actions", map[string]any{"query": "members"}, &found)
	if got := found.use("listMembers"); got != "not part of this authorization" {
		t.Errorf("listMembers without managing: %q", got)
	}
	if text, _ := admin.call("describe_action", map[string]any{"action": "createDatabase"}, nil); !strings.Contains(text, `"user_enters":["password"]`) || strings.Contains(text, `$ref`) {
		t.Errorf("createDatabase: %s", text)
	}
	all.must("describe_action", map[string]any{"action": "deleteProject"}, nil)

	// Every reading action that needs no parameter works, and tells no value
	// (agent.call looks for them).
	admin.must("find_actions", nil, &found)
	tried := 0
	for _, a := range found.Actions {
		if a.Use != "read_data" {
			continue
		}
		var d struct {
			Parameters []struct {
				Required bool `json:"required"`
			} `json:"parameters"`
			Body any `json:"body"`
		}
		admin.must("describe_action", map[string]any{"action": a.Action}, &d)
		if d.Body != nil || slices.ContainsFunc(d.Parameters, func(p struct {
			Required bool `json:"required"`
		}) bool {
			return p.Required
		}) {
			continue
		}
		admin.must("read_data", run(a.Action, nil, nil), nil)
		viewer.must("read_data", run(a.Action, nil, nil), nil)
		tried++
	}
	if tried < 20 {
		t.Errorf("only %d reading actions tried", tried)
	}
	some.must("read_data", run("getEnvironment", dev, nil), nil)
	some.must("read_data", run("compareEnvironments", map[string]any{"project": "payment-api"}, nil), nil)

	// The limits of an authorization.
	some.refused("not_found", "read_data", run("getProject", map[string]any{"project": "hidden"}, nil))
	some.refused("forbidden", "run_action", run("deleteProject", map[string]any{"project": "shared"}, nil))
	some.refused("agent_needs_manage", "read_data", run("listMembers", nil, nil))
	all.refused("agent_needs_manage", "run_action", run("createRole", nil, map[string]any{"name": "x"}))
	if slices.Contains(ro.tools(), "run_action") {
		t.Error("a read-only agent is offered run_action")
	}
	admin.refused("console_only", "read_data", run("readEnvironmentValues", dev, nil))
	admin.refused("console_only", "run_action", run("revealSecret", map[string]any{"secret": "x"}, nil))
	admin.refused("wrong_tool", "read_data", run("updateProject", map[string]any{"project": "shared"}, nil))
	admin.refused("wrong_tool", "run_action", run("listMembers", nil, nil))
	admin.refused("unknown_action", "run_action", run("login", nil, nil))
	admin.refused("unknown_action", "run_action", run("applyChanges", nil, nil))
	admin.refused("validation_failed", "read_data", run("getEnvironment", map[string]any{"project": "payment-api", "env": ".."}, nil))
	admin.refused("validation_failed", "read_data", run("getEnvironment", map[string]any{"project": "payment-api", "env": "dev", "reveal": true}, nil))

	// Direct changes.
	admin.must("run_action", run("createProject", nil, map[string]any{"name": "made", "environments": []map[string]any{{"name": "dev", "color": "celadon"}}}), nil)
	some.must("rename_key", inEnv("payment-api", "dev", "key", "PORT", "new_key", "HTTP_PORT"), nil)
	if got := f.value("payment-api", "dev", "HTTP_PORT"); got != "value-port-1" {
		t.Fatalf("renamed: %q", got)
	}

	// Deleting keys waits for the user; nobody else can answer, and not twice.
	del := inEnv("payment-api", "dev", "keys", []map[string]string{{"key": "HTTP_PORT"}, {"folder": "/db", "key": "DATABASE_URL"}})
	id, page := f.prepare(some, "delete_keys", del)
	if page.Operation != "applyChanges" || page.field("delete_keys") != "/HTTP_PORT,/db/DATABASE_URL" {
		t.Fatalf("page = %+v", page)
	}
	path := "/agent-actions/" + id
	newClient(t, f.srv).expect(401, "unauthenticated", "POST", path, map[string]any{})
	bob.expect(403, "agent_input_other_user", "GET", path, nil)
	bob.expect(403, "agent_input_other_user", "POST", path, map[string]any{})
	f.alice.expect(404, "agent_input_not_found", "GET", "/agent-inputs/"+id, nil)
	all.refused("not_found", "get_input_status", map[string]any{"request_id": id})
	f.value("payment-api", "dev", "HTTP_PORT")
	some.outcome(id, "waiting")
	f.confirm(id, nil)
	some.outcome(id, "done")
	f.alice.expect(409, "agent_input_answered", "POST", path, map[string]any{})
	some.refused("not_found", "delete_keys", del)

	// Refused.
	id, _ = f.prepare(some, "run_action", run("deleteEnvironment", map[string]any{"project": "payment-api", "env": "qa"}, nil))
	f.alice.must("POST", "/agent-actions/"+id+"/decline", nil, nil)
	some.outcome(id, "declined")
	f.alice.expect(409, "agent_input_answered", "POST", "/agent-actions/"+id, map[string]any{})
	f.alice.must("GET", f.env("payment-api", "qa"), nil, nil)

	// Too late.
	id, _ = f.prepare(some, "run_action", run("deleteEnvironment", map[string]any{"project": "payment-api", "env": "qa"}, nil))
	f.expireInput(id)
	f.alice.expect(410, "agent_input_expired", "POST", "/agent-actions/"+id, map[string]any{})

	// A secret of the result is on the page, once, and never told the agent.
	id, page = f.prepare(admin, "run_action", run("createAppRole", nil, map[string]any{"name": "ci", "ip_allowlist": []string{"10.0.0.0/8"}}))
	if !page.Hides || page.field("name") != "ci" {
		t.Fatalf("page = %+v", page)
	}
	page = f.confirm(id, nil)
	secret := page.result("secret")
	if secret == "" || page.result("approle.client_id") == "" {
		t.Fatalf("results = %+v", page)
	}
	if text := admin.outcome(id, "done"); strings.Contains(text, secret) || !strings.Contains(text, page.result("approle.client_id")) {
		t.Fatalf("the agent learns %s", text)
	}
	f.alice.must("GET", "/agent-actions/"+id, nil, &page)
	if b, _ := json.Marshal(page); strings.Contains(string(b), secret) && page.Results == nil {
		t.Fatalf("shown again: %s", b)
	}

	// Ids are names on the page; an unknown one is refused.
	var roles struct {
		AppRoles []struct{ ID string } `json:"approles"`
	}
	f.alice.must("GET", f.o+"/machines", nil, &roles)
	_, page = f.prepare(admin, "run_action", run("deleteAppRole", map[string]any{"approle": roles.AppRoles[0].ID}, nil))
	if page.field("approle") != "ci" {
		t.Fatalf("page = %+v", page)
	}
	admin.refused("not_found", "run_action", run("deleteAppRole", map[string]any{"approle": "0190a5a0-0000-7000-8000-000000000000"}, nil))

	// A role is named as well, built in or not.
	_, page = f.prepare(admin, "run_action", run("createMember", nil, map[string]any{"username": "dave", "roles": []string{"auditor"}}))
	if got := page.field("roles"); got == "missing" || got == "" {
		t.Fatalf("roles = %q", got)
	}

	// A secret of the body comes from the page, never from the agent.
	admin.refused("user_enters_this", "run_action", run("createMember", nil, map[string]any{"username": "carol", "password": identityPW}))
	id, page = f.prepare(admin, "run_action", run("createMember", nil, map[string]any{"username": "carol"}))
	if len(page.Secrets) != 1 || page.Secrets[0].Name != "password" || page.Secrets[0].Kind != "text" {
		t.Fatalf("page = %+v", page)
	}
	// What the operation refuses leaves the page open.
	f.alice.expect(422, "validation_failed", "POST", "/agent-actions/"+id, map[string]any{"secrets": map[string]string{"password": "short"}})
	f.alice.expect(422, "validation_failed", "POST", "/agent-actions/"+id, map[string]any{"secrets": map[string]string{"other": "x"}})
	f.confirm(id, map[string]string{"password": identityPW})
	admin.outcome(id, "done")

	// KMS: the agent encrypts, the user sees what it decrypts to.
	some.must("run_action", run("createKMSKey", map[string]any{"project": "payment-api"}, map[string]any{"name": "orders", "algorithm": "aes-256-gcm"}), nil)
	var enc struct {
		Result struct {
			Ciphertext string `json:"ciphertext"`
		} `json:"result"`
	}
	kms := map[string]any{"project": "payment-api", "key": "orders"}
	some.must("run_action", run("kmsEncrypt", kms, map[string]any{"plaintext": base64.StdEncoding.EncodeToString([]byte("hello"))}), &enc)
	id, _ = f.prepare(some, "run_action", run("kmsDecrypt", kms, map[string]any{"ciphertext": enc.Result.Ciphertext}))
	if got := f.confirm(id, nil).result("plaintext"); got != "aGVsbG8=" {
		t.Fatalf("decrypted: %q", got)
	}
	if text := some.outcome(id, "done"); strings.Contains(text, "aGVsbG8=") {
		t.Fatalf("the agent learns the plaintext: %s", text)
	}

	// The checks of the console apply when confirming; the page stays open.
	id, _ = f.prepare(all, "run_action", run("deleteProject", map[string]any{"project": "made"}, nil))
	f.staleVerification(f.alice)
	f.alice.expect(403, "reauth_required", "POST", "/agent-actions/"+id, map[string]any{})
	f.alice.must("POST", "/auth/reauth", map[string]string{"password": identityPW}, nil)
	f.confirm(id, nil)
	all.outcome(id, "done")

	// In a protected environment confirming is not approving.
	f.alice.must("PUT", f.o+"/approval-protection/environments/payment-api/prod", map[string]bool{"protected": true}, nil)
	id, _ = f.prepare(some, "delete_keys", inEnv("payment-api", "prod", "keys", []map[string]string{{"key": "STRIPE_KEY"}}))
	if page = f.confirm(id, nil); page.Status != "waiting_approval" || page.Approval == nil {
		t.Fatalf("page = %+v", page)
	}
	some.outcome(id, "waiting_approval")

	// Managing goes only with every project.
	q := f.open(f.authorizeQuery(f.register())).Query().Get("request")
	f.alice.expect(422, "validation_failed", "POST", "/auth/agents/requests/"+q+"/allow", map[string]any{"org": f.org, "projects": []chosen{{Project: "shared"}}, "manage": true})

	// The user's permissions apply when they confirm, not the agent's word.
	b := f.agent(f.connect(bob, true).access, nil)
	b.refused("not_found", "run_action", run("deleteProject", map[string]any{"project": "shared"}, nil))

	// Each confirmation names the agent and the user in the audit log.
	var log struct {
		Events []struct {
			Action string         `json:"action"`
			Actor  string         `json:"actor"`
			Detail map[string]any `json:"detail"`
		} `json:"events"`
	}
	f.alice.must("GET", f.o+"/audit?limit=200", nil, &log)
	byAgent := map[string]bool{}
	for _, e := range log.Events {
		if e.Detail["agent"] == "Test Agent" && e.Actor == "alice" {
			byAgent[e.Action] = true
		}
	}
	for _, want := range []string{"agent.decline", "project.create", "machine.create", "secret.delete"} {
		if !byAgent[want] {
			t.Errorf("no %s by the agent in %v", want, byAgent)
		}
	}
}

// The user changes what an agent may do without connecting it again.
func TestIntegrationMCPEditGrant(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	a := f.agent(f.connect(f.alice, true, chosen{Project: "payment-api"}).access, nil)
	_, bob := addUserWith(f, "bob")
	type grant struct {
		ID        string   `json:"id"`
		Write     bool     `json:"write"`
		AsksWrite bool     `json:"asks_write"`
		Manage    bool     `json:"manage"`
		Projects  []chosen `json:"projects"`
		ExpiresAt string   `json:"expires_at"`
		Version   string   `json:"version"`
	}
	read := func() grant {
		t.Helper()
		var list struct {
			Agents []grant `json:"agents"`
		}
		f.alice.must("GET", "/me/agents", nil, &list)
		return list.Agents[0]
	}
	body := func(projects []chosen, write, manage bool) map[string]any {
		return map[string]any{"projects": projects, "write": write, "manage": manage, "version": read().Version}
	}
	first := read()
	path := "/me/agents/" + first.ID
	if !first.AsksWrite {
		t.Fatalf("grant = %+v", first)
	}

	// Only by the user, within what they see, by the rules of the consent page.
	bob.expect(404, "not_found", "PUT", path, body(nil, true, true))
	f.alice.expect(404, "not_found", "PUT", path, body([]chosen{{Project: "nope"}}, true, false))
	f.alice.expect(422, "validation_failed", "PUT", path, body([]chosen{{Project: "shared"}}, true, true))
	f.alice.expect(422, "validation_failed", "PUT", path, map[string]any{"write": true})
	f.alice.expect(409, "stale", "PUT", path, map[string]any{"projects": nil, "write": true, "version": "old"})

	// More: at once, with the same token, and what waits stays open.
	waiting, _ := f.prepare(a, "run_action", run("deleteEnvironment", map[string]any{"project": "payment-api", "env": "qa"}, nil))
	a.refused("not_found", "list_keys", inEnv("shared", "prod"))
	a.refused("agent_needs_manage", "read_data", run("listMembers", nil, nil))
	f.alice.must("PUT", path, body(nil, true, true), nil)
	a.must("list_keys", inEnv("shared", "prod"), nil)
	a.must("read_data", run("listMembers", nil, nil), nil)
	a.outcome(waiting, "waiting")
	if g := read(); g.ExpiresAt != first.ExpiresAt || g.Projects != nil || !g.Manage {
		t.Fatalf("grant = %+v", g)
	}

	// Less: at once, and what waits is void, also for what is left.
	var asked inputStatus
	a.must("request_key_values", inEnv("payment-api", "dev", "keys", []map[string]string{{"key": "NEW"}}), &asked)
	f.alice.must("PUT", path, body([]chosen{{"payment-api", []string{"dev"}}}, true, false), nil)
	a.refused("not_found", "list_keys", inEnv("shared", "prod"))
	a.refused("not_found", "list_keys", inEnv("payment-api", "prod"))
	a.outcome(waiting, "expired")
	a.outcome(asked.ID, "expired")
	f.alice.expect(410, "agent_input_expired", "POST", "/agent-actions/"+waiting, map[string]any{})
	f.alice.expect(410, "agent_input_expired", "POST", "/agent-inputs/"+asked.ID, map[string]any{"values": []string{"x"}})
	f.prepare(a, "delete_keys", inEnv("payment-api", "dev", "keys", []map[string]string{{"key": "PORT"}}))

	// Read-only and back.
	f.alice.must("PUT", path, body([]chosen{{Project: "payment-api"}}, false, false), nil)
	if slices.Contains(a.tools(), "run_action") {
		t.Fatal("a read-only agent is offered run_action")
	}
	f.alice.must("PUT", path, body([]chosen{{Project: "payment-api"}}, true, false), nil)
	if !slices.Contains(a.tools(), "run_action") {
		t.Fatal("writing did not come back")
	}

	// An agent that asked for reading only does not get more.
	if _, err := f.deps.DB.Pool.Exec(context.Background(), "update agent_grants set asks_write = false, write = false"); err != nil {
		t.Fatal(err)
	}
	f.alice.expect(422, "validation_failed", "PUT", path, body([]chosen{{Project: "payment-api"}}, true, false))
}
