package server

// End-to-end tests of hosted certificates, expiry reminders (console, webhook
// and email) and the instance mail settings, against real PostgreSQL and
// Redis. See integration_test.go for how to run them.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pavlo-v-chernykh/keystore-go/v4"
	"software.sslmate.com/src/go-pkcs12"

	"github.com/FooFishes/EnvArk/internal/notify"
	"github.com/FooFishes/EnvArk/internal/pki"
)

// Response shapes ---------------------------------------------------------------

type certSummaryView struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Category      string     `json:"category"`
	Subject       string     `json:"subject"`
	NotAfter      *time.Time `json:"not_after"`
	Status        string     `json:"status"`
	DaysLeft      int        `json:"days_left"`
	HasPrivateKey bool       `json:"has_private_key"`
	ChainComplete *bool      `json:"chain_complete"`
	SourceFormat  string     `json:"source_format"`
	Version       int        `json:"version"`
}

type certListView struct {
	Certificates []certSummaryView `json:"certificates"`
	ReminderDays []int             `json:"reminder_days"`
}

func (l certListView) find(name string) (certSummaryView, bool) {
	for _, c := range l.Certificates {
		if c.Name == name {
			return c, true
		}
	}
	return certSummaryView{}, false
}

type certDNView struct {
	Text string `json:"text"`
}

type certInfoView struct {
	Subject certDNView `json:"subject"`
	Issuer  certDNView `json:"issuer"`
	Serial  string     `json:"serial"`
	SAN     struct {
		DNS   []string `json:"dns"`
		IP    []string `json:"ip"`
		Email []string `json:"email"`
		URI   []string `json:"uri"`
	} `json:"san"`
	NotAfter           time.Time `json:"not_after"`
	PublicKey          string    `json:"public_key"`
	SignatureAlgorithm string    `json:"signature_algorithm"`
	KeyUsage           []string  `json:"key_usage"`
	ExtKeyUsage        []string  `json:"ext_key_usage"`
	BasicConstraints   struct {
		Present    bool `json:"present"`
		IsCA       bool `json:"is_ca"`
		MaxPathLen *int `json:"max_path_len"`
	} `json:"basic_constraints"`
	SHA1       string   `json:"sha1"`
	SHA256     string   `json:"sha256"`
	OCSP       []string `json:"ocsp"`
	CRL        []string `json:"crl"`
	SelfSigned bool     `json:"self_signed"`
	Extensions []struct {
		OID   string   `json:"oid"`
		Name  string   `json:"name"`
		Items []string `json:"items"`
	} `json:"extensions"`
}

type certDetailsView struct {
	Certificates  []certInfoView `json:"certificates"`
	ChainLength   int            `json:"chain_length"`
	ChainComplete bool           `json:"chain_complete"`
	MissingIssuer *certDNView    `json:"missing_issuer"`
	PrivateKey    *struct {
		Algorithm string `json:"algorithm"`
	} `json:"private_key"`
	Alias string `json:"alias"`
}

type certReminderView struct {
	Days       int        `json:"days"`
	DueAt      time.Time  `json:"due_at"`
	State      string     `json:"state"`
	SentAt     *time.Time `json:"sent_at"`
	Deliveries []struct {
		Channel string `json:"channel"`
		Sent    int    `json:"sent"`
		Pending int    `json:"pending"`
		Failed  int    `json:"failed"`
	} `json:"deliveries"`
}

type certDetailView struct {
	Certificate certSummaryView `json:"certificate"`
	Current     struct {
		Version    int    `json:"version"`
		FileName   string `json:"file_name"`
		Size       int    `json:"size"`
		UploadedBy string `json:"uploaded_by"`
	} `json:"current"`
	Details  certDetailsView `json:"details"`
	Versions []struct {
		Version      int    `json:"version"`
		Status       string `json:"status"`
		SourceFormat string `json:"source_format"`
		FileName     string `json:"file_name"`
	} `json:"versions"`
	Reminders []certReminderView `json:"reminders"`
	Formats   []string           `json:"formats"`
}

// states lists "days:state" of every reminder point, largest first.
func (d certDetailView) states() string {
	parts := make([]string, 0, len(d.Reminders))
	for _, r := range d.Reminders {
		parts = append(parts, fmt.Sprintf("%d:%s", r.Days, r.State))
	}
	return strings.Join(parts, " ")
}

// delivered returns "channel=sent/pending/failed" of one reminder point.
func (d certDetailView) delivered(days int) string {
	for _, r := range d.Reminders {
		if r.Days != days {
			continue
		}
		parts := []string{}
		for _, x := range r.Deliveries {
			parts = append(parts, fmt.Sprintf("%s=%d/%d/%d", x.Channel, x.Sent, x.Pending, x.Failed))
		}
		return strings.Join(parts, " ")
	}
	return "no such point"
}

type certInspectionView struct {
	SourceFormat      string          `json:"source_format"`
	SuggestedCategory string          `json:"suggested_category"`
	Details           certDetailsView `json:"details"`
	NotAfter          *time.Time      `json:"not_after"`
	Status            string          `json:"status"`
	DaysLeft          int             `json:"days_left"`
}

type certExportView struct {
	FileName   string `json:"file_name"`
	Content    []byte `json:"content"`
	PrivateKey bool   `json:"private_key"`
}

type certAuditView struct {
	Events []struct {
		ActorType string          `json:"actor_type"`
		Actor     string          `json:"actor"`
		Action    string          `json:"action"`
		Resource  string          `json:"resource"`
		Detail    json.RawMessage `json:"detail"`
	} `json:"events"`
}

// Request helpers ---------------------------------------------------------------

// certsRaw sends a request and returns the status and the raw response body.
func certsRaw(c *client, method, path string, body any) (int, []byte) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, r)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// certsCall sends a request that must succeed and decodes the answer into a
// new value, so that fields the answer omits are not left from an earlier one.
func certsCall[T any](c *client, method, path string, body any) T {
	c.t.Helper()
	var out T
	c.must(method, path, body, &out)
	return out
}

// certsExpectField fails unless the request fails with the status and lists
// the field error.
func certsExpectField(c *client, wantStatus int, location, code, method, path string, body any) {
	c.t.Helper()
	status, _ := c.do(method, path, body, nil)
	var p struct {
		Errors []struct {
			Location string `json:"location"`
			Code     string `json:"code"`
		} `json:"errors"`
	}
	_ = json.Unmarshal([]byte(c.lastError), &p)
	if status == wantStatus {
		for _, e := range p.Errors {
			if e.Location == location && e.Code == code {
				return
			}
		}
	}
	c.t.Fatalf("%s %s: got %d, want %d with %s %s\n%s", method, path, status, wantStatus, location, code, c.lastError)
}

// certsSetup initializes the instance with alice as its administrator and
// returns her client and the organization path.
func certsSetup(t *testing.T) (*httptest.Server, Deps, *client, string) {
	t.Helper()
	srv, d := testServerDeps(t)
	alice := newClient(t, srv)
	var kit struct {
		SetupID string `json:"setup_id"`
	}
	alice.must("POST", "/setup/recovery-kit", nil, &kit)
	alice.must("POST", "/setup", map[string]any{
		"setup_id": kit.SetupID, "org_name": "Acme",
		"admin": map[string]string{"username": "alice", "password": certsPW},
	}, nil)
	alice.login("alice", certsPW)
	var me struct {
		Orgs []struct {
			Slug string `json:"slug"`
		} `json:"orgs"`
	}
	alice.must("GET", "/me", nil, &me)
	o := "/orgs/" + me.Orgs[0].Slug
	// Certificates live in a project.
	alice.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "dev", "color": "celadon"}}}, nil)
	return srv, d, alice, o
}

const certsPW = "correct horse battery"

// certsMember adds a user with the roles and email and logs them in.
func certsMember(t *testing.T, srv *httptest.Server, admin *client, o, name, email string, roles ...string) *client {
	t.Helper()
	body := map[string]any{"username": name, "password": certsPW, "roles": roles}
	if email != "" {
		body["email"] = email
	}
	admin.must("POST", o+"/members", body, nil)
	c := newClient(t, srv)
	c.login(name, certsPW)
	return c
}

// certsRole creates a custom role holding the settings items and returns its id.
func certsRole(admin *client, o, name string, items map[string]string) string {
	var role struct {
		ID string `json:"id"`
	}
	admin.must("POST", o+"/roles", map[string]any{"name": name, "permissions": map[string]any{"groups": map[string]string{}, "items": items}}, &role)
	return role.ID
}

// Test certificates -----------------------------------------------------------

type certsPKI struct {
	t                 *testing.T
	root, inter       *x509.Certificate
	rootKey, interKey *ecdsa.PrivateKey
	serial            int64
}

