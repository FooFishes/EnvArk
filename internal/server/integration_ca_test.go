package server

// End-to-end test of private CAs against real PostgreSQL and Redis. It skips
// without ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"crypto/x509"
	"encoding/pem"
	"io"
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
	RevokedAt   *string  `json:"revoked_at"`
	CRLPath     string   `json:"crl_path"`
	Revocation  *struct {
		Reason    string `json:"reason"`
		RevokedBy string `json:"revoked_by"`
	} `json:"revocation"`
	Revoked []struct {
		Kind   string `json:"kind"`
		Name   string `json:"name"`
		Reason string `json:"reason"`
	} `json:"revoked"`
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

	// Revoking an intermediate CA lists it in its parent's CRL at once.
	a.expect(http.StatusConflict, "root_not_revocable", "POST", cas+"/acme-root/revoke", map[string]any{})
	b.expect(http.StatusForbidden, "forbidden", "POST", cas+"/services/revoke", map[string]any{})
	var revoked caView
	a.must("POST", cas+"/services/revoke", map[string]any{"reason": "key_compromise"}, &revoked)
	if revoked.RevokedAt == nil || revoked.Revocation == nil || revoked.Revocation.Reason != "key_compromise" || revoked.Revocation.RevokedBy == "" {
		t.Fatalf("revoked %+v", revoked)
	}
	a.expect(http.StatusConflict, "ca_revoked", "POST", cas+"/services/revoke", map[string]any{})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.parent", "parent_revoked", "POST", cas, map[string]any{"name": "below", "parent": "services", "common_name": "x"})
	a.must("GET", cas+"/acme-root", nil, &root)
	if len(root.Revoked) != 1 || root.Revoked[0].Name != "services" || root.Revoked[0].Kind != "ca" {
		t.Fatalf("root revoked %+v", root.Revoked)
	}

	// The CRL is public, signed by the root, and names the intermediate.
	res, err := http.Get(f.srv.URL + "/api/v1" + root.CRLPath)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/pkix-crl" {
		t.Fatalf("crl %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	crl, err := x509.ParseRevocationList(der)
	if err != nil {
		t.Fatal(err)
	}
	if err := crl.CheckSignatureFrom(chain[1]); err != nil {
		t.Fatalf("CRL signature: %v", err)
	}
	if len(crl.RevokedCertificateEntries) != 1 || crl.RevokedCertificateEntries[0].SerialNumber.Cmp(chain[0].SerialNumber) != 0 ||
		crl.RevokedCertificateEntries[0].ReasonCode != 1 || crl.Number.Int64() != 1 {
		t.Fatalf("crl entries %+v number %v", crl.RevokedCertificateEntries, crl.Number)
	}
	// Within a day the same list is served again.
	res, _ = http.Get(f.srv.URL + "/api/v1" + root.CRLPath)
	again, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(again) != string(der) {
		t.Fatal("CRL signed anew within a day")
	}
	res, _ = http.Get(f.srv.URL + "/api/v1/crl/not-an-id")
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown CRL %d", res.StatusCode)
	}

	// A CA with CAs below it stays until they are gone.
	a.expect(http.StatusConflict, "ca_has_children", "DELETE", cas+"/acme-root", nil)
	a.must("DELETE", cas+"/services", nil, nil)
	a.must("DELETE", cas+"/acme-root", nil, nil)
	a.expect(http.StatusNotFound, "not_found", "GET", cas+"/acme-root", nil)
}
