package members

import (
	"slices"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

func TestMemberLogins(t *testing.T) {
	f := newFixture()
	f.v.logins = map[uuid.UUID]gen.ListOrgMemberLoginsRow{
		f.alice: {ID: f.alice, HasPassword: true, PasskeyCount: 2},
		f.bob:   {ID: f.bob},
		f.carol: {ID: f.carol},
		f.dave:  {ID: f.dave, PasskeyCount: 1},
	}
	github := Ref{ID: uuid.NewV7().String(), Name: "GitHub"}
	f.v.identities = map[uuid.UUID][]Ref{f.alice: {github}, f.bob: {github}}
	got := func(id uuid.UUID) MemberSummary { return f.v.memberSummary(f.v.memberByID[id]) }

	if a := got(f.alice); !a.HasPassword || !slices.Equal(a.Identities, []Ref{github}) || !slices.Contains(a.MFA, "passkey") || a.unclaimed() {
		t.Errorf("alice = %+v, want a password next to GitHub, and a passkey", a)
	}
	if b := got(f.bob); b.HasPassword || !slices.Equal(b.Identities, []Ref{github}) || b.unclaimed() {
		t.Errorf("bob = %+v, want GitHub alone", b)
	}
	if c := got(f.carol); c.Identities == nil || !c.unclaimed() {
		t.Errorf("carol = %+v, want no login method yet", c)
	}
	if d := got(f.dave); d.unclaimed() {
		t.Errorf("dave = %+v, want claimed by the passkey", d)
	}
}