func newCertsPKI(t *testing.T) *certsPKI {
	p := &certsPKI{t: t, serial: 0x1000}
	now := time.Now()
	p.rootKey, p.interKey = certsECKey(t), certsECKey(t)
	p.root = p.sign(&x509.Certificate{
		Subject:   pkix.Name{CommonName: "EnvArk IT Root", Organization: []string{"EnvArk IT"}, Country: []string{"CN"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(10 * 365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}, nil, &p.rootKey.PublicKey, p.rootKey)
	p.inter = p.sign(&x509.Certificate{
		Subject:   pkix.Name{CommonName: "EnvArk IT Intermediate", Organization: []string{"EnvArk IT"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(5 * 365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
	}, p.root, &p.interKey.PublicKey, p.rootKey)
	return p
}

func certsECKey(t *testing.T) *ecdsa.PrivateKey {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// sign issues tmpl with parent (self-signed when nil).
func (p *certsPKI) sign(tmpl, parent *x509.Certificate, pub, signer any) *x509.Certificate {
	p.serial++
	if tmpl.SerialNumber == nil {
		tmpl.SerialNumber = big.NewInt(p.serial)
	}
	if parent == nil {
		parent = tmpl
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		p.t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		p.t.Fatal(err)
	}
	return c
}

// leaf issues a server certificate for cn from the intermediate.
func (p *certsPKI) leaf(cn string, notAfter time.Time) (*x509.Certificate, *ecdsa.PrivateKey) {
	k := certsECKey(p.t)
	c := p.sign(&x509.Certificate{
		Subject:     pkix.Name{CommonName: cn, Organization: []string{"Acme"}},
		DNSNames:    []string{cn},
		NotBefore:   time.Now().Add(-time.Hour),
		NotAfter:    notAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, p.inter, &k.PublicKey, p.interKey)
	return c, k
}

// certsPEM writes certificates and an optional PKCS#8 key as one PEM text.
func certsPEM(t *testing.T, certs []*x509.Certificate, key any) []byte {
	var buf bytes.Buffer
	for _, c := range certs {
		_ = pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	if key != nil {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		_ = pem.Encode(&buf, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
	}
	return buf.Bytes()
}

// certsReadPEM splits an exported PEM text.
func certsReadPEM(t *testing.T, data []byte) (certs []*x509.Certificate, key any) {
	t.Helper()
	for rest := data; ; {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		switch b.Type {
		case "CERTIFICATE":
			c, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			certs = append(certs, c)
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			key = k
		default:
			t.Fatalf("unexpected PEM block %s", b.Type)
		}
	}
	return certs, key
}

// days is a time that many days from now, an hour short so that it counts as that many days left.
func days(n int) time.Time { return time.Now().Add(time.Duration(n)*24*time.Hour - time.Hour) }

// Certificates ------------------------------------------------------------------

func TestIntegrationCertsUploadAndExport(t *testing.T) {
	t.Parallel()
	srv, d, alice, o := certsSetup(t)
	ctx := context.Background()
	p := newCertsPKI(t)

	// A self-signed RSA certificate with every parsed field, its key in the same PEM.
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	greeting, _ := asn1.Marshal("hello envark")
	self := p.sign(&x509.Certificate{
		SerialNumber: big.NewInt(0x1234abcd),
		Subject: pkix.Name{
			CommonName: "self.example.com", Organization: []string{"Acme"}, OrganizationalUnit: []string{"Ops"}, Country: []string{"CN"},
		},
		DNSNames:              []string{"self.example.com", "www.self.example.com"},
		IPAddresses:           []net.IP{net.ParseIP("10.0.0.1")},
		EmailAddresses:        []string{"ops@example.com"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              days(10),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		OCSPServer:            []string{"http://ocsp.example.com"},
		CRLDistributionPoints: []string{"http://crl.example.com/ca.crl"},
		ExtraExtensions:       []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 55555, 1}, Value: greeting}},
	}, nil, &rsaKey.PublicKey, rsaKey)
	selfPEM := certsPEM(t, []*x509.Certificate{self}, rsaKey)

	// Inspecting parses without saving.
	var in certInspectionView
	in = certsCall[certInspectionView](alice, "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": selfPEM, "file_name": "self.pem"})
	if in.SourceFormat != "pem" || in.SuggestedCategory != "web" || in.Status != "expiring" || in.DaysLeft != 10 || in.NotAfter == nil {
		t.Fatalf("inspection = %+v", in)
	}
	leaf := in.Details.Certificates[0]
	if leaf.Subject.Text != "CN=self.example.com, OU=Ops, O=Acme, C=CN" || leaf.Serial != "12:34:AB:CD" || !leaf.SelfSigned ||
		leaf.PublicKey != "RSA 2048" || leaf.SignatureAlgorithm != "SHA256-RSA" ||
		!slices.Equal(leaf.SAN.DNS, []string{"self.example.com", "www.self.example.com"}) || !slices.Equal(leaf.SAN.IP, []string{"10.0.0.1"}) ||
		!slices.Equal(leaf.SAN.Email, []string{"ops@example.com"}) ||
		!slices.Equal(leaf.KeyUsage, []string{"digital_signature", "key_encipherment"}) ||
		!slices.Equal(leaf.ExtKeyUsage, []string{"server_auth", "client_auth"}) ||
		!leaf.BasicConstraints.Present || leaf.BasicConstraints.IsCA ||
		!slices.Equal(leaf.OCSP, []string{"http://ocsp.example.com"}) || !slices.Equal(leaf.CRL, []string{"http://crl.example.com/ca.crl"}) ||
		len(leaf.SHA256) != 95 || len(leaf.SHA1) != 59 {
		t.Fatalf("leaf = %+v", leaf)
	}
	if !slices.ContainsFunc(leaf.Extensions, func(e struct {
		OID   string   `json:"oid"`
		Name  string   `json:"name"`
		Items []string `json:"items"`
	}) bool {
		return e.OID == "1.3.6.1.4.1.55555.1" && slices.Equal(e.Items, []string{"hello envark"})
	}) {
		t.Fatalf("the unclassified extension is missing: %+v", leaf.Extensions)
	}
	if !in.Details.ChainComplete || in.Details.ChainLength != 1 || in.Details.PrivateKey == nil || in.Details.PrivateKey.Algorithm != "RSA 2048" {
		t.Fatalf("details = %+v", in.Details)
	}
	var list certListView
	list = certsCall[certListView](alice, "GET", o+"/certs", nil)
	if len(list.Certificates) != 0 || !slices.Equal(list.ReminderDays, []int{30, 14, 7, 1}) {
		t.Fatalf("inspecting saved something: %+v", list)
	}

	// A chain without its root is incomplete and names the missing issuer.
	chainLeaf, chainKey := p.leaf("api.example.com", days(200))
	chainPEM := certsPEM(t, []*x509.Certificate{chainLeaf, p.inter}, nil)
	keyPEM := certsPEM(t, nil, chainKey)
	in = certsCall[certInspectionView](alice, "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": chainPEM, "key_file": keyPEM})
	if in.Details.ChainComplete || in.Details.ChainLength != 2 || in.Details.MissingIssuer == nil ||
		in.Details.MissingIssuer.Text != "CN=EnvArk IT Root, O=EnvArk IT, C=CN" || in.Details.PrivateKey == nil {
		t.Fatalf("chain details = %+v", in.Details)
	}
	// With the root it is complete, whatever the order of the upload.
	in = certsCall[certInspectionView](alice, "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": certsPEM(t, []*x509.Certificate{p.root, chainLeaf, p.inter}, nil)})
	if !in.Details.ChainComplete || in.Details.ChainLength != 3 || in.Details.Certificates[0].Subject.Text != "CN=api.example.com, O=Acme" {
		t.Fatalf("full chain details = %+v", in.Details)
	}

	// Upload errors name the field and the cause.
	otherKey := certsPEM(t, nil, certsECKey(t))
	certsExpectField(alice, 422, "body.key_file", "cert_key_mismatch", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": chainPEM, "key_file": otherKey})
	certsExpectField(alice, 422, "body.file", "cert_key_mismatch", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": append(slices.Clone(chainPEM), otherKey...)})
	certsExpectField(alice, 422, "body.key_file", "cert_key_present", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": selfPEM, "key_file": keyPEM})
	certsExpectField(alice, 422, "body.file", "cert_unreadable", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": []byte("not a certificate at all")})
	certsExpectField(alice, 422, "body.file", "cert_empty", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": []byte("  \n")})
	certsExpectField(alice, 422, "body.file", "file_too_large", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": bytes.Repeat([]byte("A"), pki.MaxFileSize+1)})
	//nolint:staticcheck // Legacy encrypted PEM keys are what OpenSSL 1.x writes.
	encBlock, err := x509.EncryptPEMBlock(rand.Reader, "EC PRIVATE KEY", func() []byte { b, _ := x509.MarshalECPrivateKey(chainKey); return b }(), []byte("key-pass"), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	encKey := pem.EncodeToMemory(encBlock)
	certsExpectField(alice, 422, "body.key_password", "cert_key_password_required", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": chainPEM, "key_file": encKey})
	certsExpectField(alice, 422, "body.key_password", "cert_key_password_incorrect", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": chainPEM, "key_file": encKey, "key_password": "wrong"})
	in = certsCall[certInspectionView](alice, "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": chainPEM, "key_file": encKey, "key_password": "key-pass"})

	// A PKCS#12 file with a password, holding the chain.
	p12Leaf, p12Key := p.leaf("pay.example.com", days(45))
	p12, err := pkcs12.Modern.Encode(p12Key, p12Leaf, []*x509.Certificate{p.inter, p.root}, "p12-pass")
	if err != nil {
		t.Fatal(err)
	}
	certsExpectField(alice, 422, "body.password", "cert_password_required", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": p12, "file_name": "pay.p12"})
	certsExpectField(alice, 422, "body.password", "cert_password_incorrect", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": p12, "password": "nope"})
	in = certsCall[certInspectionView](alice, "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": p12, "password": "p12-pass"})
	if in.SourceFormat != "pkcs12" || !in.Details.ChainComplete || in.Details.ChainLength != 3 || in.Details.PrivateKey == nil || in.Details.PrivateKey.Algorithm != "ECDSA P-256" {
		t.Fatalf("pkcs12 inspection = %+v", in)
	}

	// Uploads.
	expiredCert, expiredKey := p.leaf("old.example.com", time.Now().Add(-72*time.Hour))
	apnsKey := certsPEM(t, nil, certsECKey(t))
	var created certDetailView
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "web-leaf", "category": "web", "file": selfPEM, "file_name": `C:\certs\self.pem`}, &created)
	if created.Certificate.Version != 1 || created.Current.FileName != "self.pem" || created.Current.UploadedBy != "alice" || created.Current.Size != len(selfPEM) {
		t.Fatalf("created = %+v", created)
	}
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "chain-cert", "category": "client", "file": chainPEM, "key_file": keyPEM}, nil)
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "pay-p12", "category": "payment", "file": p12, "password": "p12-pass", "file_name": "pay.p12"}, nil)
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "old-cert", "category": "web", "file": certsPEM(t, []*x509.Certificate{expiredCert, p.inter, p.root}, expiredKey)}, nil)
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "apns-key", "category": "mobile", "file": apnsKey, "file_name": "AuthKey.p8"}, nil)
	certsExpectField(alice, 409, "body.name", "name_taken", "POST", o+"/projects/web/certs", map[string]any{"name": "web-leaf", "category": "web", "file": selfPEM})
	certsExpectField(alice, 422, "body.name", "invalid_name", "POST", o+"/projects/web/certs", map[string]any{"name": "Web Leaf", "category": "web", "file": selfPEM})
	certsExpectField(alice, 422, "body.name", "invalid_name", "POST", o+"/projects/web/certs", map[string]any{"name": strings.Repeat("a", 64), "category": "web", "file": selfPEM})
	certsExpectField(alice, 422, "body.name", "invalid_name", "POST", o+"/projects/web/certs", map[string]any{"name": "", "category": "web", "file": selfPEM})
	certsExpectField(alice, 422, "body.password", "cert_password_required", "POST", o+"/projects/web/certs", map[string]any{"name": "bad-p12", "category": "mobile", "file": p12})

	// The list: nearest expiry first, no expiry last, with the expiry marks.
	list = certsCall[certListView](alice, "GET", o+"/certs", nil)
	var order []string
	for _, c := range list.Certificates {
		order = append(order, fmt.Sprintf("%s:%s:%d", c.Name, c.Status, c.DaysLeft))
	}
	if got := strings.Join(order, " "); got != "old-cert:expired:0 web-leaf:expiring:10 pay-p12:valid:45 chain-cert:valid:200 apns-key:none:0" {
		t.Fatalf("list = %s", got)
	}
	if c, _ := list.find("apns-key"); c.NotAfter != nil || c.SourceFormat != "pkcs8" || !c.HasPrivateKey || c.ChainComplete != nil || c.Subject != "" {
		t.Fatalf("key-only row = %+v", c)
	}
	if c, _ := list.find("chain-cert"); c.ChainComplete == nil || *c.ChainComplete || !c.HasPrivateKey || c.Category != "client" || c.Subject != "CN=api.example.com, O=Acme" {
		t.Fatalf("chain row = %+v", c)
	}

	// The detail: every point that passed before the upload is skipped, the
	// most recent one is about to be sent.
	var detail certDetailView
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/web-leaf", nil)
	if got := detail.states(); got != "30:skipped 14:pending 7:scheduled 1:scheduled" {
		t.Fatalf("web-leaf reminders = %s", got)
	}
	if !slices.Equal(detail.Formats, []string{"pem", "pkcs12", "jks", "base64"}) || len(detail.Versions) != 1 {
		t.Fatalf("web-leaf detail = %+v", detail)
	}
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/old-cert", nil)
	if detail.Certificate.Status != "expired" || detail.states() != "30:skipped 14:skipped 7:skipped 1:skipped" {
		t.Fatalf("old-cert = %s %s", detail.Certificate.Status, detail.states())
	}
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/apns-key", nil)
	if len(detail.Reminders) != 0 || !slices.Equal(detail.Formats, []string{"pem", "base64"}) || detail.Certificate.Status != "none" {
		t.Fatalf("apns-key detail = %+v", detail)
	}
	alice.expect(http.StatusNotFound, "not_found", "GET", o+"/projects/web/certs/nope", nil)

	// Members: bob may view certificates only, carol has no certificate permission.
	viewer := certsRole(alice, o, "cert-viewer", map[string]string{"certificates.hosted": "view"})
	bob := certsMember(t, srv, alice, o, "bob", "bob@example.com", viewer)
	carol := certsMember(t, srv, alice, o, "carol", "carol@example.com")
	list = certsCall[certListView](bob, "GET", o+"/certs", nil)
	if len(list.Certificates) != 5 {
		t.Fatalf("bob sees %d certificates", len(list.Certificates))
	}
	detail = certsCall[certDetailView](bob, "GET", o+"/projects/web/certs/web-leaf", nil)
	bob.expect(http.StatusForbidden, "forbidden", "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": selfPEM})
	bob.expect(http.StatusForbidden, "forbidden", "POST", o+"/projects/web/certs", map[string]any{"name": "bobs", "category": "web", "file": selfPEM})
	bob.expect(http.StatusForbidden, "forbidden", "POST", o+"/projects/web/certs/web-leaf/versions", map[string]any{"file": selfPEM})
	bob.expect(http.StatusForbidden, "forbidden", "DELETE", o+"/projects/web/certs/web-leaf", nil)
	// Without any grant the list is empty and the certificates are not found.
	if list = certsCall[certListView](carol, "GET", o+"/certs", nil); len(list.Certificates) != 0 {
		t.Fatalf("carol sees %d certificates", len(list.Certificates))
	}
	carol.expect(http.StatusNotFound, "not_found", "GET", o+"/projects/web/certs/web-leaf", nil)
	carol.expect(http.StatusNotFound, "not_found", "POST", o+"/projects/web/certs/web-leaf/export", map[string]any{"format": "pem"})

	// Exports with the private key for alice, without it for bob.
	var ex certExportView
	ex = certsCall[certExportView](alice, "POST", o+"/projects/web/certs/web-leaf/export", map[string]any{"format": "pem"})
	certs, key := certsReadPEM(t, ex.Content)
	if ex.FileName != "web-leaf.pem" || !ex.PrivateKey || len(certs) != 1 || !certs[0].Equal(self) || !rsaKey.Equal(key) {
		t.Fatalf("pem export = %s %v %d certs", ex.FileName, ex.PrivateKey, len(certs))
	}
	pemContent := ex.Content
	ex = certsCall[certExportView](alice, "POST", o+"/projects/web/certs/web-leaf/export", map[string]any{"format": "base64"})
	if decoded, err := base64.StdEncoding.DecodeString(string(ex.Content)); err != nil || !bytes.Equal(decoded, pemContent) || ex.FileName != "web-leaf.txt" {
		t.Fatalf("base64 export %s does not decode to the PEM export: %v", ex.FileName, err)
	}
	certsExpectField(alice, 422, "body.password", "export_password_required", "POST", o+"/projects/web/certs/pay-p12/export", map[string]any{"format": "pkcs12"})
	certsExpectField(alice, 422, "body.password", "export_password_too_short", "POST", o+"/projects/web/certs/pay-p12/export", map[string]any{"format": "jks", "password": "12345"})
	ex = certsCall[certExportView](alice, "POST", o+"/projects/web/certs/pay-p12/export", map[string]any{"format": "pkcs12", "password": "export-pw"})
	gotKey, gotLeaf, gotCAs, err := pkcs12.DecodeChain(ex.Content, "export-pw")
	if err != nil || ex.FileName != "pay-p12.p12" || !gotLeaf.Equal(p12Leaf) || !p12Key.Equal(gotKey) || len(gotCAs) != 2 {
		t.Fatalf("pkcs12 export %s: %v, %d CAs", ex.FileName, err, len(gotCAs))
	}
	ex = certsCall[certExportView](alice, "POST", o+"/projects/web/certs/chain-cert/export", map[string]any{"format": "jks", "password": "export-pw"})
	ks := keystore.New()
	if err := ks.Load(bytes.NewReader(ex.Content), []byte("export-pw")); err != nil {
		t.Fatalf("jks export: %v", err)
	}
	entry, err := ks.GetPrivateKeyEntry("chain-cert", []byte("export-pw"))
	if err != nil || len(entry.CertificateChain) != 2 || !bytes.Equal(entry.CertificateChain[0].Content, chainLeaf.Raw) {
		t.Fatalf("jks key entry: %v, aliases %v", err, ks.Aliases())
	}
	if k, err := x509.ParsePKCS8PrivateKey(entry.PrivateKey); err != nil || !chainKey.Equal(k) {
		t.Fatalf("jks key: %v", err)
	}

	// Exports read back as uploads: a JKS keeps its alias; DER and the Base64
	// text of a PKCS#12, as kept in CI variables, are recognized.
	detail = certsCall[certDetailView](alice, "POST", o+"/projects/web/certs", map[string]any{"name": "chain-jks", "category": "mobile", "file": ex.Content, "password": "export-pw", "file_name": "chain.jks"})
	if detail.Certificate.SourceFormat != "jks" || detail.Details.Alias != "chain-cert" || !detail.Certificate.HasPrivateKey || detail.Details.ChainLength != 2 {
		t.Fatalf("jks upload = %+v %+v", detail.Certificate, detail.Details)
	}
	ex = certsCall[certExportView](alice, "POST", o+"/projects/web/certs/chain-jks/export", map[string]any{"format": "jks", "password": "export-pw"})
	ks = keystore.New()
	if err := ks.Load(bytes.NewReader(ex.Content), []byte("export-pw")); err != nil || !ks.IsPrivateKeyEntry("chain-cert") {
		t.Fatalf("jks re-export: %v, aliases %v", err, ks.Aliases())
	}
	in = certsCall[certInspectionView](alice, "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": self.Raw})
	if in.SourceFormat != "der" || in.Details.PrivateKey != nil || len(in.Details.Certificates) != 1 {
		t.Fatalf("der inspection = %+v", in)
	}
	in = certsCall[certInspectionView](alice, "POST", o+"/projects/web/inspect-certificate", map[string]any{"file": []byte(base64.StdEncoding.EncodeToString(p12)), "password": "p12-pass"})
	if in.SourceFormat != "pkcs12" || in.Details.PrivateKey == nil {
		t.Fatalf("base64 pkcs12 inspection = %+v", in)
	}

	ex = certsCall[certExportView](bob, "POST", o+"/projects/web/certs/web-leaf/export", map[string]any{"format": "pem"})
	certs, key = certsReadPEM(t, ex.Content)
	if ex.PrivateKey || key != nil || len(certs) != 1 {
		t.Fatalf("bob's export has a key: %v %v", ex.PrivateKey, key != nil)
	}
	ex = certsCall[certExportView](bob, "POST", o+"/projects/web/certs/pay-p12/export", map[string]any{"format": "pkcs12", "password": "export-pw"})
	if trust, err := pkcs12.DecodeTrustStore(ex.Content, "export-pw"); err != nil || len(trust) != 3 || ex.PrivateKey {
		t.Fatalf("bob's pkcs12 export: %v, %d certificates", err, len(trust))
	}
	ex = certsCall[certExportView](bob, "POST", o+"/projects/web/certs/chain-cert/export", map[string]any{"format": "jks", "password": "export-pw"})
	ks = keystore.New()
	if err := ks.Load(bytes.NewReader(ex.Content), []byte("export-pw")); err != nil || slices.ContainsFunc(ks.Aliases(), ks.IsPrivateKeyEntry) || len(ks.Aliases()) != 2 {
		t.Fatalf("bob's jks export: %v, aliases %v", err, ks.Aliases())
	}

	// A key without certificate: PEM or Base64, and only for those who may have the key.
	certsExpectField(alice, 422, "body.format", "format_unavailable", "POST", o+"/projects/web/certs/apns-key/export", map[string]any{"format": "pkcs12", "password": "export-pw"})
	ex = certsCall[certExportView](alice, "POST", o+"/projects/web/certs/apns-key/export", map[string]any{"format": "pem"})
	if certs, key := certsReadPEM(t, ex.Content); len(certs) != 0 || key == nil || !ex.PrivateKey {
		t.Fatalf("apns-key export: %d certs, key %v", len(certs), key != nil)
	}
	bob.expect(http.StatusForbidden, "forbidden", "POST", o+"/projects/web/certs/apns-key/export", map[string]any{"format": "pem"})

	// A new version replaces the current one; the old one stays downloadable.
	renewed := p.sign(&x509.Certificate{
		Subject: pkix.Name{CommonName: "self.example.com"}, DNSNames: []string{"self.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: days(300),
	}, nil, &rsaKey.PublicKey, rsaKey)
	detail = certsCall[certDetailView](alice, "POST", o+"/projects/web/certs/web-leaf/versions", map[string]any{"file": certsPEM(t, []*x509.Certificate{renewed}, rsaKey), "file_name": "renewed.pem"})
	if detail.Certificate.Version != 2 || detail.Certificate.Status != "valid" || detail.Certificate.DaysLeft != 300 ||
		len(detail.Versions) != 2 || detail.Versions[0].Version != 2 || detail.Versions[1].Version != 1 || detail.Versions[1].Status != "expiring" ||
		detail.states() != "30:scheduled 14:scheduled 7:scheduled 1:scheduled" {
		t.Fatalf("after a new version: %+v %s", detail.Certificate, detail.states())
	}
	ex = certsCall[certExportView](alice, "POST", o+"/projects/web/certs/web-leaf/export", map[string]any{"format": "pem", "version": 1})
	if certs, _ := certsReadPEM(t, ex.Content); ex.FileName != "web-leaf-v1.pem" || len(certs) != 1 || !certs[0].Equal(self) {
		t.Fatalf("version 1 export = %s", ex.FileName)
	}
	alice.expect(http.StatusNotFound, "not_found", "POST", o+"/projects/web/certs/web-leaf/export", map[string]any{"format": "pem", "version": 9})
	alice.expect(http.StatusNotFound, "not_found", "POST", o+"/projects/web/certs/nope/versions", map[string]any{"file": selfPEM})
	certsExpectField(alice, 422, "body.file", "cert_unreadable", "POST", o+"/projects/web/certs/web-leaf/versions", map[string]any{"file": []byte("garbage")})

	// Deleting takes every version and the key with it.
	alice.must("DELETE", o+"/projects/web/certs/chain-cert", nil, nil)
	alice.expect(http.StatusNotFound, "not_found", "GET", o+"/projects/web/certs/chain-cert", nil)
	alice.expect(http.StatusNotFound, "not_found", "DELETE", o+"/projects/web/certs/chain-cert", nil)
	var left int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from certificate_versions v join certificates c on c.id = v.certificate_id where c.name = 'chain-cert'").Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d versions of a deleted certificate remain: %v", left, err)
	}
	list = certsCall[certListView](alice, "GET", o+"/certs", nil)
	if _, ok := list.find("chain-cert"); ok || len(list.Certificates) != 5 {
		t.Fatalf("list after delete = %+v", list)
	}

	// Private keys are stored sealed, never in plain text.
	var leaked int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from certificate_versions where position('PRIVATE KEY'::bytea in ciphertext) > 0 or details::text like '%PRIVATE KEY%'").Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("%d versions hold a readable private key: %v", leaked, err)
	}

	// Every action is audited, downloads with whether they held the key.
	audited := func(action string) []map[string]any {
		var ev certAuditView
		alice.must("GET", o+"/audit?action="+action, nil, &ev)
		out := []map[string]any{}
		for _, e := range ev.Events {
			var m map[string]any
			_ = json.Unmarshal(e.Detail, &m)
			m["actor"], m["resource"] = e.Actor, e.Resource
			out = append(out, m)
		}
		return out
	}
	if got := audited("cert.create"); len(got) != 6 {
		t.Fatalf("cert.create events = %v", got)
	} else if last := got[len(got)-1]; last["resource"] != "web/web-leaf" || last["format"] != "pem" || last["private_key"] != true || last["category"] != "web" || last["actor"] != "alice" {
		t.Fatalf("first cert.create = %v", last)
	}
	if got := audited("cert.version"); len(got) != 1 || got[0]["resource"] != "web/web-leaf" || got[0]["version"] != float64(2) {
		t.Fatalf("cert.version events = %v", got)
	}
	if got := audited("cert.delete"); len(got) != 1 || got[0]["resource"] != "web/chain-cert" || got[0]["versions"] != float64(1) {
		t.Fatalf("cert.delete events = %v", got)
	}
	exports := audited("cert.export")
	var withKey, withoutKey int
	for _, e := range exports {
		switch {
		case e["private_key"] == true && e["actor"] == "alice":
			withKey++
		case e["private_key"] == false && e["actor"] == "bob":
			withoutKey++
		default:
			t.Fatalf("export event = %v", e)
		}
	}
	// alice: pem, base64, pkcs12, jks twice, apns pem, version 1; bob: pem, pkcs12, jks.
	if withKey != 7 || withoutKey != 3 {
		t.Fatalf("export events: %d with key, %d without", withKey, withoutKey)
	}
}

