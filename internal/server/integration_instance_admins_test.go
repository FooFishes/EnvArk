package server

// Instance administrators (access-control#roles). The test needs
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"net/http"
	"testing"
)

func TestIntegrationInstanceAdmins(t *testing.T) {
	t.Parallel()
	srv, _, alice, o := certsSetup(t)
	type admins struct {
		Admins []struct {
			Username string `json:"username"`
			You      bool   `json:"you"`
		} `json:"admins"`
	}
	var list admins
	alice.must("GET", "/instance/admins", nil, &list)
	if len(list.Admins) != 1 || list.Admins[0].Username != "alice" || !list.Admins[0].You {
		t.Fatalf("admins = %+v", list)
	}
	// The only instance administrator stays.
	alice.expect(http.StatusConflict, "last_instance_admin", "DELETE", "/instance/admins/alice", nil)

	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": certsPW}, nil)
	bob := newClient(t, srv)
	bob.login("bob", certsPW)
	bob.expect(http.StatusForbidden, "forbidden", "GET", "/instance/admins", nil)
	bob.expect(http.StatusForbidden, "forbidden", "POST", "/instance/admins", map[string]string{"username": "bob"})

	alice.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/instance/admins", map[string]string{"username": "nobody"})
	alice.must("POST", "/instance/admins", map[string]string{"username": "BOB"}, nil)
	bob.must("GET", "/instance/admins", nil, &list)
	if len(list.Admins) != 2 {
		t.Fatalf("admins after grant = %+v", list)
	}

	// Bob takes it away from alice; then bob is the last one.
	bob.must("DELETE", "/instance/admins/alice", nil, nil)
	alice.expect(http.StatusForbidden, "forbidden", "GET", "/instance/admins", nil)
	bob.expect(http.StatusConflict, "last_instance_admin", "DELETE", "/instance/admins/bob", nil)

	if ev := auditEvents(bob, "/instance/audit", "instance.admin_grant"); len(ev) != 1 || ev[0].Resource != "bob" || ev[0].Actor != "alice" {
		t.Fatalf("grant events = %+v", ev)
	}
	if ev := auditEvents(bob, "/instance/audit", "instance.admin_revoke"); len(ev) != 1 || ev[0].Resource != "alice" {
		t.Fatalf("revoke events = %+v", ev)
	}
}
