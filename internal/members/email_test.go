package members

import (
	"net/http"
	"testing"
)

func TestCheckMemberEmail(t *testing.T) {
	local := MemberSummary{HasPassword: true, Email: "dave@example.com"}
	viaIdP := MemberSummary{Identities: []Ref{{ID: "idp", Name: "GitHub"}}, Email: "erin@example.com"}
	unclaimed := MemberSummary{Email: "fay@example.com"}

	for _, c := range []struct {
		name  string
		cur   MemberSummary
		email string
	}{
		{"local, new email", local, "dave@new.example"},
		{"local, no email", local, ""},
		{"provider user, new email", viaIdP, "erin@new.example"},
		{"provider user, no email", viaIdP, ""},
		{"not logged in yet, new email", unclaimed, "fay@new.example"},
	} {
		if err := checkMemberEmail(c.cur, c.email); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	for _, c := range []struct {
		name, email, code string
		cur               MemberSummary
	}{
		{"not an email", "dave", "invalid_email", local},
		{"whitespace inside", "dave @example.com", "invalid_email", local},
		{"not logged in yet, no email", "", CodeEmailRequired, unclaimed},
	} {
		p := problemOf(t, checkMemberEmail(c.cur, c.email))
		if p.Status != http.StatusUnprocessableEntity || len(p.Errors) != 1 || p.Errors[0].Location != "body.email" || p.Errors[0].Code != c.code {
			t.Errorf("%s: %d %+v, want 422 with %s on body.email", c.name, p.Status, p.Errors, c.code)
		}
	}
}