// Webhook receiver and SMTP server ---------------------------------------------

type certsHookCall struct {
	Event, Delivery, Signature string
	Body                       []byte
}

// certsHooks records the requests of a webhook receiver and answers them
// with a status that the test can change.
type certsHooks struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []certsHookCall
	status int
}

func startCertsHooks(t *testing.T, status int) *certsHooks {
	h := &certsHooks{status: status}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.calls = append(h.calls, certsHookCall{
			Event: r.Header.Get(notify.HeaderEvent), Delivery: r.Header.Get(notify.HeaderDelivery),
			Signature: r.Header.Get(notify.HeaderSignature), Body: body,
		})
		status := h.status
		h.mu.Unlock()
		w.WriteHeader(status)
		if status >= 300 {
			_, _ = w.Write([]byte("bot is down"))
		}
	}))
	t.Cleanup(h.Close)
	return h
}

// take returns the requests received since the last call.
func (h *certsHooks) take() []certsHookCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.calls
	h.calls = nil
	return out
}

func (h *certsHooks) answer(status int) {
	h.mu.Lock()
	h.status = status
	h.mu.Unlock()
}

// certsSigned checks a signature header the way a receiver would, without
// the server's own code: "sha256=" and the hex HMAC-SHA256 of the body.
func certsSigned(secret string, body []byte, header string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return header == "sha256="+hex.EncodeToString(mac.Sum(nil))
}

