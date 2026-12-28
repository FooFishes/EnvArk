package server

import (
	"net/url"
	"testing"
)

// A project has a name, the identifier, and may have a display name in any
// characters: it is set when created, changed and cleared, and search finds
// the project by it.
func TestIntegrationProjectDisplayName(t *testing.T) {
	t.Parallel()
	srv, _ := testServerDeps(t)
	a := setupBackupAdmin(t, srv)
	c, o := a.c, a.o
	dev := []map[string]string{{"name": "dev", "color": "celadon"}}

	var created any
	c.must("POST", o+"/projects", map[string]any{"name": "payment-api", "display_name": "  支付 API  ", "environments": dev}, &created)
	if got := at(created, "display_name"); got != "支付 API" {
		t.Fatalf("created display_name = %v, want trimmed 支付 API", got)
	}
	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": dev}, nil)

	var list any
	c.must("GET", o+"/projects", nil, &list)
	names := map[string]any{}
	for _, p := range at(list, "projects").([]any) {
		names[at(p, "name").(string)] = at(p, "display_name")
	}
	if names["payment-api"] != "支付 API" || names["web"] != "" {
		t.Fatalf("list display names = %v", names)
	}

	var search any
	c.must("GET", o+"/search?q="+url.QueryEscape("支付"), nil, &search)
	results := at(search, "results").([]any)
	if len(results) != 1 || at(results[0], "name") != "payment-api" || at(results[0], "display_name") != "支付 API" {
		t.Fatalf("search by display name = %v", results)
	}

	var got any
	c.must("GET", o+"/projects/payment-api", nil, &got)
	c.must("PATCH", o+"/projects/payment-api", map[string]any{"display_name": "支付网关", "version": at(got, "version")}, &got)
	if at(got, "display_name") != "支付网关" {
		t.Fatalf("updated display_name = %v", at(got, "display_name"))
	}
	c.must("PATCH", o+"/projects/payment-api", map[string]any{"display_name": "", "version": at(got, "version")}, &got)
	if at(got, "display_name") != "" {
		t.Fatalf("cleared display_name = %v", at(got, "display_name"))
	}
}
