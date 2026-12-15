package server

// End-to-end test of temporary grants (临时授权): path policies with an
// expiry, taken back at that time. It skips without ENVARK_TEST_DATABASE_URL
// and ENVARK_TEST_REDIS_URL.

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/members"
)

type grantView struct {
	ID        string     `json:"id"`
	Scope     string     `json:"scope"`
	ExpiresAt *time.Time `json:"expires_at"`
	SingleUse bool       `json:"single_use"`
	CreatedBy string     `json:"created_by"`
}

func (c *client) grants(o string, temporary bool) []grantView {
	c.t.Helper()
	var out struct {
		Policies []grantView `json:"policies"`
	}
	q := ""
	if temporary {
		q = "?temporary=true"
	}
	c.must("GET", o+"/policies"+q, nil, &out)
	return out.Policies
}

func TestIntegrationTemporaryGrants(t *testing.T) {
	srv, d := testServerDeps(t)
	admin := setupBackupAdmin(t, srv)
	c, o := admin.c, admin.o
	ctx := context.Background()

	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	prod := o + "/projects/web/environments/prod"
	c.must("POST", prod+"/folders", map[string]string{"parent": "/", "name": "db"}, nil)
	c.must("POST", prod+"/folders", map[string]string{"parent": "/", "name": "app"}, nil)
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/db", "key": "PASSWORD", "value_type": "text", "value": "s3cret"},
	}}, nil)
	var bob struct {
		ID string `json:"id"`
	}
	c.must("POST", o+"/members", map[string]any{"username": "bob", "password": backupPW}, &bob)
	bobc := newClient(t, srv)
	bobc.login("bob", backupPW)

	grant := map[string]any{"subject_type": "user", "subject_id": bob.ID, "project": "web", "scope": "prod:/db/*", "actions": []string{"list", "read"}}
	// An expiry in the past is refused.
	grant["expires_at"] = time.Now().Add(-time.Minute)
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.expires_at", "expiry_in_past", "POST", o+"/policies", grant)

	// A grant for an hour, next to a permanent one on another folder.
	grant["expires_at"] = time.Now().Add(time.Hour)
	var temp grantView
	c.must("POST", o+"/policies", grant, &temp)
	if temp.ExpiresAt == nil || temp.SingleUse || temp.CreatedBy == "" {
		t.Fatalf("temporary grant: %+v", temp)
	}
	c.must("POST", o+"/policies", map[string]any{"subject_type": "user", "subject_id": bob.ID, "project": "web", "scope": "prod:/app/*", "actions": []string{"list"}}, nil)
	if all, tmp := c.grants(o, false), c.grants(o, true); len(all) <= len(tmp) || len(tmp) != 1 || tmp[0].ID != temp.ID {
		t.Fatalf("grants: all %d, temporary %+v", len(all), tmp)
	}
	if got := bobc.envValue(prod, "PASSWORD"); got != "s3cret" {
		t.Fatalf("bob reads %q", got)
	}

	// Past its expiry the grant stops applying, and the sweep takes it back.
	if _, err := d.DB.Pool.Exec(ctx, "update path_policies set expires_at = now() - interval '1 second' where id = $1", temp.ID); err != nil {
		t.Fatal(err)
	}
	if status, _ := bobc.do("POST", prod+"/values", map[string]any{}, nil); status < 400 {
		var values struct {
			Values []struct {
				Key   string  `json:"key"`
				Value *string `json:"value"`
			} `json:"values"`
		}
		bobc.must("POST", prod+"/values", map[string]any{}, &values)
		for _, v := range values.Values {
			if v.Key == "PASSWORD" {
				t.Fatal("bob still sees PASSWORD after the grant expired")
			}
		}
	}
	if len(c.grants(o, true)) != 0 {
		t.Fatal("an expired grant is still listed")
	}
	if err := (&members.Expirer{DB: d.DB, Log: d.Log}).Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from path_policies where id = $1", temp.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("expired grant left: %d, %v", left, err)
	}
	ev := auditEvents(c, o+"/audit", "policy.expire")
	if len(ev) != 1 || ev[0].Actor != "system" || ev[0].Detail["subject"] != "bob" || ev[0].Detail["scope"] != "prod:/db/*" {
		t.Fatalf("expiry audit: %+v", ev)
	}

	// A member with 临时授权 alone sees only temporary grants and takes them back early.
	c.must("POST", o+"/policies", grant, &temp)
	var role struct {
		ID string `json:"id"`
	}
	c.must("POST", o+"/roles", map[string]any{"name": "值班", "permissions": map[string]any{"groups": map[string]string{}, "items": map[string]string{"members.jit": "edit"}}}, &role)
	c.must("POST", o+"/role-bindings", map[string]any{"role": role.ID, "subject_type": "user", "subject_id": bob.ID}, nil)
	if got := bobc.grants(o, false); len(got) != 1 || got[0].ID != temp.ID {
		t.Fatalf("临时授权 viewer sees %+v", got)
	}
	var permanent []grantView
	for _, g := range c.grants(o, false) {
		if g.ExpiresAt == nil {
			permanent = append(permanent, g)
		}
	}
	bobc.expect(http.StatusForbidden, "forbidden", "DELETE", o+"/policies/"+permanent[0].ID, nil)
	bobc.must("DELETE", o+"/policies/"+temp.ID, nil, nil)
	if len(c.grants(o, true)) != 0 {
		t.Fatal("grant taken back early is still listed")
	}
}