type certsMail struct {
	From string
	To   []string
	Data string
}

// certsSMTP is a minimal SMTP server without TLS. With a user it refuses
// mail before a successful login. It accepts CRAM-MD5, the mechanism go-mail
// picks on unencrypted connections, and can advertise other mechanisms
// (which it then refuses) to show what clients pick.
type certsSMTP struct {
	ln        net.Listener
	user, pw  string
	mechs     string
	mu        sync.Mutex
	mails     []certsMail
	authFails int
}

func startCertsSMTP(t *testing.T, user, pw string, mechs ...string) *certsSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &certsSMTP{ln: ln, user: user, pw: pw, mechs: "CRAM-MD5"}
	if len(mechs) > 0 {
		s.mechs = strings.Join(mechs, " ")
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *certsSMTP) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *certsSMTP) take() []certsMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.mails
	s.mails = nil
	return out
}

func (s *certsSMTP) failures() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authFails
}

func (s *certsSMTP) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(conn)
	reply := func(lines ...string) {
		for _, l := range lines {
			_, _ = fmt.Fprintf(conn, "%s\r\n", l)
		}
	}
	addr := func(s string) string {
		if i, j := strings.Index(s, "<"), strings.Index(s, ">"); i >= 0 && j > i {
			return s[i+1 : j]
		}
		return strings.TrimSpace(s)
	}
	reply("220 fake.test ESMTP")
	var m certsMail
	authed := s.user == ""
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			if s.user != "" {
				reply("250-fake.test", "250-AUTH "+s.mechs, "250 8BITMIME")
			} else {
				reply("250-fake.test", "250 8BITMIME")
			}
		case cmd == "AUTH CRAM-MD5":
			const challenge = "<1896.697170952@fake.test>"
			reply("334 " + base64.StdEncoding.EncodeToString([]byte(challenge)))
			resp, err := r.ReadString('\n')
			if err != nil {
				return
			}
			got, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(resp))
			mac := hmac.New(md5.New, []byte(s.pw))
			mac.Write([]byte(challenge))
			if string(got) == s.user+" "+hex.EncodeToString(mac.Sum(nil)) {
				authed = true
				reply("235 2.7.0 Authentication successful")
			} else {
				s.mu.Lock()
				s.authFails++
				s.mu.Unlock()
				reply("535 5.7.8 Authentication credentials invalid")
			}
		case strings.HasPrefix(cmd, "AUTH "):
			// Other mechanisms would carry the password in the clear.
			s.mu.Lock()
			s.authFails++
			s.mu.Unlock()
			reply("504 5.5.4 Mechanism not accepted")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			if !authed {
				reply("530 5.7.0 Authentication required")
				continue
			}
			m = certsMail{From: addr(line[len("MAIL FROM:"):])}
			reply("250 2.1.0 Ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			m.To = append(m.To, addr(line[len("RCPT TO:"):]))
			reply("250 2.1.5 Ok")
		case cmd == "DATA":
			reply("354 End data with <CR><LF>.<CR><LF>")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(l, "\r\n") == "." {
					break
				}
				data.WriteString(strings.TrimPrefix(l, "."))
			}
			m.Data = data.String()
			s.mu.Lock()
			s.mails = append(s.mails, m)
			s.mu.Unlock()
			reply("250 2.0.0 Ok: queued")
		case cmd == "RSET":
			m = certsMail{}
			reply("250 2.0.0 Ok")
		case cmd == "NOOP":
			reply("250 2.0.0 Ok")
		case cmd == "QUIT":
			reply("221 2.0.0 Bye")
			return
		default:
			reply("502 5.5.2 Command not recognized")
		}
	}
}

