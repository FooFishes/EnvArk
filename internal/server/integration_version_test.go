package server

// End-to-end test of the versions that keep a form from overwriting a
// change another user made while it was open.

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// at follows keys and list indexes through a decoded JSON value.
func at(v any, path ...any) any {
	for _, p := range path {
		switch p := p.(type) {
		case string:
			v = v.(map[string]any)[p]
		case int:
			v = v.([]any)[p]
		}
	}
	return v
}

func TestIntegrationStaleForms(t *testing.T) {
	t.Parallel()
	srv, _ := testServerDeps(t)
	a := setupBackupAdmin(t, srv)
	c, o := a.c, a.o

	type resource struct {
		name string
		// read is the version the form loads; save sends a change made
		// from version, numbered n so that each save changes something.
		read func() string
		save func(version string, n int) (method, path string, body map[string]any, savedVersion func(out any) string)
	}
	get := func(path string, keys ...any) func() string {
		return func() string {
			var out any
			c.must("GET", path, nil, &out)
			return at(out, keys...).(string)
		}
	}
	top := func(out any) string { return at(out, "version").(string) }

	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "dev", "color": "indigo"}}}, nil)
	var group, role, approle, target any
	c.must("POST", o+"/groups", map[string]any{"name": "backend"}, &group)
	c.must("POST", o+"/roles", map[string]any{"name": "reader", "permissions": map[string]any{"groups": map[string]string{"members": "view"}, "items": map[string]string{}}}, &role)
	c.must("POST", o+"/approles", map[string]any{"name": "deploy", "ip_allowlist": []string{"10.0.0.0/32"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 3}, &approle)
	dir := t.TempDir()
	c.must("POST", a.b+"/targets", map[string]any{"name": "local", "kind": "local", "path": dir}, &target)
	groupID, roleID := at(group, "group", "id").(string), at(role, "id").(string)
	approleID, targetID := at(approle, "approle", "id").(string), at(target, "id").(string)

	for _, r := range []resource{
		{"project", get(o+"/projects/web", "version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PATCH", o + "/projects/web", map[string]any{"description": fmt.Sprint("说明 ", n), "version": v}, top
		}},
		{"group", get(o+"/groups/"+groupID, "group", "version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PATCH", o + "/groups/" + groupID, map[string]any{"name": fmt.Sprint("backend-", n), "version": v}, func(out any) string { return at(out, "group", "version").(string) }
		}},
		{"role", get(o+"/roles/"+roleID, "version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PUT", o + "/roles/" + roleID, map[string]any{"name": fmt.Sprint("reader-", n), "permissions": map[string]any{"groups": map[string]string{"members": "view"}, "items": map[string]string{}}, "version": v}, top
		}},
		{"approle", get(o+"/approles/"+approleID, "approle", "version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PATCH", o + "/approles/" + approleID, map[string]any{"ip_allowlist": []string{fmt.Sprintf("10.0.0.%d/32", n)}, "version": v}, top
		}},
		{"org settings", get(o+"/settings", "version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PATCH", o + "/settings", map[string]any{"expiry_reminders": []int{n + 1}, "version": v}, top
		}},
		{"instance limits", get("/instance/limits", "version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PATCH", "/instance/limits", map[string]any{"expiry_reminders": []int{n + 1}, "version": v}, top
		}},
		{"backup retention", get(a.b, "retention_version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PUT", a.b + "/retention", map[string]any{"retention": 10 + n, "version": v}, top
		}},
		{"backup target", get(a.b, "targets", 0, "version"), func(v string, n int) (string, string, map[string]any, func(any) string) {
			return "PUT", a.b + "/targets/" + targetID, map[string]any{"name": fmt.Sprint("local-", n), "kind": "local", "path": dir, "version": v}, top
		}},
	} {
		t.Run(r.name, func(t *testing.T) {
			before := r.read()
			method, path, body, version := r.save(before, 1)
			var out any
			c.must(method, path, body, &out)
			saved := version(out)
			if saved == before {
				t.Fatal("saving a change kept the version")
			}
			if now := r.read(); now != saved {
				t.Fatalf("the save answered version %s, a read shows %s", saved, now)
			}
			// Someone saved meanwhile: the form loaded before is refused.
			method, path, body, _ = r.save(before, 2)
			c.expect(http.StatusConflict, "stale", method, path, body)
			// A change without a version overwrites.
			delete(body, "version")
			c.must(method, path, body, nil)
		})
	}
}
