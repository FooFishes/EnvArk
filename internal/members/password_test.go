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
