package server

// Creating organizations (identity#org). The test needs
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"net/http"
	"testing"
)

func TestIntegrationCreateOrg(t *testing.T) {
	t.Parallel()
	srv, _, alice, acme := certsSetup(t)
	alice.must("POST", acme+"/members", map[string]any{"username": "bob", "password": certsPW}, nil)
	bob := newClient(t, srv)
	bob.login("bob", certsPW)

	// Only instance administrators create organizations.
	bob.expect(http.StatusForbidden, "forbidden", "POST", "/orgs", map[string]string{"name": "Bobs"})
	newClient(t, srv).expect(http.StatusUnauthorized, "unauthenticated", "POST", "/orgs", map[string]string{"name": "Nobodys"})
	alice.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/orgs", map[string]string{"name": "  "})
	if c := alice.fieldCode("body.name"); c != "required" {
		t.Fatalf("blank name: %q", c)
	}

	type org struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	var made org
	alice.must("POST", "/orgs", map[string]string{"name": " Harbor Labs "}, &made)
	if made.Name != "Harbor Labs" || made.Slug == "" {
		t.Fatalf("created %+v", made)
	}
	var me struct {
		Orgs []org `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &me)
	if len(me.Orgs) != 2 || me.Orgs[0].Name != "Acme" || me.Orgs[1] != made {
		t.Fatalf("alice's organizations = %+v", me.Orgs)
	}

	// The creator administers it; it starts empty and closed to everyone else.
	harbor := "/orgs/" + made.Slug
	var access struct {
		Permissions map[string]string `json:"permissions"`
	}
	alice.must("GET", harbor, nil, &access)
	if access.Permissions["members.users"] != "edit" || access.Permissions["secrets.projects"] != "edit" {
		t.Fatalf("permissions = %v", access.Permissions)
	}
	var list struct {
		Projects []struct {
			Name string `json:"name"`
		} `json:"projects"`
	}
	alice.must("GET", harbor+"/projects", nil, &list)
	if len(list.Projects) != 0 {
		t.Fatalf("projects of a new organization = %+v", list.Projects)
	}
	// Its keys work: the same project name is free here, and a project stores secrets.
	alice.must("POST", harbor+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "dev", "color": "celadon"}}}, nil)
	alice.must("GET", harbor+"/projects/web", nil, nil)
	bob.expect(http.StatusForbidden, "forbidden", "GET", harbor, nil)

	for _, log := range []string{"/instance/audit", harbor + "/audit"} {
		if ev := auditEvents(alice, log, "org.create"); len(ev) != 1 || ev[0].Resource != "Harbor Labs" || ev[0].Actor != "alice" {
			t.Fatalf("%s: %+v", log, ev)
		}
	}
}
