package policy

import (
	"encoding/json"
	"slices"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/auth"
)

func TestParseScope(t *testing.T) {
	cases := []struct {
		in   string
		want Scope
	}{
		{"prod:/*", Scope{Env: "prod", Folder: "/"}},
		{"prod:/ai/*", Scope{Env: "prod", Folder: "/ai"}},
		{"*:/ai/models/*", Scope{Env: "*", Folder: "/ai/models"}},
		{"prod:/ai/OPENAI_API_KEY", Scope{Env: "prod", Folder: "/ai", Key: "OPENAI_API_KEY"}},
		{"dev:/DATABASE_URL", Scope{Env: "dev", Folder: "/", Key: "DATABASE_URL"}},
	}
	for _, c := range cases {
		got, err := ParseScope(c.in)
		if err != nil {
			t.Errorf("ParseScope(%q): %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseScope(%q) = %+v, want %+v", c.in, got, c.want)
		}
		if got.String() != c.in {
			t.Errorf("String() = %q, want %q", got.String(), c.in)
		}
	}
	for _, bad := range []string{"", "prod", "prod:", "prod:ai/*", "PROD:/*", "prod:/AI/*", "prod:/ai/", ":/*", "prod:/ai/1KEY"} {
		if _, err := ParseScope(bad); err == nil {
			t.Errorf("ParseScope(%q) should fail", bad)
		}
	}
}

