package server

// End-to-end test of private CAs against real PostgreSQL and Redis. It skips
// without ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"testing"
)

type caView struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Parent      *string  `json:"parent"`
	Algorithm   string   `json:"algorithm"`
	Subject     string   `json:"subject"`
	Chain       []string `json:"chain"`
	Children    []string `json:"children"`
	Manage      bool     `json:"manage"`
	NotAfter    string   `json:"not_after"`
	Certificate struct {
		BasicConstraints struct {
			IsCA bool `json:"is_ca"`
		} `json:"basic_constraints"`
		KeyUsage []string `json:"key_usage"`
	} `json:"certificate"`
}

func certsOf(t *testing.T, pemText string) []*x509.Certificate {
	t.Helper()
	var out []*x509.Certificate
	rest := []byte(pemText)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return out
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
}

func TestIntegrationPrivateCA(t *testing.T) {
	f := newCLIFixture(t)
	a, b, o := f.alice, f.bob, f.o
	cas := o + "/cas"

	// A root CA, then an intermediate CA below it.
	var root caView
	a.must("POST", cas, map[string]any{"name": "acme-root", "common_name": "Acme Internal Root CA", "organization": "Acme"}, &root)
	if root.Kind != "root" || root.Parent != nil || root.Algorithm != "ecdsa-p256" || !root.Certificate.BasicConstraints.IsCA ||
		root.Subject != "CN=Acme Internal Root CA, O=Acme" || !root.Manage {
		t.Fatalf("root %+v", root)
	}
	var inter caView
	a.must("POST", cas, map[string]any{"name": "services", "parent": "acme-root", "common_name": "Acme Services CA", "algorithm": "rsa-2048"}, &inter)
	if inter.Kind != "intermediate" || inter.Parent == nil || *inter.Parent != "acme-root" || len(inter.Chain) != 2 || inter.Chain[1] != "acme-root" {
		t.Fatalf("intermediate %+v", inter)
	}
	a.must("GET", cas+"/acme-root", nil, &root)
	if len(root.Children) != 1 || root.Children[0] != "services" {
		t.Fatalf("children %+v", root.Children)
	}

	// Refusals.
	a.expect(http.StatusConflict, "name_taken", "POST", cas, map[string]any{"name": "services", "common_name": "x"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.name", "invalid_ca_name", "POST", cas, map[string]any{"name": "Bad Name", "common_name": "x"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.parent", "ca_not_found", "POST", cas, map[string]any{"name": "orphan", "parent": "nope", "common_name": "x"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.validity_days", "validity_exceeds_parent", "POST", cas, map[string]any{"name": "long", "parent": "services", "common_name": "x", "validity_days": 7000})

	// Members without 私有 CA 与签发模板 neither list nor create CAs, but read their certificates.
	b.expect(http.StatusForbidden, "forbidden", "GET", cas, nil)
	b.expect(http.StatusForbidden, "forbidden", "POST", cas, map[string]any{"name": "mine", "common_name": "x"})
	var got struct {
		PEM      string `json:"pem"`
		FileName string `json:"file_name"`
	}
	b.must("GET", cas+"/services/certificate?chain=true", nil, &got)
	chain := certsOf(t, got.PEM)
	if got.FileName != "services-chain.crt" || len(chain) != 2 {
		t.Fatalf("chain %s %d", got.FileName, len(chain))
	}
	pool := x509.NewCertPool()
	pool.AddCert(chain[1])
	if _, err := chain[0].Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		t.Fatalf("intermediate does not chain to the root: %v", err)
	}

	var list struct {
		CAs    []caView `json:"cas"`
		Manage bool     `json:"manage"`
	}
	a.must("GET", cas, nil, &list)
	if len(list.CAs) != 2 || list.CAs[0].Name != "acme-root" || !list.Manage {
		t.Fatalf("list %+v", list)
	}

	// A CA with CAs below it stays until they are gone.
	a.expect(http.StatusConflict, "ca_has_children", "DELETE", cas+"/acme-root", nil)
	a.must("DELETE", cas+"/services", nil, nil)
	a.must("DELETE", cas+"/acme-root", nil, nil)
	a.expect(http.StatusNotFound, "not_found", "GET", cas+"/acme-root", nil)
}
