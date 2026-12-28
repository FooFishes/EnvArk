package server

// End-to-end test of hosted certificates inside projects, granted by path
// policies (cert:* and cert:<name>). It skips without
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"crypto/x509"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type certRow struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Can     struct {
		PrivateKey bool `json:"private_key"`
		Manage     bool `json:"manage"`
	} `json:"can"`
}

func (c *client) certNames(o string, projects ...string) []string {
	c.t.Helper()
	path := o + "/certs"
	if len(projects) > 0 {
		path += "?project=" + strings.Join(projects, ",")
	}
	var out struct {
		Certificates []certRow `json:"certificates"`
	}
	c.must("GET", path, nil, &out)
	names := make([]string, len(out.Certificates))
	for i, r := range out.Certificates {
		names[i] = r.Project + "/" + r.Name
	}
	slices.Sort(names)
	return names
}

func TestIntegrationCertsPathPolicies(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	a, o := f.alice, f.o
	p := newCertsPKI(t)
	pemOf := func(cn string) []byte {
		leaf, key := p.leaf(cn, days(90))
		return certsPEM(t, []*x509.Certificate{leaf, p.inter}, key)
	}
	pay, shared := o+"/projects/payment-api/certs", o+"/projects/shared/certs"
	a.must("POST", pay, map[string]any{"name": "api", "category": "web", "file": pemOf("api.example.com")}, nil)
	a.must("POST", pay, map[string]any{"name": "admin", "category": "web", "file": pemOf("admin.example.com")}, nil)
	a.must("POST", shared, map[string]any{"name": "api", "category": "client", "file": pemOf("shared.example.com")}, nil)

	// Names are unique within a project only; the list filters by project.
	if got := a.certNames(o); !slices.Equal(got, []string{"payment-api/admin", "payment-api/api", "shared/api"}) {
		t.Fatalf("alice sees %v", got)
	}
	if got := a.certNames(o, "shared"); !slices.Equal(got, []string{"shared/api"}) {
		t.Fatalf("shared only: %v", got)
	}
	certsExpectField(a, http.StatusConflict, "body.name", "name_taken", "POST", pay, map[string]any{"name": "api", "category": "web", "file": pemOf("x.example.com")})

	// bob holds secret policies on payment-api but no certificate policy.
	if got := f.bob.certNames(o); len(got) != 0 {
		t.Fatalf("bob sees %v", got)
	}
	f.bob.expect(http.StatusNotFound, "not_found", "GET", pay+"/api", nil)
	f.bob.expect(http.StatusForbidden, "forbidden", "POST", pay, map[string]any{"name": "bobs", "category": "web", "file": pemOf("b.example.com")})

	// view on one certificate: that one only, downloaded without its key.
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.scope", "certificate_not_found", "POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": f.bobID, "project": "payment-api", "scope": "cert:nope", "actions": []string{"view"},
	})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.actions[0]", "invalid_action", "POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": f.bobID, "project": "payment-api", "scope": "cert:api", "actions": []string{"read"},
	})
	f.grant("user", f.bobID, "cert:api", "view")
	if got := f.bob.certNames(o); !slices.Equal(got, []string{"payment-api/api"}) {
		t.Fatalf("bob with cert:api sees %v", got)
	}
	var ex certExportView
	f.bob.must("POST", pay+"/api/export", map[string]any{"format": "pem"}, &ex)
	if ex.PrivateKey {
		t.Fatal("view downloaded the private key")
	}
	f.bob.expect(http.StatusNotFound, "not_found", "GET", pay+"/admin", nil)
	f.bob.expect(http.StatusForbidden, "forbidden", "POST", pay+"/api/versions", map[string]any{"file": pemOf("api.example.com")})
	f.bob.expect(http.StatusForbidden, "forbidden", "DELETE", pay+"/api", nil)

	// private_key adds the key to downloads.
	f.grant("user", f.bobID, "cert:api", "private_key")
	f.bob.must("POST", pay+"/api/export", map[string]any{"format": "pem"}, &ex)
	if !ex.PrivateKey || !strings.Contains(string(ex.Content), "PRIVATE KEY") {
		t.Fatalf("private_key download: %v", ex.PrivateKey)
	}

	// manage on cert:* uploads. The uploader already holds the new
	// certificate through it, so no policy is added: the private key stays
	// out of their downloads.
	f.grant("user", f.bobID, "cert:*", "manage")
	f.bob.must("POST", pay, map[string]any{"name": "bobs", "category": "web", "file": pemOf("bob.example.com")}, nil)
	var detail struct {
		Certificate certRow `json:"certificate"`
	}
	f.bob.must("GET", pay+"/bobs", nil, &detail)
	if detail.Certificate.Can.PrivateKey || !detail.Certificate.Can.Manage {
		t.Fatalf("uploader can %+v", detail.Certificate.Can)
	}
	var policies struct {
		Policies []struct {
			Scope string `json:"scope"`
		} `json:"policies"`
	}
	a.must("GET", o+"/policies", nil, &policies)
	for _, p := range policies.Policies {
		if p.Scope == "cert:bobs" {
			t.Fatalf("a policy was added for the uploader: %+v", policies.Policies)
		}
	}

	// A renewal job: a machine identity with manage on one certificate uploads a new version.
	token := f.approle("renewer")
	var roles struct {
		AppRoles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"approles"`
	}
	a.must("GET", o+"/machines", nil, &roles)
	renewer := roles.AppRoles[slices.IndexFunc(roles.AppRoles, func(r struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}) bool {
		return r.Name == "renewer"
	})].ID
	f.grant("machine", renewer, "cert:admin", "view", "manage")
	machine := machineClient(t, f.srv, token)
	if got := machine.certNames(o); !slices.Equal(got, []string{"payment-api/admin"}) {
		t.Fatalf("machine sees %v", got)
	}
	var renewed struct {
		Certificate struct {
			Version int `json:"version"`
		} `json:"certificate"`
		Versions []struct {
			UploadedBy string `json:"uploaded_by"`
		} `json:"versions"`
	}
	machine.must("POST", pay+"/admin/versions", map[string]any{"file": pemOf("admin.example.com")}, &renewed)
	if renewed.Certificate.Version != 2 || renewed.Versions[0].UploadedBy != "renewer" {
		t.Fatalf("renewed %+v", renewed)
	}
	machine.expect(http.StatusForbidden, "forbidden", "POST", pay, map[string]any{"name": "mine", "category": "web", "file": pemOf("m.example.com")})

	// Deleting a certificate removes the policies naming it.
	a.must("DELETE", pay+"/api", nil, nil)
	policies.Policies = nil
	a.must("GET", o+"/policies", nil, &policies)
	for _, pol := range policies.Policies {
		if pol.Scope == "cert:api" {
			t.Fatal("cert:api policy outlived the certificate")
		}
	}

	// Each use is audited as project/name.
	var events struct {
		Events []struct {
			Resource string `json:"resource"`
		} `json:"events"`
	}
	a.must("GET", o+"/audit?action=cert.version", nil, &events)
	if len(events.Events) != 1 || events.Events[0].Resource != "payment-api/admin" {
		t.Fatalf("version events %+v", events.Events)
	}
}