// certsSubject decodes the Subject header of a mail.
func certsSubject(t *testing.T, m certsMail) string {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(m.Data))
	if err != nil {
		t.Fatalf("%v:\n%s", err, m.Data)
	}
	s, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// certsRecipients lists the recipients of the mails, sorted.
func certsRecipients(mails []certsMail) []string {
	var out []string
	for _, m := range mails {
		out = append(out, m.To...)
	}
	slices.Sort(out)
	return out
}

// certsSetEmail gives a user an email address. The first administrator is
// created without one and no endpoint changes it.
func certsSetEmail(t *testing.T, d Deps, user, email string) {
	t.Helper()
	if _, err := d.DB.Pool.Exec(context.Background(), "update users set email = $1 where username = $2", email, user); err != nil {
		t.Fatal(err)
	}
}

// Expiry reminders --------------------------------------------------------------

type orgSettingsView struct {
	ExpiryReminders *struct {
		Value    []int `json:"value"`
		Default  []int `json:"default"`
		Editable bool  `json:"editable"`
	} `json:"expiry_reminders"`
	ExpiryWebhooks *struct {
		Value []struct {
			ID        string `json:"id"`
			URL       string `json:"url"`
			HasSecret bool   `json:"has_secret"`
		} `json:"value"`
		Editable bool `json:"editable"`
	} `json:"expiry_webhooks"`
}

