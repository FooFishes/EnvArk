package members

import (
	"slices"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

func TestMemberLoginMethod(t *testing.T) {
	f := newFixture()
	idp := uuid.NewV7()
	name := "GitHub"
	f.v.logins = map[uuid.UUID]gen.ListOrgMemberLoginsRow{
		f.alice: {ID: f.alice, HasPassword: true, PasskeyCount: 2},
		f.bob:   {ID: f.bob, IdpID: &idp, IdpName: &name},
		f.carol: {ID: f.carol},
	}
	got := func(id uuid.UUID) MemberSummary { return f.v.memberSummary(f.v.memberByID[id]) }

	if a := got(f.alice); a.LoginMethod != LoginLocal || a.IdP != nil || !slices.Contains(a.MFA, "passkey") {
		t.Errorf("alice = %s %v %v, want local with a passkey", a.LoginMethod, a.IdP, a.MFA)
	}
	if b := got(f.bob); b.LoginMethod != LoginSSO || b.IdP == nil || b.IdP.Name != "GitHub" || len(b.MFA) != 0 {
		t.Errorf("bob = %s %v %v, want sso through GitHub", b.LoginMethod, b.IdP, b.MFA)
	}
	// carol's provider was removed and she has no password.
	if c := got(f.carol); c.LoginMethod != LoginNone {
		t.Errorf("carol = %s, want none", c.LoginMethod)
	}
}
