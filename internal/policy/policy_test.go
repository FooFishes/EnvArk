package policy

import (
	"encoding/json"
	"testing"
	"uuid"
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