type certsReminderBody struct {
	Event string `json:"event"`
	Org   struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"org"`
	Certificate struct {
		ID      string `json:"id"`
		Project string `json:"project"`
		Name    string `json:"name"`
		Subject string `json:"subject"`
		Version int    `json:"version"`
	} `json:"certificate"`
	ExpiresAt    time.Time `json:"expires_at"`
	DaysLeft     int       `json:"days_left"`
	ReminderDays int       `json:"reminder_days"`
	URL          string    `json:"url"`
}

func TestIntegrationCertsReminders(t *testing.T) {
	t.Parallel()
	srv, d, alice, o := certsSetup(t)
	ctx := context.Background()
	org := strings.TrimPrefix(o, "/orgs/")
	p := newCertsPKI(t)

	// Who gets reminder email: those who may change certificates, are active and have an email.
	certsSetEmail(t, d, "alice", "alice@example.com")
	editor := certsRole(alice, o, "cert-editor", map[string]string{"certificates.hosted": "edit"})
	viewer := certsRole(alice, o, "cert-viewer", map[string]string{"certificates.hosted": "view"})
	certsMember(t, srv, alice, o, "dave", "dave@example.com", "org_admin")
	bob := certsMember(t, srv, alice, o, "bob", "bob@example.com", viewer)
	certsMember(t, srv, alice, o, "erin", "erin@example.com", editor)
	certsMember(t, srv, alice, o, "frank", "", editor)
	carol := certsMember(t, srv, alice, o, "carol", "carol@example.com")
	alice.must("POST", o+"/members/erin/disable", nil, nil)
	// gina may manage soon through a path policy, hank only views every certificate of web.
	ginaID, _ := addUser(srv, alice, org, "gina")
	hankID, _ := addUser(srv, alice, org, "hank")

	// Reminder points: defaults, validation, sorting, reset.
	var st orgSettingsView
	st = certsCall[orgSettingsView](alice, "GET", o+"/settings", nil)
	if st.ExpiryReminders == nil || !slices.Equal(st.ExpiryReminders.Value, []int{30, 14, 7, 1}) || !slices.Equal(st.ExpiryReminders.Default, []int{30, 14, 7, 1}) ||
		!st.ExpiryReminders.Editable || st.ExpiryWebhooks == nil || len(st.ExpiryWebhooks.Value) != 0 || !st.ExpiryWebhooks.Editable {
		t.Fatalf("default settings = %+v", st)
	}
	var bobSettings orgSettingsView
	bob.must("GET", o+"/settings", nil, &bobSettings)
	if bobSettings.ExpiryReminders != nil || bobSettings.ExpiryWebhooks != nil {
		t.Fatalf("bob sees the reminder settings: %+v", bobSettings)
	}
	bob.expect(http.StatusForbidden, "forbidden", "PATCH", o+"/settings", map[string]any{"expiry_reminders": []int{10}})
	certsExpectField(alice, 422, "body.expiry_reminders[1]", "out_of_range", "PATCH", o+"/settings", map[string]any{"expiry_reminders": []int{10, 0}})
	certsExpectField(alice, 422, "body.expiry_reminders[0]", "out_of_range", "PATCH", o+"/settings", map[string]any{"expiry_reminders": []int{366}})
	st = certsCall[orgSettingsView](alice, "PATCH", o+"/settings", map[string]any{"expiry_reminders": []int{5, 60, 60, 20}})
	if !slices.Equal(st.ExpiryReminders.Value, []int{60, 20, 5}) {
		t.Fatalf("stored points = %v", st.ExpiryReminders.Value)
	}
	var list certListView
	list = certsCall[certListView](alice, "GET", o+"/certs", nil)
	if !slices.Equal(list.ReminderDays, []int{60, 20, 5}) {
		t.Fatalf("list points = %v", list.ReminderDays)
	}

	// Certificates: one in the default 14-day window, one past 30 days, one expired, a key only.
	soonCert, soonKey := p.leaf("soon.example.com", days(10))
	midCert, midKey := p.leaf("mid.example.com", days(45))
	oldCert, oldKey := p.leaf("old.example.com", time.Now().Add(-time.Hour))
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "soon", "category": "web", "file": certsPEM(t, []*x509.Certificate{soonCert, p.inter}, soonKey)}, nil)
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "mid", "category": "web", "file": certsPEM(t, []*x509.Certificate{midCert}, midKey)}, nil)
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "old", "category": "web", "file": certsPEM(t, []*x509.Certificate{oldCert}, oldKey)}, nil)
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "apns", "category": "mobile", "file": certsPEM(t, nil, certsECKey(t))}, nil)
	for who, grant := range map[string][]string{ginaID: {"cert:soon", "manage"}, hankID: {"cert:*", "view"}} {
		alice.must("POST", o+"/policies", map[string]any{
			"subject_type": "user", "subject_id": who, "project": "web", "scope": grant[0], "actions": grant[1:],
		}, nil)
	}

	// With 60 days as the earliest point, both future certificates are expiring.
	expiring := func(c *client) []string {
		c.t.Helper()
		var l certListView
		c.must("GET", o+"/certs", nil, &l)
		var out []string
		for _, x := range l.Certificates {
			if x.Status == "expiring" {
				out = append(out, x.Name)
			}
		}
		return out
	}
	if got := expiring(alice); !slices.Equal(got, []string{"soon", "mid"}) {
		t.Fatalf("expiring with 60 days = %v", got)
	}
	var detail certDetailView
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/mid", nil)
	if got := detail.states(); got != "60:pending 20:scheduled 5:scheduled" {
		t.Fatalf("mid with 60/20/5 = %s", got)
	}
	st = certsCall[orgSettingsView](alice, "PATCH", o+"/settings", map[string]any{"reset": []string{"expiry_reminders"}})
	if !slices.Equal(st.ExpiryReminders.Value, []int{30, 14, 7, 1}) {
		t.Fatalf("after reset = %v", st.ExpiryReminders.Value)
	}
	// The console notice counts what the list marks expiring, for whoever may see certificates.
	if got := expiring(bob); !slices.Equal(got, []string{"soon"}) {
		t.Fatalf("expiring with the defaults = %v", got)
	}
	if got := expiring(carol); len(got) != 0 {
		t.Fatalf("carol sees expiring %v", got)
	}

	// Webhooks: secrets are write-only, addresses are checked, ten at most.
	hooks := startCertsHooks(t, http.StatusNoContent)
	broken := startCertsHooks(t, http.StatusBadGateway)
	status, raw := certsRaw(alice, "PATCH", o+"/settings", map[string]any{"expiry_webhooks": []map[string]any{
		{"url": hooks.URL + "/envark", "secret": "s3cret-hook"}, {"url": broken.URL},
	}})
	if status != http.StatusOK || bytes.Contains(raw, []byte("s3cret-hook")) {
		t.Fatalf("saving webhooks: %d %s", status, raw)
	}
	st = orgSettingsView{}
	_ = json.Unmarshal(raw, &st)
	if len(st.ExpiryWebhooks.Value) != 2 || !st.ExpiryWebhooks.Value[0].HasSecret || st.ExpiryWebhooks.Value[1].HasSecret {
		t.Fatalf("webhooks = %+v", st.ExpiryWebhooks)
	}
	hookID, brokenID := st.ExpiryWebhooks.Value[0].ID, st.ExpiryWebhooks.Value[1].ID
	if _, raw := certsRaw(alice, "GET", o+"/settings", nil); bytes.Contains(raw, []byte("s3cret-hook")) {
		t.Fatal("the webhook secret came back")
	}
	var leaked int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from orgs where settings::text like '%s3cret-hook%'").Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("the webhook secret is stored in plain text: %v", err)
	}
	certsExpectField(alice, 422, "body.expiry_webhooks[0].url", "invalid_url", "PATCH", o+"/settings", map[string]any{"expiry_webhooks": []map[string]any{{"url": "ftp://bot.example.com"}}})
	certsExpectField(alice, 422, "body.expiry_webhooks[1].url", "invalid_url", "PATCH", o+"/settings", map[string]any{"expiry_webhooks": []map[string]any{{"url": hooks.URL}, {"url": "https://user:pw@bot.example.com"}}})
	eleven := make([]map[string]any, 11)
	for i := range eleven {
		eleven[i] = map[string]any{"url": fmt.Sprintf("https://bot%d.example.com", i)}
	}
	certsExpectField(alice, 422, "body.expiry_webhooks", "too_many", "PATCH", o+"/settings", map[string]any{"expiry_webhooks": eleven})
	// Keeping a webhook by id keeps its secret.
	st = certsCall[orgSettingsView](alice, "PATCH", o+"/settings", map[string]any{"expiry_webhooks": []map[string]any{
		{"id": hookID, "url": hooks.URL + "/envark"}, {"id": brokenID, "url": broken.URL},
	}})
	if st.ExpiryWebhooks.Value[0].ID != hookID || !st.ExpiryWebhooks.Value[0].HasSecret {
		t.Fatalf("webhooks after keeping = %+v", st.ExpiryWebhooks)
	}

	// The test button signs with the saved secret, or with one being edited.
	alice.must("POST", o+"/settings/expiry-webhooks/test", map[string]any{"url": hooks.URL + "/envark", "id": hookID}, nil)
	calls := hooks.take()
	if len(calls) != 1 || calls[0].Event != "test" || calls[0].Delivery == "" || !certsSigned("s3cret-hook", calls[0].Body, calls[0].Signature) {
		t.Fatalf("test delivery = %+v", calls)
	}
	var testEvent struct {
		Event string `json:"event"`
		Org   struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		} `json:"org"`
	}
	if err := json.Unmarshal(calls[0].Body, &testEvent); err != nil || testEvent.Event != "test" || testEvent.Org.Slug != org || testEvent.Org.Name != "Acme" {
		t.Fatalf("test event = %s", calls[0].Body)
	}
	alice.must("POST", o+"/settings/expiry-webhooks/test", map[string]any{"url": hooks.URL + "/envark", "id": hookID, "secret": "edited"}, nil)
	if calls := hooks.take(); len(calls) != 1 || !certsSigned("edited", calls[0].Body, calls[0].Signature) {
		t.Fatalf("test with an edited secret = %+v", calls)
	}
	alice.must("POST", o+"/settings/expiry-webhooks/test", map[string]any{"url": hooks.URL + "/new"}, nil)
	if calls := hooks.take(); len(calls) != 1 || calls[0].Signature != "" {
		t.Fatalf("test without a secret = %+v", calls)
	}
	certsExpectField(alice, 422, "body.url", "webhook_failed", "POST", o+"/settings/expiry-webhooks/test", map[string]any{"url": broken.URL})
	if !strings.Contains(alice.lastError, "502") {
		t.Fatalf("the failure does not say why: %s", alice.lastError)
	}
	certsExpectField(alice, 422, "body.url", "invalid_url", "POST", o+"/settings/expiry-webhooks/test", map[string]any{"url": "mailto:ops@example.com"})
	bob.expect(http.StatusForbidden, "forbidden", "POST", o+"/settings/expiry-webhooks/test", map[string]any{"url": hooks.URL})
	broken.take()

	// Email through the instance's SMTP server.
	smtp := startCertsSMTP(t, "", "")
	alice.must("PUT", "/instance/mail", map[string]any{"host": "127.0.0.1", "port": smtp.port(), "security": "none", "from": "EnvArk <envark@example.com>"}, nil)

	sched := &pki.Scheduler{DB: d.DB, Keys: d.Keys, Log: d.Log, PublicURL: "https://envark.example.com/"}
	sched.Channels = pki.DefaultChannels(d.DB, d.Keys)
	alice.must("PUT", "/me/language", map[string]string{"language": "zh-CN"}, nil)
	run := func(at time.Time) {
		t.Helper()
		if err := sched.Scan(ctx, at); err != nil {
			t.Fatal(err)
		}
		// Deliveries are due from the database clock, which may run a little ahead.
		if err := sched.Deliver(ctx, at.Add(5*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now()
	run(t0)

	// soon reached 14 days (30 passed before the upload); the others reached nothing.
	calls = hooks.take()
	if len(calls) != 1 {
		t.Fatalf("%d reminder webhooks, want 1", len(calls))
	}
	c := calls[0]
	var ev certsReminderBody
	if err := json.Unmarshal(c.Body, &ev); err != nil {
		t.Fatal(err)
	}
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/soon", nil)
	if c.Event != "certificate.expiring" || !certsSigned("s3cret-hook", c.Body, c.Signature) || c.Delivery != detail.Certificate.ID+":v1:14" ||
		ev.Event != "certificate.expiring" || ev.Org.Slug != org || ev.Certificate.Name != "soon" || ev.Certificate.ID != detail.Certificate.ID ||
		ev.Certificate.Version != 1 || ev.DaysLeft != 10 || ev.ReminderDays != 14 || ev.Certificate.Subject != "CN=soon.example.com, O=Acme" ||
		ev.Certificate.Project != "web" || ev.URL != "https://envark.example.com/o/"+org+"/certs/web/soon" || !ev.ExpiresAt.Equal(soonCert.NotAfter) {
		t.Fatalf("reminder webhook %+v\n%s", c, c.Body)
	}
	brokenCalls := broken.take()
	if len(brokenCalls) != 1 || brokenCalls[0].Delivery != c.Delivery || brokenCalls[0].Signature != "" {
		t.Fatalf("broken webhook calls = %+v", brokenCalls)
	}
	mails := smtp.take()
	if got := certsRecipients(mails); !slices.Equal(got, []string{"alice@example.com", "dave@example.com", "gina@example.com"}) {
		t.Fatalf("reminder email went to %v", got)
	}
	// Everyone reads it in the language of their account.
	for _, m := range mails {
		want := "Certificate web/soon expires in 10 days"
		if slices.Contains(m.To, "alice@example.com") {
			want = "证书 web/soon 将在 10 天后到期"
		}
		if s := certsSubject(t, m); s != want || m.From != "envark@example.com" {
			t.Fatalf("reminder mail to %v from %s: %q", m.To, m.From, s)
		}
	}
	if got := detail.states(); got != "30:skipped 14:sent 7:scheduled 1:scheduled" {
		t.Fatalf("soon after the scan = %s", got)
	}
	// One webhook failed and waits for a retry; the other channels went out.
	if got := detail.delivered(14); got != "console=1/0/0 webhook=1/1/0 email=3/0/0" {
		t.Fatalf("soon deliveries = %s", got)
	}

	// Each point is sent once: scanning again sends nothing, and the failed
	// webhook waits its minute.
	run(t0.Add(40 * time.Second))
	if n := len(hooks.take()) + len(smtp.take()) + len(broken.take()); n != 0 {
		t.Fatalf("a second scan sent %d more reminders", n)
	}

	// The failed webhook is retried after 1, 5, 30 minutes and 2 hours with
	// the same delivery id, then given up.
	for _, after := range []time.Duration{2 * time.Minute, 10 * time.Minute, time.Hour, 4 * time.Hour, 10 * time.Hour} {
		if err := sched.Deliver(ctx, t0.Add(after)); err != nil {
			t.Fatal(err)
		}
	}
	brokenCalls = broken.take()
	if len(brokenCalls) != 4 {
		t.Fatalf("the failed webhook was retried %d times, want 4", len(brokenCalls))
	}
	for _, b := range brokenCalls {
		if b.Delivery != c.Delivery {
			t.Fatalf("retry delivery id %s, want %s", b.Delivery, c.Delivery)
		}
	}
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/soon", nil)
	if got := detail.delivered(14); got != "console=1/0/0 webhook=1/0/1 email=3/0/0" {
		t.Fatalf("soon deliveries after giving up = %s", got)
	}

	// Four days later soon reaches 7 days.
	broken.answer(http.StatusNoContent)
	run(t0.Add(4 * 24 * time.Hour))
	calls = hooks.take()
	if len(calls) != 1 || calls[0].Delivery != detail.Certificate.ID+":v1:7" {
		t.Fatalf("7-day reminder = %+v", calls)
	}
	if got := certsRecipients(smtp.take()); len(got) != 3 {
		t.Fatalf("7-day reminder email went to %v", got)
	}
	broken.take()

	// A new version recomputes the reminders: mid now expires in 12 days.
	renewed, renewedKey := p.leaf("mid.example.com", days(12))
	detail = certsCall[certDetailView](alice, "POST", o+"/projects/web/certs/mid/versions", map[string]any{"file": certsPEM(t, []*x509.Certificate{renewed}, renewedKey)})
	if got := detail.states(); got != "30:skipped 14:pending 7:scheduled 1:scheduled" {
		t.Fatalf("mid v2 = %s", got)
	}
	midID := detail.Certificate.ID

	// Email stops with the mail settings; the other channels go on.
	alice.must("DELETE", "/instance/mail", nil, nil)
	run(time.Now())
	calls = hooks.take()
	if len(calls) != 1 || calls[0].Delivery != midID+":v2:14" {
		t.Fatalf("mid v2 reminder = %+v", calls)
	}
	if mails := smtp.take(); len(mails) != 0 {
		t.Fatalf("%d mails without mail settings", len(mails))
	}
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/mid", nil)
	if got := detail.delivered(14); got != "console=1/0/0 webhook=2/0/0" {
		t.Fatalf("mid v2 deliveries = %s", got)
	}

	// Expired certificates and keys without a certificate are never reminded,
	// even after everything else expired.
	run(t0.Add(400 * 24 * time.Hour))
	var claimed []string
	rows, err := d.DB.Pool.Query(ctx, `select c.name || ':v' || v.version || ':' || r.days from certificate_reminders r
		join certificate_versions v on v.id = r.version_id join certificates c on c.id = v.certificate_id order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		claimed = append(claimed, s)
	}
	rows.Close()
	if got := strings.Join(claimed, " "); got != "mid:v2:14 soon:v1:14 soon:v1:7" {
		t.Fatalf("reminders sent = %s", got)
	}

	// Each reminder is audited as a system action.
	var events certAuditView
	events = certsCall[certAuditView](alice, "GET", o+"/audit?action=cert.expiry_reminder", nil)
	if len(events.Events) != 3 {
		t.Fatalf("%d cert.expiry_reminder events, want 3", len(events.Events))
	}
	for _, e := range events.Events {
		if e.ActorType != "system" || (e.Resource != "web/soon" && e.Resource != "web/mid") {
			t.Fatalf("reminder event = %+v", e)
		}
	}
	events = certsCall[certAuditView](alice, "GET", o+"/audit?action=settings.update", nil)
	if len(events.Events) < 4 {
		t.Fatalf("%d settings.update events", len(events.Events))
	}

	// The scheduler as the server starts it: default channels, a scan right
	// away, stopped with its context.
	runCert, runKey := p.leaf("run.example.com", days(3))
	alice.must("POST", o+"/projects/web/certs", map[string]any{"name": "run", "category": "web", "file": certsPEM(t, []*x509.Certificate{runCert}, runKey)}, nil)
	stop, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		(&pki.Scheduler{DB: d.DB, Keys: d.Keys, Log: d.Log}).Run(stop)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the scheduler did not stop with its context")
	}
	if err := sched.Deliver(ctx, time.Now().Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	detail = certsCall[certDetailView](alice, "GET", o+"/projects/web/certs/run", nil)
	if got := detail.delivered(7); got != "console=1/0/0 webhook=2/0/0" {
		t.Fatalf("run deliveries = %s (%s)", got, detail.states())
	}
	hooks.take()
	broken.take()

	// A certificate with sent reminders deletes with them.
	alice.must("DELETE", o+"/projects/web/certs/soon", nil, nil)
	var leftover int
	if err := d.DB.Pool.QueryRow(ctx, "select (select count(*) from certificate_reminders) + (select count(*) from certificate_reminder_deliveries d join certificate_versions v on v.id = d.version_id join certificates c on c.id = v.certificate_id where c.name = 'soon')").Scan(&leftover); err != nil || leftover != 2 {
		t.Fatalf("%d reminders left, want those of mid and run: %v", leftover, err)
	}
}

