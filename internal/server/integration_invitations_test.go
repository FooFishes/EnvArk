package server

// Inviting existing users to another organization, and what that leaves the
// administrators of an account several organizations share (identity#org).
// The test needs ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"net/http"
	"testing"
)

type invitationRow struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	OrgName  string `json:"org_name"`
	Roles    []struct {
		ID string `json:"id"`
	} `json:"roles"`
	Groups []struct {
		Name string `json:"name"`
	} `json:"groups"`
	InvitedBy string `json:"invited_by"`
}

func (c *client) invitations(path string) []invitationRow {
	c.t.Helper()
	var out struct {
		Invitations []invitationRow `json:"invitations"`
	}
	c.must("GET", path, nil, &out)
	return out.Invitations
}

func TestIntegrationInvitations(t *testing.T) {
	t.Parallel()
	srv, d, alice, acme := certsSetup(t)
	bob := certsMember(t, srv, alice, acme, "bob", "bob@example.com")
	carol := certsMember(t, srv, alice, acme, "carol", "", "org_admin")
	var made struct {
		Slug string `json:"slug"`
	}
	alice.must("POST", "/orgs", map[string]string{"name": "Harbor Labs"}, &made)
	harbor := "/orgs/" + made.Slug
	var group struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	alice.must("POST", harbor+"/groups", map[string]any{"name": "Backend"}, &group)
	// dave administers Harbor Labs only, and is no instance administrator.
	dave := certsMember(t, srv, alice, harbor, "dave", "", "org_admin")

	invite := func(user string, more map[string]any) map[string]any {
		body := map[string]any{"username": user}
		for k, v := range more {
			body[k] = v
		}
		return body
	}
	bob.expect(http.StatusForbidden, "forbidden", "POST", acme+"/invitations", invite("dave", nil))
	carol.expect(http.StatusForbidden, "forbidden", "POST", harbor+"/invitations", invite("bob", nil))
	for _, tc := range []struct{ user, code string }{{"nobody", "user_not_found"}, {"DAVE", "already_member"}} {
		dave.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", harbor+"/invitations", invite(tc.user, nil))
		if c := dave.fieldCode("body.username"); c != tc.code {
			t.Fatalf("inviting %s: %q", tc.user, c)
		}
	}

	// An invitation alone opens nothing, and there is one at a time.
	dave.must("POST", harbor+"/invitations", invite("Bob", map[string]any{"roles": []string{"auditor"}, "groups": []string{group.Group.ID}}), nil)
	dave.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", harbor+"/invitations", invite("bob", nil))
	if c := dave.fieldCode("body.username"); c != "already_invited" {
		t.Fatalf("inviting twice: %q", c)
	}
	bob.expect(http.StatusForbidden, "forbidden", "GET", harbor, nil)
	open := dave.invitations(harbor + "/invitations")
	if len(open) != 1 || open[0].Username != "bob" || open[0].InvitedBy != "dave" {
		t.Fatalf("open invitations = %+v", open)
	}

	// Withdrawn, it can no longer be accepted; nor can someone else's.
	dave.must("DELETE", harbor+"/invitations/"+open[0].ID, nil, nil)
	bob.expect(http.StatusNotFound, "not_found", "POST", "/me/invitations/"+open[0].ID+"/accept", nil)
	dave.must("POST", harbor+"/invitations", invite("bob", nil), nil)
	mine := bob.invitations("/me/invitations")
	carol.expect(http.StatusNotFound, "not_found", "POST", "/me/invitations/"+mine[0].ID+"/accept", nil)
	bob.must("POST", "/me/invitations/"+mine[0].ID+"/decline", nil, nil)
	if left := bob.invitations("/me/invitations"); len(left) != 0 {
		t.Fatalf("after declining = %+v", left)
	}

	// An expired one is gone for the user and gives way to a new one.
	dave.must("POST", harbor+"/invitations", invite("bob", nil), nil)
	expired := bob.invitations("/me/invitations")[0].ID
	if _, err := d.DB.Pool.Exec(t.Context(), "update org_invitations set expires_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	bob.expect(http.StatusNotFound, "not_found", "POST", "/me/invitations/"+expired+"/accept", nil)
	dave.must("POST", harbor+"/invitations", invite("bob", map[string]any{"roles": []string{"auditor"}, "groups": []string{group.Group.ID}}), nil)

	// Until bob joins a second organization, carol manages the account.
	carol.must("PUT", acme+"/members/bob/email", map[string]string{"email": "bob@acme.example"}, nil)

	mine = bob.invitations("/me/invitations")
	if len(mine) != 1 || mine[0].OrgName != "Harbor Labs" || mine[0].Roles[0].ID != "auditor" || mine[0].Groups[0].Name != "Backend" {
		t.Fatalf("bob's invitations = %+v", mine)
	}
	var joined struct {
		Slug string `json:"slug"`
	}
	bob.must("POST", "/me/invitations/"+mine[0].ID+"/accept", nil, &joined)
	if joined.Slug != made.Slug {
		t.Fatalf("joined %+v", joined)
	}
	var access struct {
		Permissions map[string]string `json:"permissions"`
	}
	bob.must("GET", harbor, nil, &access)
	if access.Permissions["audit.logs"] != "view" {
		t.Fatalf("bob in Harbor Labs = %v", access.Permissions)
	}
	var detail struct {
		Member struct {
			Shared bool `json:"shared"`
		} `json:"member"`
		Groups []struct {
			Name string `json:"name"`
		} `json:"groups"`
	}
	dave.must("GET", harbor+"/members/bob", nil, &detail)
	if !detail.Member.Shared || len(detail.Groups) != 1 {
		t.Fatalf("bob = %+v", detail)
	}
	for action, n := range map[string]int{"member.invite": 4, "member.invite_withdraw": 1, "member.invite_decline": 1, "member.join": 1} {
		if ev := auditEvents(dave, harbor+"/audit", action); len(ev) != n || ev[0].Resource != "bob" {
			t.Fatalf("%s: %+v", action, ev)
		}
	}

	// Neither organization's administrator can take the shared account over.
	local := map[string]string{"login_method": "local", "password": "another long password"}
	for c, o := range map[*client]string{carol: acme, dave: harbor} {
		c.expect(http.StatusConflict, "account_shared", "PUT", o+"/members/bob/email", map[string]string{"email": "evil@example.com"})
		c.expect(http.StatusConflict, "account_shared", "PUT", o+"/members/bob/login-method", local)
	}
	// An instance administrator still can.
	alice.must("PUT", acme+"/members/bob/email", map[string]string{"email": "bob@example.com"}, nil)

	// Disabling bars bob from that organization alone, with the session kept,
	// and does not hand the account to the other administrator.
	dave.must("POST", harbor+"/members/bob/disable", nil, nil)
	bob.expect(http.StatusForbidden, "forbidden", "GET", harbor, nil)
	bob.must("GET", acme, nil, nil)
	var me struct {
		Orgs []struct {
			Name string `json:"name"`
		} `json:"orgs"`
	}
	bob.must("GET", "/me", nil, &me)
	if len(me.Orgs) != 1 || me.Orgs[0].Name != "Acme" {
		t.Fatalf("bob's organizations = %+v", me.Orgs)
	}
	if m := dave.member(harbor, "bob"); !m.Disabled {
		t.Fatalf("bob in Harbor Labs = %+v", m)
	}
	if m := carol.member(acme, "bob"); m.Disabled {
		t.Fatalf("bob in Acme = %+v", m)
	}
	carol.expect(http.StatusConflict, "account_shared", "PUT", acme+"/members/bob/login-method", local)
	dave.must("POST", harbor+"/members/bob/enable", nil, nil)
	bob.must("GET", harbor, nil, nil)
}
