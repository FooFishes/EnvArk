package server

// The search box of the top bar (web-console#layout). The test needs
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"net/url"
	"slices"
	"testing"
)

type searchResult struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Folder      string `json:"folder"`
	ID          string `json:"id"`
}

func searchFor(c *client, o, q string) []string {
	c.t.Helper()
	var out struct {
		Results []searchResult `json:"results"`
	}
	c.must("GET", o+"/search?q="+url.QueryEscape(q), nil, &out)
	got := make([]string, len(out.Results))
	for i, r := range out.Results {
		got[i] = r.Kind + ":" + r.Project + "/" + r.Environment + ":" + r.Folder + ":" + r.Name
	}
	return got
}

func TestIntegrationSearch(t *testing.T) {
	t.Parallel()
	srv, _, alice, o := certsSetup(t)
	alice.must("POST", o+"/projects", map[string]any{"name": "payments", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	dev := o + "/projects/web/environments/dev"
	alice.must("POST", dev+"/folders", map[string]string{"parent": "/", "name": "payment-db"}, nil)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/payment-db", "key": "PAYMENT_DB_URL", "value_type": "text", "value": "payment-secret"},
		{"op": "create", "folder": "/", "key": "STRIPE_PAYMENT_KEY", "value_type": "text", "value": "x"},
	}}, nil)
	pemFile, _ := selfSigned(t)
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "payment-gw", "category": "payment", "file": pemFile}, nil)
	alice.must("POST", o+"/projects/web/kms/keys", map[string]string{"name": "payment-sign", "algorithm": "ecdsa-p256"}, nil)

	// The organization administrator sees every kind; values are not searched.
	got := searchFor(alice, o, "PAYMENT")
	want := []string{
		"project:/:" + ":payments",
		"folder:web/dev:/payment-db:payment-db",
		"secret:web/dev:/payment-db:PAYMENT_DB_URL",
		"secret:web/dev:/:STRIPE_PAYMENT_KEY",
		"certificate:web/::payment-gw",
		"kms_key:web/::payment-sign",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("alice finds\n%q\nwant\n%q", got, want)
	}
	if got := searchFor(alice, o, "prod"); !slices.Equal(got, []string{"environment:payments/prod::prod"}) {
		t.Fatalf("environments = %q", got)
	}
	if got := searchFor(alice, o, "secret"); len(got) != 0 {
		t.Fatalf("a value matched: %q", got)
	}

	// A member sees only what the path policies reach.
	var bob struct {
		ID string `json:"id"`
	}
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": certsPW}, &bob)
	alice.must("POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": bob.ID, "project": "web", "scope": "dev:/payment-db/*", "actions": []string{"list"},
	}, nil)
	bobc := newClient(t, srv)
	bobc.login("bob", certsPW)
	got = searchFor(bobc, o, "payment")
	want = []string{
		"folder:web/dev:/payment-db:payment-db",
		"secret:web/dev:/payment-db:PAYMENT_DB_URL",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("bob finds\n%q\nwant\n%q", got, want)
	}
}