func TestPathsEvaluation(t *testing.T) {
	proj := uuid.New()
	other := uuid.New()
	mustScope := func(s string) Scope {
		sc, err := ParseScope(s)
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	p := NewPaths([]Rule{
		{ProjectID: proj, Scope: mustScope("prod:/ai/*"), Actions: []Action{ActionRead}},
		{ProjectID: proj, Scope: mustScope("dev:/*"), Actions: []Action{ActionList, ActionWrite}},
		{ProjectID: proj, Scope: mustScope("prod:/payment/STRIPE_KEY"), Actions: []Action{ActionList}},
	})

	if !p.SeesProject(proj) || p.SeesProject(other) {
		t.Fatal("project visibility wrong")
	}
	if !p.SeesEnv(proj, "prod") || !p.SeesEnv(proj, "dev") || p.SeesEnv(proj, "staging") {
		t.Fatal("environment visibility wrong")
	}
	// Folder visibility: the path to a granted folder or key is visible, siblings are not.
	for folder, want := range map[string]bool{"/": true, "/ai": true, "/ai/models": true, "/payment": true, "/db": false} {
		if got := p.SeesFolder(proj, "prod", folder); got != want {
			t.Errorf("SeesFolder(prod, %s) = %v, want %v", folder, got, want)
		}
	}
	if !p.Can(proj, "prod", "/ai/models", "KEY", ActionRead) {
		t.Error("read under /ai/* should be allowed")
	}
	if !p.Can(proj, "prod", "/ai", "KEY", ActionList) {
		t.Error("read implies list")
	}
	if p.Can(proj, "prod", "/payment", "OTHER", ActionList) {
		t.Error("only STRIPE_KEY is listed in /payment")
	}
	if p.Can(proj, "prod", "/payment", "STRIPE_KEY", ActionRead) {
		t.Error("STRIPE_KEY is list-only")
	}
	if !p.CanFolder(proj, "dev", "/new", ActionWrite) || p.CanFolder(proj, "prod", "/ai", ActionWrite) {
		t.Error("folder write wrong")
	}
	if p.CanProject(proj, ActionWrite) {
		t.Error("no rule covers every environment")
	}
	all := NewPaths([]Rule{{ProjectID: proj, Scope: mustScope("*:/*"), Actions: AllActions}})
	if !all.CanProject(proj, ActionDelete) {
		t.Error("*:/* with delete covers the project")
	}
}

func TestSettings(t *testing.T) {
	s := NewSettings()
	if s.Group(GroupSecrets) != None {
		t.Fatal("empty settings grant nothing")
	}
	s.AddBuiltin(RoleAuditor)
	if !s.Can("audit.logs", View) || s.Can("audit.logs", Edit) || s.Can("instance.backup", View) {
		t.Fatal("auditor sees every organization group read-only and no instance group")
	}
	raw, _ := json.Marshal(RolePermissions{
		Groups: map[Group]string{GroupSecrets: "edit", GroupInstance: "edit"},
		Items:  map[string]string{"members.users": "edit", "instance.backup": "edit", "bogus.item": "edit"},
	})
	s.AddCustom(raw)
	if !s.Can("secrets.file_size_limit", Edit) || !s.Can("members.users", Edit) || s.Can("members.groups", Edit) {
		t.Fatal("custom role grants wrong")
	}
	if s.Group(GroupInstance) != None {
		t.Fatal("custom roles cannot grant the instance group")
	}
	snap := s.Snapshot()
	if snap["secrets.projects"] != "edit" || snap["members.groups"] != "view" {
		t.Fatalf("snapshot = %v", snap)
	}
}

func TestValidators(t *testing.T) {
	for _, k := range []string{"A", "_X", "DATABASE_URL", "a1"} {
		if !ValidKey(k) {
			t.Errorf("ValidKey(%q) = false", k)
		}
	}
	for _, k := range []string{"", "1A", "A-B", "A.B", "A B"} {
		if ValidKey(k) {
			t.Errorf("ValidKey(%q) = true", k)
		}
	}
	for _, p := range []string{"/", "/a", "/payment/stripe-v2"} {
		if !ValidFolderPath(p) {
			t.Errorf("ValidFolderPath(%q) = false", p)
		}
	}
	for _, p := range []string{"", "a", "/a/", "//a", "/A", "/-a"} {
		if ValidFolderPath(p) {
			t.Errorf("ValidFolderPath(%q) = true", p)
		}
	}
	if ParentFolder("/a/b") != "/a" || ParentFolder("/a") != "/" {
		t.Error("ParentFolder wrong")
	}
}

func TestSingleUse(t *testing.T) {
	proj := uuid.NewV7()
	once, lasting, kms := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	db, _ := ParseScope("prod:/db/*")
	app, _ := ParseScope("prod:/app/*")
	p := NewPaths([]Rule{
		{ID: once, ProjectID: proj, Scope: db, Actions: AllActions, SingleUse: true},
		{ID: lasting, ProjectID: proj, Scope: app, Actions: []Action{ActionList, ActionRead}},
		{ID: kms, ProjectID: proj, Kind: KindKMS, Name: "*", Actions: []Action{ActionSign, ActionManage}, SingleUse: true},
	})
	if got := p.SingleUse(); len(got) != 2 {
		t.Fatalf("SingleUse = %v", got)
	}
	// Checks note nothing; lasting rules and listing never do.
	if !p.Can(proj, "prod", "/db", "PASSWORD", ActionRead) || !p.UseKey(proj, "prod", "/app", "TOKEN", ActionRead) ||
		!p.UseKey(proj, "prod", "/db", "PASSWORD", ActionList) {
		t.Fatal("allowed checks refused")
	}
	if got := p.TakePending(); len(got) != 0 {
		t.Fatalf("pending %v", got)
	}
	// Whole folders, keeping on (rotation) and managing never go by a single use.
	if p.CanFolder(proj, "prod", "/db", ActionWrite) || p.CanLasting(proj, "prod", "/db", "PASSWORD", ActionWrite) ||
		p.CanNamed(KindKMS, proj, "release", ActionManage) || p.CanAllNamed(KindKMS, proj, ActionSign) {
		t.Fatal("single-use rule allowed a lasting action")
	}
	if !p.UseKey(proj, "prod", "/db", "PASSWORD", ActionRead) || !p.UseNamed(KindKMS, proj, "release", ActionSign) {
		t.Fatal("single-use checks refused")
	}
	want := []Use{{once, KeyObject("prod", "/db", "PASSWORD")}, {kms, "kms:release"}}
	if got := p.TakePending(); !slices.Equal(got, want) {
		t.Fatalf("pending = %v, want %v", got, want)
	}
	// A used object is no longer allowed; the others still are.
	p.SetUsed(once, KeyObject("prod", "/db", "PASSWORD"))
	if p.Can(proj, "prod", "/db", "PASSWORD", ActionRead) || !p.Can(proj, "prod", "/db", "PASSWORD", ActionList) {
		t.Fatal("used key")
	}
	if !p.Can(proj, "prod", "/db", "USER", ActionRead) {
		t.Fatal("unused key refused")
	}
}

func TestScopeObjects(t *testing.T) {
	in := ScopeObjects("prod:/db/*")
	for o, want := range map[string]bool{
		"secret:prod:/db/PASSWORD": true,
		"secret:prod:/db/sub/USER": true,
		"secret:prod:/PASSWORD":    false,
		"secret:dev:/db/PASSWORD":  false,
		"kms:release":              false,
	} {
		if in(o) != want {
			t.Errorf("prod:/db/* covers %s = %v", o, !want)
		}
	}
	if KeyObject("prod", "/", "TOKEN") != "secret:prod:/TOKEN" || !ScopeObjects("*:/*")("secret:prod:/TOKEN") {
		t.Error("root key")
	}
	all := ScopeObjects("kms:*")
	if !all("kms:a") || all("cert:a") || !ScopeObjects("cert:web")("cert:web") || ScopeObjects("cert:web")("cert:api") {
		t.Error("named scopes")
	}
}

func TestFingerprint(t *testing.T) {
	proj := uuid.New()
	mustScope := func(s string) Scope {
		sc, err := ParseScope(s)
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	a := Rule{ID: uuid.New(), ProjectID: proj, Scope: mustScope("dev:/*"), Actions: []Action{ActionRead}}
	b := Rule{ID: uuid.New(), ProjectID: proj, Scope: mustScope("prod:/api/*"), Actions: []Action{ActionList}, SingleUse: true}
	c := Rule{ID: uuid.New(), ProjectID: proj, Kind: KindCert, Name: "*", Actions: []Action{"download"}}
	base := NewPaths([]Rule{a, b, c}).Fingerprint()
	if got := NewPaths([]Rule{c, b, a}).Fingerprint(); got != base {
		t.Fatal("the order rules load in changes the fingerprint")
	}
	if NewPaths([]Rule{a, c}).Fingerprint() == base {
		t.Fatal("a rule taken back keeps the fingerprint")
	}
	narrowed := a
	narrowed.Scope = mustScope("dev:/api/*")
	if NewPaths([]Rule{narrowed, b, c}).Fingerprint() == base {
		t.Fatal("a narrowed rule keeps the fingerprint")
	}
	used := NewPaths([]Rule{a, b, c})
	used.SetUsed(b.ID, KeyObject("prod", "/api", "TOKEN"))
	if used.Fingerprint() == base {
		t.Fatal("a used single-use rule keeps the fingerprint")
	}
}

// An agent's authorization narrows what the rules of its user allow.
func TestPathsOfAgent(t *testing.T) {
	proj, other := uuid.New(), uuid.New()
	every, err := ParseScope("*:/*")
	if err != nil {
		t.Fatal(err)
	}
	paths := func(a *auth.Agent) *Paths {
		p := NewPaths([]Rule{
			{ProjectID: proj, Scope: every, Actions: AllActions},
			{ProjectID: other, Scope: every, Actions: AllActions},
		})
		p.agent = a
		return p
	}
	for _, c := range []struct {
		name    string
		agent   *auth.Agent
		env     string
		sees    bool
		allowed []Action
		project bool
	}{
		{"the user", nil, "prod", true, AllActions, true},
		{"read-only", &auth.Agent{Projects: map[uuid.UUID][]string{proj: nil}}, "prod", true, []Action{ActionList}, true},
		{"read and write", &auth.Agent{Write: true, Projects: map[uuid.UUID][]string{proj: nil}}, "prod", true, AllActions, true},
		{"one environment", &auth.Agent{Write: true, Projects: map[uuid.UUID][]string{proj: {"dev"}}}, "dev", true, AllActions, false},
		{"all projects, read-only", &auth.Agent{AllProjects: true}, "prod", true, []Action{ActionList}, true},
		{"all projects", &auth.Agent{Write: true, AllProjects: true}, "prod", true, AllActions, true},
		{"another environment", &auth.Agent{Write: true, Projects: map[uuid.UUID][]string{proj: {"dev"}}}, "prod", false, nil, false},
		{"another project", &auth.Agent{Write: true, Projects: map[uuid.UUID][]string{other: nil}}, "prod", false, nil, false},
	} {
		p := paths(c.agent)
		if p.SeesEnv(proj, c.env) != c.sees || p.SeesFolder(proj, c.env, "/") != c.sees {
			t.Errorf("%s: sees %s = %v", c.name, c.env, !c.sees)
		}
		if got := p.CanProject(proj, ActionWrite); got != c.project {
			t.Errorf("%s: CanProject = %v", c.name, got)
		}
		for _, a := range AllActions {
			want := slices.Contains(c.allowed, a)
			if p.Can(proj, c.env, "/", "KEY", a) != want || p.CanLasting(proj, c.env, "/", "KEY", a) != want || p.CanFolder(proj, c.env, "/", a) != want {
				t.Errorf("%s: %s in %s, want %v", c.name, a, c.env, want)
			}
		}
	}

	s := NewSettings()
	s.AddBuiltin(RoleOrgAdmin)
	for write, level := range map[bool]Level{false: View, true: Edit} {
		got := s.forAgent(&auth.Agent{Write: write})
		if len(got.Snapshot()) != len(agentItems) || got.Can("members.users", View) {
			t.Errorf("settings of an agent, write %v: %v", write, got.Snapshot())
		}
		for _, item := range agentItems {
			if got.Item(item) != level {
				t.Errorf("%s of an agent, write %v: %v", item, write, got.Item(item))
			}
		}
		got = s.forAgent(&auth.Agent{Write: write, AllProjects: true, Manage: true})
		if got.Item("members.users") != level || got.Can("instance.backup", View) {
			t.Errorf("settings of a managing agent, write %v: %v", write, got.Snapshot())
		}
	}
}
