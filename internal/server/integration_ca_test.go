package server

// End-to-end test of private CAs against real PostgreSQL and Redis. It skips
// without ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"testing"
)

type caView struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Parent     *string  `json:"parent"`
	Algorithm  string   `json:"algorithm"`
	Subject    string   `json:"subject"`
	Chain      []string `json:"chain"`
	Children   []string `json:"children"`
	Manage     bool     `json:"manage"`
	NotAfter   string   `json:"not_after"`
	RevokedAt  *string  `json:"revoked_at"`
	CRLPath    string   `json:"crl_path"`
	Revocation *struct {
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
	t.Parallel()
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
	// Members find the CAs to download by name and kind, and nothing else.
	var refs struct {
		CAs []map[string]any `json:"cas"`
	}
	b.must("GET", o+"/ca-certificates", nil, &refs)
	if len(refs.CAs) != 2 || refs.CAs[0]["name"] != "acme-root" || refs.CAs[0]["kind"] != "root" ||
		refs.CAs[1]["name"] != "services" || refs.CAs[1]["kind"] != "intermediate" || len(refs.CAs[0]) != 2 {
		t.Fatalf("ca certificates %+v", refs.CAs)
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
	// A revoked CA is no longer offered for download.
	b.must("GET", o+"/ca-certificates", nil, &refs)
	if len(refs.CAs) != 1 || refs.CAs[0]["name"] != "acme-root" {
		t.Fatalf("ca certificates after revoking %+v", refs.CAs)
	}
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

type issued struct {
	Serial      string `json:"serial"`
	Certificate string `json:"certificate"`
	Chain       string `json:"chain"`
	Root        string `json:"root"`
	PrivateKey  string `json:"private_key"`
	NotAfter    string `json:"not_after"`
}

func csrPEM(t *testing.T, cn string, dns []string, ips []net.IP) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}, DNSNames: dns, IPAddresses: ips}, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func TestIntegrationPrivateCAIssue(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	a, b, o := f.alice, f.bob, f.o
	cas := o + "/cas"
	a.must("POST", cas, map[string]any{"name": "root", "common_name": "Acme Root"}, nil)
	a.must("POST", cas, map[string]any{"name": "services", "parent": "root", "common_name": "Acme Services", "validity_days": 365}, nil)

	// Templates belong to intermediate CAs, in a project.
	tpl := map[string]any{"project": "payment-api", "name": "mtls", "domains": []string{"*.svc.internal", "API.internal"}, "ip_ranges": []string{"10.0.0.0/16"}, "usage": "both", "max_days": 90}
	a.expect(http.StatusConflict, "ca_not_intermediate", "POST", cas+"/root/templates", tpl)
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.domains[0]", "invalid_domain", "POST", cas+"/services/templates",
		map[string]any{"project": "payment-api", "name": "bad", "domains": []string{"*"}, "usage": "server", "max_days": 30})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.domains", "template_without_names", "POST", cas+"/services/templates",
		map[string]any{"project": "payment-api", "name": "bad", "usage": "server", "max_days": 30})
	var created struct {
		Domains  []string `json:"domains"`
		CanIssue bool     `json:"can_issue"`
	}
	a.must("POST", cas+"/services/templates", tpl, &created)
	if len(created.Domains) != 2 || created.Domains[1] != "api.internal" || !created.CanIssue {
		t.Fatalf("template %+v", created)
	}
	a.expect(http.StatusConflict, "ca_has_templates", "DELETE", cas+"/services", nil)

	issue := o + "/projects/payment-api/cert-templates/mtls/issue"
	// With a CSR, the names come from it and the key never leaves the caller.
	var got issued
	a.must("POST", issue, map[string]any{"csr": csrPEM(t, "orders.svc.internal", []string{"orders.svc.internal"}, []net.IP{net.ParseIP("10.0.3.4")}), "days": 30}, &got)
	leaf := certsOf(t, got.Certificate)[0]
	if leaf.Subject.CommonName != "orders.svc.internal" || len(leaf.DNSNames) != 1 || len(leaf.IPAddresses) != 1 || got.PrivateKey != "" {
		t.Fatalf("leaf %+v", leaf)
	}
	roots, inters := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(certsOf(t, got.Root)[0])
	for _, c := range certsOf(t, got.Chain) {
		inters.AddCert(c)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inters, DNSName: "orders.svc.internal", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatalf("verify: %v", err)
	}

	// Outside the template, the request is refused.
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.dns[0]", "domain_not_allowed", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": []string{"evil.example.com"}})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.ips[0]", "ip_not_allowed", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "ips": []string{"192.168.1.1"}})
	// The common name, given or from the CSR, is held to the template too.
	allowed := []string{"api.internal"}
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.common_name", "domain_not_allowed", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": allowed, "common_name": "evil.example.com"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.common_name", "ip_not_allowed", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": allowed, "common_name": "192.168.1.1"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.common_name", "invalid_domain", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": allowed, "common_name": "Acme Service"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.csr", "domain_not_allowed", "POST", issue, map[string]any{"csr": csrPEM(t, "evil.example.com", allowed, nil)})
	a.must("POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": allowed, "common_name": "API.internal"}, nil)
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.days", "validity_exceeds_template", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": []string{"api.internal"}, "days": 91})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.csr", "csr_or_key", "POST", issue, map[string]any{"dns": []string{"api.internal"}})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.csr", "invalid_csr", "POST", issue, map[string]any{"csr": "nope", "dns": []string{"api.internal"}})

	// Members issue only with a path policy on the template, as do machines.
	b.expect(http.StatusNotFound, "not_found", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": []string{"api.internal"}})
	f.grant("user", f.bobID, "tpl:mtls", "issue")
	var mine issued
	b.must("POST", issue, map[string]any{"key_algorithm": "rsa-2048", "dns": []string{"api.internal"}}, &mine)
	if mine.PrivateKey == "" {
		t.Fatal("no key returned")
	}
	kb, _ := pem.Decode([]byte(mine.PrivateKey))
	key, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !key.(*rsa.PrivateKey).PublicKey.Equal(certsOf(t, mine.Certificate)[0].PublicKey) {
		t.Fatal("returned key does not match the certificate")
	}
	b.expect(http.StatusForbidden, "forbidden", "POST", cas+"/services/templates", tpl)
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.scope", "template_not_found", "POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": f.bobID, "project": "payment-api", "scope": "tpl:nope", "actions": []string{"issue"},
	})

	token := f.approle("edge")
	var machines struct {
		AppRoles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"approles"`
	}
	a.must("GET", o+"/machines", nil, &machines)
	var edge string
	for _, m := range machines.AppRoles {
		if m.Name == "edge" {
			edge = m.ID
		}
	}
	f.grant("machine", edge, "tpl:*", "issue")
	machine := machineClient(t, f.srv, token)
	var listed struct {
		Templates []struct {
			Name     string `json:"name"`
			CanIssue bool   `json:"can_issue"`
		} `json:"templates"`
	}
	machine.must("GET", o+"/projects/payment-api/cert-templates", nil, &listed)
	if len(listed.Templates) != 1 || !listed.Templates[0].CanIssue {
		t.Fatalf("machine templates %+v", listed)
	}
	machine.must("POST", issue, map[string]any{"csr": csrPEM(t, "", nil, []net.IP{net.ParseIP("10.0.9.9")})}, &got)
	if c := certsOf(t, got.Certificate)[0]; c.Subject.CommonName != "10.0.9.9" {
		t.Fatalf("common name %q", c.Subject.CommonName)
	}

	// The CA lists what it issued; revoking one puts it in its CRL.
	var detail struct {
		IssuedTotal int `json:"issued_total"`
		Issued      []struct {
			Serial     string `json:"serial"`
			IssuedType string `json:"issued_by_type"`
			KeySource  string `json:"key_source"`
		} `json:"issued"`
		Templates []struct {
			Name string `json:"name"`
		} `json:"templates"`
		CRLPath string `json:"crl_path"`
	}
	a.must("GET", cas+"/services", nil, &detail)
	// Three issued above, plus the one whose common name differed only in case.
	if detail.IssuedTotal != 4 || detail.Issued[0].IssuedType != "machine" || detail.Issued[1].KeySource != "server" || len(detail.Templates) != 1 {
		t.Fatalf("detail %+v", detail)
	}
	revoked := detail.Issued[1].Serial
	b.expect(http.StatusForbidden, "forbidden", "POST", cas+"/services/certificates/"+revoked+"/revoke", map[string]any{})
	a.must("POST", cas+"/services/certificates/"+revoked+"/revoke", map[string]any{"reason": "superseded"}, nil)
	a.expect(http.StatusConflict, "certificate_revoked", "POST", cas+"/services/certificates/"+revoked+"/revoke", map[string]any{})
	res, err := http.Get(f.srv.URL + "/api/v1" + detail.CRLPath)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := io.ReadAll(res.Body)
	res.Body.Close()
	crl, err := x509.ParseRevocationList(der)
	if err != nil {
		t.Fatal(err)
	}
	if len(crl.RevokedCertificateEntries) != 1 || crl.RevokedCertificateEntries[0].SerialNumber.Text(16) != revoked || crl.RevokedCertificateEntries[0].ReasonCode != 4 {
		t.Fatalf("crl %+v", crl.RevokedCertificateEntries)
	}

	// Changing the template narrows later requests; deleting it frees the CA.
	a.must("PUT", o+"/projects/payment-api/cert-templates/mtls", map[string]any{"domains": []string{"api.internal"}, "usage": "both", "max_days": 90}, nil)
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.dns[0]", "domain_not_allowed", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": []string{"orders.svc.internal"}})
	a.must("DELETE", o+"/projects/payment-api/cert-templates/mtls", nil, nil)
	// The policy naming only the deleted template went with it.
	a.must("POST", cas+"/services/templates", tpl, nil)
	b.expect(http.StatusNotFound, "not_found", "POST", issue, map[string]any{"key_algorithm": "ecdsa-p256", "dns": []string{"api.internal"}})
	a.must("DELETE", o+"/projects/payment-api/cert-templates/mtls", nil, nil)
	a.must("DELETE", cas+"/services", nil, nil)
}
