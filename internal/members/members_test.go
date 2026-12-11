package members

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// fixture builds an organization snapshot:
//
//	alice: instance admin, org_admin directly
//	bob:   member of "backend", which holds the custom role "release"
//	carol: auditor through the group "audit"
//	dave:  no roles at all
type fixture struct {
	v                         *orgView
	alice, bob, carol, dave   uuid.UUID
	backend, auditGroup, role uuid.UUID
}

func newFixture() fixture {
	f := fixture{
		alice: uuid.NewV7(), bob: uuid.NewV7(), carol: uuid.NewV7(), dave: uuid.NewV7(),
		backend: uuid.NewV7(), auditGroup: uuid.NewV7(), role: uuid.NewV7(),
	}
	now := time.Now()
	members := []gen.ListOrgMembersRow{
		{ID: f.alice, Username: "alice", IsInstanceAdmin: true, JoinedAt: now},
		{ID: f.bob, Username: "bob", JoinedAt: now},
		{ID: f.carol, Username: "carol", JoinedAt: now},
		{ID: f.dave, Username: "dave", JoinedAt: now},
	}
	groups := []gen.UserGroup{{ID: f.auditGroup, Name: "audit"}, {ID: f.backend, Name: "backend"}}
	perms, _ := json.Marshal(policy.RolePermissions{Items: map[string]string{"secrets.projects": "view", "kms.signing_keys": "edit"}})
	roles := []gen.Role{{ID: f.role, Name: "release", Permissions: perms}}
	admin, auditor := policy.RoleOrgAdmin, policy.RoleAuditor
	v := &orgView{
		members: members, memberByID: map[uuid.UUID]gen.ListOrgMembersRow{},
		groups: groups, groupByID: map[uuid.UUID]gen.UserGroup{},
		groupMembers: map[uuid.UUID][]gen.UserGroupMember{
			f.backend:    {{GroupID: f.backend, UserID: f.bob, AddedAt: now}},
			f.auditGroup: {{GroupID: f.auditGroup, UserID: f.carol, AddedAt: now}},
		},
		userGroups: map[uuid.UUID][]uuid.UUID{f.bob: {f.backend}, f.carol: {f.auditGroup}},
		roles:      roles, roleByID: map[uuid.UUID]gen.Role{f.role: roles[0]},
		bindings: []gen.RoleBinding{
			{ID: uuid.NewV7(), BuiltinRole: &admin, SubjectType: "user", SubjectID: f.alice},
			{ID: uuid.NewV7(), RoleID: &f.role, SubjectType: "group", SubjectID: f.backend},
			{ID: uuid.NewV7(), BuiltinRole: &auditor, SubjectType: "group", SubjectID: f.auditGroup},
		},
		policies: []gen.ListOrgPathPoliciesRow{
			{ID: uuid.NewV7(), ProjectName: "payment-api", SubjectType: "group", SubjectID: f.backend, Scope: "dev:/*", Actions: []string{"list", "read"}},
			{ID: uuid.NewV7(), ProjectName: "shared", SubjectType: "user", SubjectID: f.bob, Scope: "prod:/db/PG_URL", Actions: []string{"read"}},
			{ID: uuid.NewV7(), ProjectName: "web-app", SubjectType: "user", SubjectID: f.dave, Scope: "*:/*", Actions: []string{"list"}},
		},
	}
	for _, m := range members {
		v.memberByID[m.ID] = m
	}
	for _, g := range groups {
		v.groupByID[g.ID] = g
	}
	f.v = v
	return f
}

func roleIDs(gs []Grant) []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.Role.ID
	}
	return out
}

func TestUserGrants(t *testing.T) {
	f := newFixture()
	cases := []struct {
		user uuid.UUID
		want []string
	}{
		{f.alice, []string{RoleInstanceAdmin, RoleOrgAdmin}},
		{f.bob, []string{RoleMember, f.role.String()}},
		{f.carol, []string{RoleAuditor}},
		{f.dave, []string{RoleMember}},
	}
	for _, c := range cases {
		got := roleIDs(f.v.userGrants(c.user))
		if len(got) != len(c.want) {
			t.Errorf("%s: roles %v, want %v", f.v.memberByID[c.user].Username, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: roles %v, want %v", f.v.memberByID[c.user].Username, got, c.want)
				break
			}
		}
	}
	for _, g := range f.v.userGrants(f.bob) {
		if g.Role.ID == f.role.String() && (g.Via == nil || g.Via.Name != "backend" || g.BindingID == "") {
			t.Errorf("bob's custom role should come from backend with a binding id: %+v", g)
		}
		if g.Role.ID == RoleMember && g.BindingID != "" {
			t.Errorf("the implied member role has a binding id")
		}
	}
}

func TestUserSettings(t *testing.T) {
	f := newFixture()
	bob := f.v.userSettings(f.bob)
	if !bob.Can("secrets.projects", policy.View) || bob.Can("secrets.projects", policy.Edit) {
		t.Error("bob should view, not edit, projects")
	}
	if !bob.Can("kms.signing_keys", policy.Edit) || bob.Can("members.users", policy.View) {
		t.Error("bob's settings do not follow his group's role")
	}
	carol := f.v.userSettings(f.carol)
	if !carol.Can("audit.logs", policy.View) || carol.Can("audit.logs", policy.Edit) {
		t.Error("carol should view audit logs through her group")
	}
	alice := f.v.userSettings(f.alice)
	if !alice.Can("instance.backup", policy.Edit) || !alice.Can("members.policies", policy.Edit) {
		t.Error("alice should edit instance and organization settings")
	}
	if f.v.userSettings(f.dave).Can("secrets.projects", policy.View) {
		t.Error("dave has no settings permission")
	}
}

