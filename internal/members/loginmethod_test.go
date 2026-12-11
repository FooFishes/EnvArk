package members

import (
	"errors"
	"net/http"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// problemOf returns the problem err carries, failing the test without one.
func problemOf(t *testing.T, err error) *apierr.Problem {
	t.Helper()
	var p *apierr.Problem
	if !errors.As(err, &p) {
		t.Fatalf("err = %v, want a problem", err)
	}
	return p
}

func TestGuardTarget(t *testing.T) {
	f := newFixture()
	alice, bob := f.v.memberByID[f.alice], f.v.memberByID[f.bob]
	instanceAdmin := &auth.Principal{UserID: f.alice, IsInstanceAdmin: true}
	orgAdmin := &auth.Principal{UserID: f.carol}

	if p := problemOf(t, guardTarget(instanceAdmin, alice, "self")); p.Status != http.StatusConflict || p.Code != CodeSelf {
		t.Errorf("own account = %d %s, want 409 %s", p.Status, p.Code, CodeSelf)
	}
	if p := problemOf(t, guardTarget(orgAdmin, alice, "self")); p.Status != http.StatusForbidden {
		t.Errorf("an organization administrator changing an instance administrator = %d, want 403", p.Status)
	}
	if err := guardTarget(&auth.Principal{UserID: uuid.NewV7(), IsInstanceAdmin: true}, alice, "self"); err != nil {
		t.Errorf("another instance administrator changing an instance administrator: %v", err)
	}
	if err := guardTarget(orgAdmin, bob, "self"); err != nil {
		t.Errorf("an organization administrator changing a member: %v", err)
	}
}

func TestGuardAdminLogin(t *testing.T) {
	f := newFixture()
	// dave holds organization administrator through the group "admins".
	admins, admin := uuid.NewV7(), policy.RoleOrgAdmin
	f.v.userGroups[f.dave] = []uuid.UUID{admins}
	f.v.bindings = append(f.v.bindings, gen.RoleBinding{ID: uuid.NewV7(), BuiltinRole: &admin, SubjectType: "group", SubjectID: admins})
	alice, carol, dave := f.v.memberByID[f.alice], f.v.memberByID[f.carol], f.v.memberByID[f.dave]
	// bob edits users through his custom role only.
	custom := &auth.Principal{UserID: f.bob}

	if p := problemOf(t, guardAdminLogin(f.v, custom, alice)); p.Status != http.StatusForbidden || p.Code != apierr.CodeForbidden {
		t.Errorf("a custom role changing an organization administrator = %d %s, want 403 forbidden", p.Status, p.Code)
	}
	if p := problemOf(t, guardAdminLogin(f.v, custom, dave)); p.Status != http.StatusForbidden {
		t.Errorf("a custom role changing an administrator through a group = %d, want 403", p.Status)
	}
	if err := guardAdminLogin(f.v, custom, carol); err != nil {
		t.Errorf("a custom role changing an auditor: %v", err)
	}
	if err := guardAdminLogin(f.v, &auth.Principal{UserID: f.dave}, alice); err != nil {
		t.Errorf("an administrator through a group changing an administrator: %v", err)
	}
	if err := guardAdminLogin(f.v, &auth.Principal{UserID: f.alice, IsInstanceAdmin: true}, dave); err != nil {
		t.Errorf("an administrator changing an administrator through a group: %v", err)
	}
	// Instance administration is not organization administration.
	if p := problemOf(t, guardAdminLogin(f.v, &auth.Principal{UserID: f.carol, IsInstanceAdmin: true}, alice)); p.Status != http.StatusForbidden {
		t.Errorf("an instance administrator without organization administrator = %d, want 403", p.Status)
	}
}

func TestCheckLoginChange(t *testing.T) {
	github := gen.IdentityProvider{ID: uuid.NewV7(), Name: "GitHub"}
	authentik := gen.IdentityProvider{ID: uuid.NewV7(), Name: "Authentik"}
	local := MemberSummary{LoginMethod: LoginLocal, Email: "grace@example.com"}
	viaGitHub := MemberSummary{LoginMethod: LoginSSO, IdP: &Ref{ID: github.ID.String(), Name: "GitHub"}, Email: "grace@example.com"}
	stranded := MemberSummary{LoginMethod: LoginNone, Email: "grace@example.com"}
	noEmail := MemberSummary{LoginMethod: LoginLocal}
	toLocal := func(pw string) LoginMethodBody { return LoginMethodBody{LoginMethod: LoginLocal, Password: pw} }
	toSSO := LoginMethodBody{LoginMethod: LoginSSO, IdP: authentik.ID.String()}

	cases := []struct {
		name   string
		body   LoginMethodBody
		cur    MemberSummary
		idp    *gen.IdentityProvider
		status int
		code   string
		field  string
	}{
		{name: "provider to local with a new password", body: toLocal("0123456789"), cur: viaGitHub},
		{name: "a password counts characters", body: toLocal("密码密码密码密码密码"), cur: viaGitHub},
		{name: "a stranded user gets a local account", body: toLocal("0123456789"), cur: stranded},
		{name: "local needs ten characters", body: toLocal("short"), cur: viaGitHub, status: 422, code: "password_too_short", field: "body.password"},
		{name: "local to local is no change", body: toLocal("0123456789"), cur: local, status: 409, code: CodeLoginUnchanged},
		{name: "local to a provider", body: toSSO, cur: local, idp: &authentik},
		{name: "one provider to another", body: toSSO, cur: viaGitHub, idp: &authentik},
		{name: "a stranded user gets a provider", body: toSSO, cur: stranded, idp: &authentik},
		{name: "the same provider is no change", body: LoginMethodBody{LoginMethod: LoginSSO, IdP: github.ID.String()}, cur: viaGitHub, idp: &github, status: 409, code: CodeLoginUnchanged},
		{name: "a provider takes no password", body: LoginMethodBody{LoginMethod: LoginSSO, IdP: authentik.ID.String(), Password: "0123456789"}, cur: local, idp: &authentik, status: 422, code: "password_not_allowed", field: "body.password"},
		{name: "an unknown provider", body: LoginMethodBody{LoginMethod: LoginSSO, IdP: "nope"}, cur: local, status: 422, code: "idp_not_found", field: "body.idp"},
		{name: "a provider needs the user's email", body: toSSO, cur: noEmail, idp: &authentik, status: 409, code: CodeEmailRequired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkLoginChange(c.body, c.cur, c.idp)
			if c.status == 0 {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			p := problemOf(t, err)
			if p.Status != c.status {
				t.Fatalf("status = %d, want %d", p.Status, c.status)
			}
			if c.field == "" {
				if p.Code != c.code {
					t.Fatalf("code = %s, want %s", p.Code, c.code)
				}
				return
			}
			if len(p.Errors) != 1 || p.Errors[0].Location != c.field || p.Errors[0].Code != c.code {
				t.Fatalf("errors = %+v, want %s at %s", p.Errors, c.code, c.field)
			}
		})
	}
}

func TestLoginChangeDetail(t *testing.T) {
	authentik := gen.IdentityProvider{ID: uuid.NewV7(), Name: "Authentik"}
	viaGitHub := MemberSummary{LoginMethod: LoginSSO, IdP: &Ref{ID: uuid.NewV7().String(), Name: "GitHub"}}

	got := loginChangeDetail(viaGitHub, &authentik)
	want := map[string]any{"from_method": LoginSSO, "from_idp": "GitHub", "to_method": LoginSSO, "to_idp": "Authentik"}
	if len(got) != len(want) {
		t.Fatalf("detail = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("detail[%s] = %v, want %v", k, got[k], v)
		}
	}

	got = loginChangeDetail(MemberSummary{LoginMethod: LoginNone}, nil)
	if len(got) != 2 || got["from_method"] != LoginNone || got["to_method"] != LoginLocal {
		t.Errorf("detail = %v, want none → local", got)
	}
}