// Mail settings ---------------------------------------------------------------

type mailSettingsView struct {
	Configured  bool       `json:"configured"`
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	Security    string     `json:"security"`
	Username    string     `json:"username"`
	HasPassword bool       `json:"has_password"`
	From        string     `json:"from"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

func TestIntegrationCertsMailSettings(t *testing.T) {
	t.Parallel()
	srv, d, alice, o := certsSetup(t)
	ctx := context.Background()
	const password = "smtp-secret-pw"
	smtp := startCertsSMTP(t, "envark", password)
	settings := map[string]any{
		"host": "127.0.0.1", "port": smtp.port(), "security": "none", "username": "envark", "password": password,
		"from": "EnvArk <envark@example.com>",
	}

	// Instance administrators only, even organization administrators are refused.
	dave := certsMember(t, srv, alice, o, "dave", "dave@example.com", "org_admin")
	newClient(t, srv).expect(http.StatusUnauthorized, "unauthenticated", "GET", "/instance/mail", nil)
	dave.expect(http.StatusForbidden, "forbidden", "GET", "/instance/mail", nil)
	dave.expect(http.StatusForbidden, "forbidden", "PUT", "/instance/mail", settings)
	dave.expect(http.StatusForbidden, "forbidden", "POST", "/instance/mail/test", settings)
	dave.expect(http.StatusForbidden, "forbidden", "DELETE", "/instance/mail", nil)

	var m mailSettingsView
	m = certsCall[mailSettingsView](alice, "GET", "/instance/mail", nil)
	if m.Configured || m.Port != 587 || m.Security != "starttls" || m.HasPassword || m.Host != "" || m.UpdatedAt != nil {
		t.Fatalf("unconfigured mail = %+v", m)
	}

	with := func(k string, v any) map[string]any {
		out := map[string]any{}
		for key, val := range settings {
			out[key] = val
		}
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
		return out
	}
	certsExpectField(alice, 422, "body.host", "invalid_host", "PUT", "/instance/mail", with("host", "smtp example.com"))
	certsExpectField(alice, 422, "body.host", "invalid_host", "PUT", "/instance/mail", with("host", "smtp.example.com:25"))
	certsExpectField(alice, 422, "body.from", "invalid_email", "PUT", "/instance/mail", with("from", "nobody"))
	certsExpectField(alice, 422, "body.port", "invalid_port", "PUT", "/instance/mail", with("port", 70000))

	// The password is never sent back, and is stored sealed.
	status, raw := certsRaw(alice, "PUT", "/instance/mail", settings)
	if status != http.StatusOK || bytes.Contains(raw, []byte(password)) {
		t.Fatalf("saving mail: %d %s", status, raw)
	}
	m = mailSettingsView{}
	_ = json.Unmarshal(raw, &m)
	if !m.Configured || !m.HasPassword || m.Username != "envark" || m.Port != smtp.port() || m.Security != "none" || m.From != "EnvArk <envark@example.com>" || m.UpdatedAt == nil {
		t.Fatalf("saved mail = %+v", m)
	}
	if _, raw := certsRaw(alice, "GET", "/instance/mail", nil); bytes.Contains(raw, []byte(password)) {
		t.Fatal("the SMTP password came back")
	}
	var plain int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from instance where settings::text like '%' || $1 || '%'", password).Scan(&plain); err != nil || plain != 0 {
		t.Fatalf("the SMTP password is stored in plain text: %v", err)
	}

	// Test email goes to the administrator's own address.
	certsExpectField(alice, 422, "body", "no_email", "POST", "/instance/mail/test", settings)
	certsSetEmail(t, d, "alice", "alice@example.com")
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	certsExpectField(alice, 422, "body", "mail_send_failed", "POST", "/instance/mail/test", with("port", closedPort))
	certsExpectField(alice, 422, "body", "mail_send_failed", "POST", "/instance/mail/test", with("security", "starttls"))
	certsExpectField(alice, 422, "body", "mail_send_failed", "POST", "/instance/mail/test", with("password", "wrong password"))
	if strings.Contains(alice.lastError, "wrong password") {
		t.Fatalf("the failure shows the password: %s", alice.lastError)
	}
	// Without encryption the password is never sent in the clear: a server
	// that offers only PLAIN and LOGIN is not even asked.
	plainOnly := startCertsSMTP(t, "envark", password, "PLAIN", "LOGIN")
	certsExpectField(alice, 422, "body", "mail_send_failed", "POST", "/instance/mail/test", with("port", plainOnly.port()))
	if n := plainOnly.failures(); n != 0 || len(plainOnly.take()) != 0 {
		t.Fatalf("the client tried %d clear-text logins", n)
	}
	if n := smtp.failures(); n != 1 || len(smtp.take()) != 0 {
		t.Fatalf("auth failures %d", n)
	}
	// Absent, the password is the stored one.
	alice.must("POST", "/instance/mail/test", with("password", nil), nil)
	mails := smtp.take()
	if len(mails) != 1 || !slices.Equal(mails[0].To, []string{"alice@example.com"}) || mails[0].From != "envark@example.com" || certsSubject(t, mails[0]) != "EnvArk test email" {
		t.Fatalf("test mail = %+v", mails)
	}
	// The stored password never goes to another server, port or user name.
	for k, v := range map[string]any{"host": "localhost", "port": closedPort, "username": "someone-else"} {
		other := with("password", nil)
		other[k] = v
		certsExpectField(alice, 422, "body.password", "password_required", "POST", "/instance/mail/test", other)
	}
	if len(smtp.take()) != 0 {
		t.Fatal("a test against another target was sent")
	}
	// Testing does not save.
	m = certsCall[mailSettingsView](alice, "GET", "/instance/mail", nil)
	if m.Port != smtp.port() || m.Security != "none" {
		t.Fatalf("testing changed the settings: %+v", m)
	}

	// Saving without a password keeps it; an empty password removes it.
	m = certsCall[mailSettingsView](alice, "PUT", "/instance/mail", with("password", nil))
	if !m.HasPassword {
		t.Fatal("saving without a password dropped it")
	}
	alice.must("POST", "/instance/mail/test", with("password", nil), nil)
	if len(smtp.take()) != 1 {
		t.Fatal("no test mail with the kept password")
	}
	m = certsCall[mailSettingsView](alice, "PUT", "/instance/mail", with("password", ""))
	if m.HasPassword {
		t.Fatal("an empty password did not remove it")
	}
	certsExpectField(alice, 422, "body", "mail_send_failed", "POST", "/instance/mail/test", with("password", nil))

	// Stopping email.
	alice.must("DELETE", "/instance/mail", nil, nil)
	m = certsCall[mailSettingsView](alice, "GET", "/instance/mail", nil)
	if m.Configured || m.HasPassword {
		t.Fatalf("after delete = %+v", m)
	}

	// Mail changes are instance events, outside every organization's audit log.
	var n int
	if err := d.DB.Pool.QueryRow(ctx, "select count(*) from audit_events where action = 'mail.update' and org_id is null and actor_name = 'alice'").Scan(&n); err != nil || n != 4 {
		t.Fatalf("%d mail.update events, want 4: %v", n, err)
	}
}