func TestUserPolicies(t *testing.T) {
	f := newFixture()
	ps := f.v.userPolicies(f.bob)
	if len(ps) != 2 {
		t.Fatalf("bob has %d policies, want 2", len(ps))
	}
	via := map[string]string{}
	for _, p := range ps {
		name := ""
		if p.Via != nil {
			name = p.Via.Name
		}
		via[p.Project.Name] = name
	}
	if via["payment-api"] != "backend" || via["shared"] != "" {
		t.Errorf("policy sources = %v", via)
	}
	if n := len(f.v.userPolicies(f.carol)); n != 0 {
		t.Errorf("carol has %d policies, want 0", n)
	}
	if s := f.v.groupSummary(f.v.groupByID[f.backend]); s.MemberCount != 1 || s.RoleCount != 1 || s.PolicyCount != 1 {
		t.Errorf("backend summary = %+v", s)
	}
}

func TestCustomRoleUserCount(t *testing.T) {
	f := newFixture()
	r := f.v.customRole(f.v.roleByID[f.role])
	if r.UserCount != 1 || len(r.Grantees) != 1 || r.Grantees[0].Subject.Name != "backend" {
		t.Errorf("custom role = %+v", r)
	}
	if r.Permissions.Items["kms.signing_keys"] != "edit" {
		t.Errorf("permissions = %+v", r.Permissions)
	}
}

func TestParseRoles(t *testing.T) {
	f := newFixture()
	got, fields := f.v.parseRoles([]string{"member", "org_admin", f.role.String(), "instance_admin", uuid.NewV7().String()}, "body.roles")
	if len(got) != 2 || got[0].builtin != "org_admin" || got[1].custom != f.role {
		t.Errorf("roles = %+v", got)
	}
	if len(fields) != 2 || fields[0].Location != "body.roles[3]" || fields[1].Location != "body.roles[4]" {
		t.Errorf("field errors = %+v", fields)
	}
}

func TestRoleBodyValidate(t *testing.T) {
	ok := RoleBody{Name: " 发版负责人 ", Permissions: RolePermissions{
		Groups: map[string]string{"kms": "edit", "sync": "none"},
		Items:  map[string]string{"secrets.projects": "view", "audit.logs": ""},
	}}
	name, raw, err := ok.validate()
	if err != nil {
		t.Fatal(err)
	}
	if name != "发版负责人" {
		t.Errorf("name = %q", name)
	}
	var stored policy.RolePermissions
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Groups["kms"] != "edit" || len(stored.Groups) != 1 || stored.Items["secrets.projects"] != "view" || len(stored.Items) != 1 {
		t.Errorf("stored = %+v", stored)
	}

	bad := RoleBody{Name: "x", Permissions: RolePermissions{
		Groups: map[string]string{"instance": "edit", "kms": "admin"},
		Items:  map[string]string{"instance.backup": "view", "secrets.nope": "view", "projects": "view"},
	}}
	_, _, err = bad.validate()
	var p *apierr.Problem
	if !errors.As(err, &p) || len(p.Errors) != 5 {
		t.Fatalf("want 5 field errors, got %v", err)
	}
	if _, _, err := (RoleBody{Name: "  "}).validate(); err == nil {
		t.Error("a blank name was accepted")
	}
}

func TestMachineSubjects(t *testing.T) {
	f := newFixture()
	jenkins, rule := uuid.NewV7(), uuid.NewV7()
	f.v.machineByID = map[uuid.UUID]gen.ListOrgMachineSubjectsRow{
		jenkins: {ID: jenkins, Kind: "approle", Name: "jenkins-deploy"},
		rule:    {ID: rule, Kind: "oidc", Name: "gha-payment-api"},
	}
	f.v.policies = append(f.v.policies,
		gen.ListOrgPathPoliciesRow{ID: uuid.NewV7(), ProjectName: "payment-api", SubjectType: "machine", SubjectID: jenkins, Scope: "prod:/*", Actions: []string{"list", "read"}},
		// A user id that happens to equal a machine's must not pick up the machine's policy.
		gen.ListOrgPathPoliciesRow{ID: uuid.NewV7(), ProjectName: "payment-api", SubjectType: "machine", SubjectID: f.bob, Scope: "prod:/*", Actions: []string{"read"}},
	)
	id, name, ok := f.v.resolveSubject("machine", rule.String())
	if !ok || id != rule || name != "gha-payment-api" {
		t.Fatalf("resolveSubject(machine) = %v %q %v", id, name, ok)
	}
	if _, _, ok := f.v.resolveSubject("machine", f.bob.String()); ok {
		t.Fatal("a user resolved as a machine identity")
	}
	if _, _, ok := f.v.resolveSubject("user", jenkins.String()); ok {
		t.Fatal("a machine identity resolved as a user")
	}
	p := f.v.policy(f.v.policies[len(f.v.policies)-2])
	if p.Subject.Type != "machine" || p.Subject.Name != "jenkins-deploy" || p.Subject.Kind != "approle" {
		t.Fatalf("subject = %+v", p.Subject)
	}
	if n := len(f.v.userPolicies(f.bob)); n != 2 {
		t.Fatalf("bob has %d policies, want 2", n)
	}
}
