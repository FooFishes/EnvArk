package server

// Rolling back to a reference (access-control, secrets). The test needs
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// A rollback that brings back a reference needs the read permission on its
// source, as writing the reference does.
func TestIntegrationRollbackReferenceNeedsSourceRead(t *testing.T) {
	t.Parallel()
	srv, _, alice, o := certsSetup(t)
	alice.must("POST", o+"/projects", map[string]any{"name": "shared", "environments": []map[string]string{{"name": "prod", "color": "celadon"}}}, nil)
	alice.must("POST", o+"/projects/shared/environments/prod/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "SRC", "value_type": "text", "value": "s3cret"},
	}}, nil)
	dev := o + "/projects/web/environments/dev"
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "REF", "value_type": "text", "value": "${shared.prod.SRC}"},
	}}, nil)
	var view envView
	alice.must("GET", dev, nil, &view)
	refID, _ := view.secret("REF")
	time.Sleep(10 * time.Millisecond)
	before := time.Now()
	time.Sleep(10 * time.Millisecond)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": refID, "expected_version": 1, "value_type": "text", "value": "plain"},
	}}, nil)

	// bob may roll back web/dev but cannot read the source in shared/prod.
	var bob struct {
		ID string `json:"id"`
	}
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": certsPW}, &bob)
	alice.must("POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": bob.ID, "project": "web", "scope": "dev:/*", "actions": []string{"list", "read", "write", "rollback"},
	}, nil)
	bobc := newClient(t, srv)
	bobc.login("bob", certsPW)
	org := strings.TrimPrefix(o, "/orgs/")

	bobc.expect(http.StatusConflict, "ref_not_readable", "POST", o+"/secrets/"+refID+"/rollback", map[string]any{"version": 1, "expected_version": 2})
	bobc.expect(http.StatusConflict, "ref_not_readable", "POST", dev+"/rollback", map[string]string{"at": before.Format(time.RFC3339Nano)})
	if got := alice.reveal(org, refID); got != "plain" {
		t.Fatalf("REF after the refused rollbacks = %q", got)
	}

	// With the read permission on the source, the rollback goes through.
	alice.must("POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": bob.ID, "project": "shared", "scope": "prod:/*", "actions": []string{"read"},
	}, nil)
	bobc.must("POST", o+"/secrets/"+refID+"/rollback", map[string]any{"version": 1, "expected_version": 2}, nil)
	if got := bobc.reveal(org, refID); got != "s3cret" {
		t.Fatalf("REF after the rollback = %q", got)
	}
}
