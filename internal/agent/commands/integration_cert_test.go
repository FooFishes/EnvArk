package commands

import (
	"context"
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/certfiles"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
)

func pemCerts(t *testing.T, path string) []*x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []*x509.Certificate
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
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

func TestIntegrationCLICert(t *testing.T) {
	srv := itServer(t)
	alice, org := itOrg(t, srv, map[string]string{"UNUSED": "x"})
	cas := "/orgs/" + org + "/cas"
	alice.must("POST", cas, map[string]any{"name": "root", "common_name": "Acme Root"}, nil)
	alice.must("POST", cas, map[string]any{"name": "services", "parent": "root", "common_name": "Acme Services"}, nil)
	alice.must("POST", cas+"/services/templates", map[string]any{
		"project": "web", "name": "mtls", "domains": []string{"*.svc.internal"}, "ip_ranges": []string{"10.0.0.0/16"}, "usage": "both", "max_days": 30,
	}, nil)
	var created struct {
		AppRole struct {
			ID       string `json:"id"`
			ClientID string `json:"client_id"`
		} `json:"approle"`
		Secret string `json:"secret"`
	}
	alice.must("POST", "/orgs/"+org+"/approles", map[string]any{
		"name": "edge", "ip_allowlist": []string{"127.0.0.1"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 10,
	}, &created)
	alice.must("POST", "/orgs/"+org+"/policies", map[string]any{
		"subject_type": "machine", "subject_id": created.AppRole.ID, "project": "web", "scope": "tpl:mtls", "actions": []string{"issue"},
	}, nil)
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	vars := map[string]string{
		creds.EnvServer: srv.URL, creds.EnvOrg: org,
		creds.EnvClientID: created.AppRole.ClientID, creds.EnvClientSecret: created.Secret,
	}
	dir := t.TempDir()
	daemonStarts := 0
	run := func(args ...string) (int, string, string) {
		e, out, errOut := testEnv(t, dir, vars)
		e.ensureDaemon = func(context.Context) error { daemonStarts++; return errors.New("找不到 envarkd") }
		code := e.execute(context.Background(), append([]string{"envark", "cert"}, args...))
		return code, out.String(), errOut.String()
	}
	must := func(args ...string) string {
		t.Helper()
		code, out, errOut := run(args...)
		if code != 0 {
			t.Fatalf("envark cert %v: %d\n%s", args, code, errOut)
		}
		return out
	}

	if out := must("templates", "-p", "web"); !strings.Contains(out, "mtls") || !strings.Contains(out, "*.svc.internal, 10.0.0.0/16") {
		t.Fatalf("templates:\n%s", out)
	}

	// The key is made here; the three files verify without EnvArk.
	tls := filepath.Join(dir, "tls")
	out := must("issue", "mtls", "-p", "web", "--dns", "api.svc.internal", "--ip", "10.0.0.7", "--days", "10", "-o", tls)
	if !strings.Contains(out, "envarkd 会在") || daemonStarts != 1 {
		t.Fatalf("issue (envarkd started %d times):\n%s", daemonStarts, out)
	}
	// Without renewal, envarkd is left alone; the files are written all the same.
	if code, _, errOut := run("issue", "mtls", "-p", "web", "--dns", "once.svc.internal", "--no-renew", "-o", tls); code != 0 || daemonStarts != 1 {
		t.Fatalf("--no-renew: %d %d %s", code, daemonStarts, errOut)
	}
	certPath := filepath.Join(tls, "api.svc.internal.crt")
	chain := pemCerts(t, certPath)
	root := pemCerts(t, filepath.Join(tls, "api.svc.internal-ca.crt"))
	roots, inters := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(root[0])
	inters.AddCert(chain[1])
	if _, err := chain[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inters, DNSName: "api.svc.internal"}); err != nil {
		t.Fatalf("verify: %v", err)
	}
	keyPEM, _ := os.ReadFile(filepath.Join(tls, "api.svc.internal.key"))
	b, _ := pem.Decode(keyPEM)
	key, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !key.(crypto.Signer).Public().(interface{ Equal(crypto.PublicKey) bool }).Equal(chain[0].PublicKey) {
		t.Fatal("key does not match the certificate")
	}

	// Outside the template, envark names the cause.
	if code, _, errOut := run("issue", "mtls", "-p", "web", "--dns", "evil.example.com", "-o", tls); code == 0 || !strings.Contains(errOut, "签发模板不允许其中的域名") {
		t.Fatalf("outside the template: %d %s", code, errOut)
	}

	// envarkd renews once less than 30% is left, with a new key.
	if out := must("renewals"); !strings.Contains(out, certPath) {
		t.Fatalf("renewals:\n%s", out)
	}
	stateDir, _ := creds.StateDir()
	list := &certfiles.List{Path: certfiles.ListPath(stateDir)}
	entries, _ := list.Load()
	if len(entries) != 1 || entries[0].Due(time.Now()) || !entries[0].Due(entries[0].NotAfter.Add(-48*time.Hour)) {
		t.Fatalf("entries %+v", entries)
	}
	e, _, _ := testEnv(t, dir, vars)
	results, err := certfiles.RenewDue(context.Background(), list, entries[0].NotAfter.Add(-48*time.Hour), func(server, o string) (*api.Client, error) {
		c, _, err := e.signedClient(server, o)
		return c, err
	})
	if err != nil || len(results) != 1 || results[0].Err != nil {
		t.Fatalf("renew %v %+v", err, results)
	}
	renewed := pemCerts(t, certPath)[0]
	if renewed.SerialNumber.Cmp(chain[0].SerialNumber) == 0 || renewed.PublicKey.(interface{ Equal(crypto.PublicKey) bool }).Equal(chain[0].PublicKey) {
		t.Fatal("renewal kept the certificate or its key")
	}
	entries, _ = list.Load()
	if entries[0].RenewedAt == nil || entries[0].Serial != renewed.SerialNumber.Text(16) {
		t.Fatalf("entry after renewal %+v", entries[0])
	}

	must("forget", certPath)
	if entries, _ = list.Load(); len(entries) != 0 {
		t.Fatalf("still renewing %+v", entries)
	}

	// Any machine identity of the organization downloads CA certificates,
	// alone or with the chain up to the root, to install them as trusted.
	if out := must("ca"); !strings.Contains(out, "root") || !strings.Contains(out, "根 CA") || !strings.Contains(out, "services") || !strings.Contains(out, "中间 CA") {
		t.Fatalf("ca list:\n%s", out)
	}
	trust := filepath.Join(dir, "trust")
	if err := os.MkdirAll(trust, 0o755); err != nil {
		t.Fatal(err)
	}
	if out := must("ca", "services", "--chain", "-o", trust); !strings.Contains(out, filepath.Join(trust, "services-chain.crt")) {
		t.Fatalf("ca --chain:\n%s", out)
	}
	if got := pemCerts(t, filepath.Join(trust, "services-chain.crt")); len(got) != 2 || got[0].Subject.CommonName != "Acme Services" || got[1].Subject.CommonName != "Acme Root" {
		t.Fatalf("chain %+v", got)
	}
	rootFile := filepath.Join(trust, "root.pem")
	must("ca", "root", "-o", rootFile)
	if got := pemCerts(t, rootFile); len(got) != 1 || !got[0].IsCA || got[0].Subject.CommonName != "Acme Root" {
		t.Fatalf("root %+v", got)
	}
	if code, _, errOut := run("ca", "nope"); code == 0 || !strings.Contains(errOut, "没有 CA nope") {
		t.Fatalf("unknown CA: %d %s", code, errOut)
	}
}
