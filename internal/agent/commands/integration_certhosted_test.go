package commands

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/creds"
)

// hostedPEM writes a self-signed certificate and its key as two PEM files.
func hostedPEM(t *testing.T, dir, cn string) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn}, DNSNames: []string{cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath = filepath.Join(dir, cn+".crt"), filepath.Join(dir, cn+".key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestIntegrationCLIHostedCert(t *testing.T) {
	srv := itServer(t)
	alice, org := itOrg(t, srv, map[string]string{"UNUSED": "x"})
	approle := func(name string, actions ...string) map[string]string {
		var created struct {
			AppRole struct {
				ID       string `json:"id"`
				ClientID string `json:"client_id"`
			} `json:"approle"`
			Secret string `json:"secret"`
		}
		alice.must("POST", "/orgs/"+org+"/approles", map[string]any{
			"name": name, "ip_allowlist": []string{"127.0.0.1"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 10,
		}, &created)
		alice.must("POST", "/orgs/"+org+"/policies", map[string]any{
			"subject_type": "machine", "subject_id": created.AppRole.ID, "project": "web", "scope": "cert:*", "actions": actions,
		}, nil)
		return map[string]string{
			creds.EnvServer: srv.URL, creds.EnvOrg: org,
			creds.EnvClientID: created.AppRole.ClientID, creds.EnvClientSecret: created.Secret,
		}
	}
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	run := func(vars map[string]string, args ...string) (int, string, string) {
		e, out, errOut := testEnv(t, dir, vars)
		code := e.execute(context.Background(), append([]string{"envark", "cert"}, args...))
		return code, out.String(), errOut.String()
	}
	must := func(vars map[string]string, args ...string) string {
		t.Helper()
		code, out, errOut := run(vars, args...)
		if code != 0 {
			t.Fatalf("envark cert %v: %d\n%s", args, code, errOut)
		}
		return out
	}

	deployer := approle("deployer", "view", "private_key", "manage")
	reader := approle("reader", "view")
	crt, key := hostedPEM(t, dir, "api.example.com")

	// The first upload creates the certificate, the next adds a version.
	if out := must(deployer, "upload", crt, "--key", key, "--name", "api", "-p", "web"); !strings.Contains(out, "已上传证书 web/api") || !strings.Contains(out, "到期") {
		t.Fatalf("upload:\n%s", out)
	}
	crt2, key2 := hostedPEM(t, dir, "api.example.com")
	if out := must(deployer, "upload", crt2, "--key", key2, "--name", "api", "-p", "web"); !strings.Contains(out, "已上传新版本 v2 web/api") {
		t.Fatalf("new version:\n%s", out)
	}
	if code, _, errOut := run(deployer, "upload", crt2, "--key", crt2, "--name", "api", "-p", "web"); code != 1 || !strings.Contains(errOut, "无法识别文件中的证书或私钥") {
		t.Fatalf("bad key: %d\n%s", code, errOut)
	}

	// With private_key the PEM file holds the key.
	outPath := filepath.Join(dir, "tls", "api.pem")
	if out := must(deployer, "download", "api", "-p", "web", "--out", outPath); strings.Contains(out, "只包含证书") {
		t.Fatalf("download with key:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil || !strings.Contains(string(data), "PRIVATE KEY") || !strings.Contains(string(data), "CERTIFICATE") {
		t.Fatalf("pem file: %v\n%s", err, data)
	}

	// Without it only the certificate is written, and the terminal says why.
	readerPath := filepath.Join(dir, "reader.pem")
	if out := must(reader, "download", "api", "-p", "web", "--out", readerPath); !strings.Contains(out, "文件只包含证书") {
		t.Fatalf("download without key:\n%s", out)
	}
	if data, _ := os.ReadFile(readerPath); strings.Contains(string(data), "PRIVATE KEY") {
		t.Fatal("the reader got the private key")
	}
	if code, _, errOut := run(reader, "upload", crt, "--key", key, "--name", "api", "-p", "web"); code != 1 || !strings.Contains(errOut, "没有上传证书 api 的权限") {
		t.Fatalf("reader upload: %d\n%s", code, errOut)
	}

	// PKCS#12 needs a password, taken from the environment.
	if code, _, errOut := run(deployer, "download", "api", "-p", "web", "--format", "pkcs12"); code != 1 || !strings.Contains(errOut, "--password-env") {
		t.Fatalf("pkcs12 without password: %d\n%s", code, errOut)
	}
	withPW := map[string]string{"P12_PASSWORD": "changeit-123"}
	for k, v := range deployer {
		withPW[k] = v
	}
	if out := must(withPW, "download", "api", "-p", "web", "--format", "pkcs12", "--password-env", "P12_PASSWORD", "--out", dir); !strings.Contains(out, ".p12") {
		t.Fatalf("pkcs12:\n%s", out)
	}
	if code, _, errOut := run(deployer, "download", "missing", "-p", "web"); code != 1 || !strings.Contains(errOut, "找不到证书 missing") {
		t.Fatalf("missing: %d\n%s", code, errOut)
	}
}
