package server

// One-time share links (identity#share-link). The test needs
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"net/http"
	"testing"
)

func TestIntegrationShareLinks(t *testing.T) {
	t.Parallel()
	srv, _, alice, o := certsSetup(t)
	dev := o + "/projects/web/environments/dev"
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "API_TOKEN", "value_type": "text", "value": "s3cret"},
		{"op": "create", "folder": "/", "key": "OTHER", "value_type": "text", "value": "x"},
	}}, nil)
	var view envView
	alice.must("GET", dev, nil, &view)
	id, _ := view.secret("API_TOKEN")
	otherID, _ := view.secret("OTHER")

	type link struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	var l link
	alice.must("POST", o+"/secrets/"+id+"/share", nil, &l)
	if l.Token == "" || l.ExpiresAt == "" {
		t.Fatalf("share = %+v", l)
	}
	// The value changes after the link was made: the link shows the value that was shared.
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": id, "expected_version": 1, "value_type": "text", "value": "newer"},
	}}, nil)

	// Whoever has the link opens it without logging in, once.
	stranger := newClient(t, srv)
	var opened struct {
		Key      string  `json:"key"`
		Value    *string `json:"value"`
		SharedBy string  `json:"shared_by"`
	}
	stranger.must("POST", "/shares/"+l.Token, nil, &opened)
	if opened.Key != "API_TOKEN" || opened.Value == nil || *opened.Value != "s3cret" || opened.SharedBy != "alice" {
		t.Fatalf("opened = %+v", opened)
	}
	stranger.expect(http.StatusNotFound, "not_found", "POST", "/shares/"+l.Token, nil)
	stranger.expect(http.StatusNotFound, "not_found", "POST", "/shares/not-a-token", nil)

	// A reference shows its source's value as it was when the link was made.
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "SRC", "value_type": "text", "value": "source v1"},
	}}, nil)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "REF", "value_type": "text", "value": "${web.dev.SRC}"},
	}}, nil)
	alice.must("GET", dev, nil, &view)
	srcID, _ := view.secret("SRC")
	refID, _ := view.secret("REF")
	alice.must("POST", o+"/secrets/"+refID+"/share", nil, &l)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": srcID, "expected_version": 1, "value_type": "text", "value": "source v2"},
	}}, nil)
	stranger.must("POST", "/shares/"+l.Token, nil, &opened)
	if opened.Key != "REF" || opened.Value == nil || *opened.Value != "source v1" {
		t.Fatalf("opened reference = %+v", opened)
	}

	// A key deleted after sharing takes its link with it.
	alice.must("POST", o+"/secrets/"+otherID+"/share", nil, &l)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "delete", "secret_id": otherID, "expected_version": 1},
	}}, nil)
	stranger.expect(http.StatusNotFound, "not_found", "POST", "/shares/"+l.Token, nil)

	// Sharing needs the read action: a member who may only list the key cannot share it.
	var bob struct {
		ID string `json:"id"`
	}
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": certsPW}, &bob)
	alice.must("POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": bob.ID, "project": "web", "scope": "dev:/*", "actions": []string{"list"},
	}, nil)
	bobc := newClient(t, srv)
	bobc.login("bob", certsPW)
	bobc.expect(http.StatusForbidden, "forbidden", "POST", o+"/secrets/"+id+"/share", nil)

	if ev := auditEvents(alice, o+"/audit", "secret.share"); len(ev) != 3 || ev[0].Actor != "alice" {
		t.Fatalf("share events = %+v", ev)
	}
	if ev := auditEvents(alice, o+"/audit", "secret.share_open"); len(ev) != 2 || ev[0].Detail["shared_by"] != "alice" {
		t.Fatalf("open events = %+v", ev)
	}
}
