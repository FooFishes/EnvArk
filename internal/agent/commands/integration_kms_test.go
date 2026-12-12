package commands

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/creds"
)

func TestIntegrationCLIToolsKMS(t *testing.T) {
	srv := itServer(t)
	alice, org := itOrg(t, srv, map[string]string{"UNUSED": "x"})
	keys := "/orgs/" + org + "/projects/web/kms/keys"
	for name, alg := range map[string]string{"release": "rsa-2048", "cosign": "ecdsa-p256", "conf": "aes-256-gcm"} {
		alice.must("POST", keys, map[string]string{"name": name, "algorithm": alg}, nil)
	}
	var created struct {
		AppRole struct {
			ID       string `json:"id"`
			ClientID string `json:"client_id"`
		} `json:"approle"`
		Secret string `json:"secret"`
	}
	alice.must("POST", "/orgs/"+org+"/approles", map[string]any{
		"name": "release-ci", "ip_allowlist": []string{"127.0.0.1"}, "expires_at": time.Now().Add(24 * time.Hour), "max_renewals": 1,
	}, &created)
	for scope, actions := range map[string][]string{"kms:release": {"sign"}, "kms:conf": {"crypt"}} {
		alice.must("POST", "/orgs/"+org+"/policies", map[string]any{
			"subject_type": "machine", "subject_id": created.AppRole.ID, "project": "web", "scope": scope, "actions": actions,
		}, nil)
	}
	vars := map[string]string{
		creds.EnvServer: srv.URL, creds.EnvOrg: org,
		creds.EnvClientID: created.AppRole.ClientID, creds.EnvClientSecret: created.Secret,
	}
	dir := t.TempDir()
	kms := func(stdin string, args ...string) (int, string, string) {
		e, out, errOut := testEnv(t, dir, vars)
		e.stdin = strings.NewReader(stdin)
		code := e.execute(context.Background(), append([]string{"envark", "kms"}, args...))
		return code, out.String(), errOut.String()
	}
	must := func(stdin string, args ...string) string {
		t.Helper()
		code, out, errOut := kms(stdin, args...)
		if code != 0 {
			t.Fatalf("envark kms %v: %d\n%s", args, code, errOut)
		}
		return out
	}
	artifact := filepath.Join(dir, "app.aab")
	if err := os.WriteFile(artifact, []byte("release build"), 0o644); err != nil {
		t.Fatal(err)
	}
	sigFile, pubFile := filepath.Join(dir, "app.sig"), filepath.Join(dir, "release.pub.pem")

	// The signature written with -o checks out against the public key, without EnvArk.
	must("", "sign", "release", "-p", "web", "--file", artifact, "-o", sigFile)
	must("", "public-key", "release", "-p", "web", "-o", pubFile)
	pemData, _ := os.ReadFile(pubFile)
	block, _ := pem.Decode(pemData)
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := os.ReadFile(sigFile)
	digest := sha256.Sum256([]byte("release build"))
	if err := rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("signature does not verify locally: %v", err)
	}
	if out := must("", "verify", "release", "-p", "web", "--file", artifact, "--signature-file", sigFile); out != "签名有效\n" {
		t.Fatalf("verify: %q", out)
	}
	other := filepath.Join(dir, "other.aab")
	os.WriteFile(other, []byte("tampered"), 0o644)
	if code, _, errOut := kms("", "verify", "release", "-p", "web", "--file", other, "--signature-file", sigFile); code != 1 || errOut != "签名无效\n" {
		t.Fatalf("tampered artifact: %d %q", code, errOut)
	}

	// PSS, from a digest, with the signature on standard output.
	pss := strings.TrimSpace(must("", "sign", "release", "-p", "web", "--digest", "sha256:"+hexOf(digest[:]), "--pss"))
	if out := must("", "verify", "release", "-p", "web", "--file", artifact, "--signature", pss, "--pss"); out != "签名有效\n" {
		t.Fatalf("verify PSS: %q", out)
	}

	// Refusals name the key and the missing right.
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"sign", "cosign", "-p", "web", "--file", artifact}, "找不到项目 web 中的 KMS 密钥 cosign"},
		{[]string{"sign", "conf", "-p", "web", "--file", artifact}, "没有 KMS 密钥 conf 的签名权限"},
		{[]string{"encrypt", "release", "-p", "web"}, "没有 KMS 密钥 release 的加解密权限"},
		{[]string{"sign", "release", "--file", artifact}, "没有项目"},
		{[]string{"sign", "release", "-p", "web"}, "file"},
	} {
		if code, _, errOut := kms("x", c.args...); code != 1 || !strings.Contains(errOut, c.want) {
			t.Fatalf("%v: %d %s", c.args, code, errOut)
		}
	}

	// Encrypt from standard input, decrypt from a file, with a context.
	ct := must("database password", "encrypt", "conf", "-p", "web", "--context", "prod")
	if !strings.HasPrefix(ct, "envark:v1:") {
		t.Fatalf("ciphertext %q", ct)
	}
	ctFile := filepath.Join(dir, "secret.txt")
	os.WriteFile(ctFile, []byte(ct), 0o600)
	if out := must("", "decrypt", "conf", "-p", "web", "--in", ctFile, "--context", "prod"); out != "database password" {
		t.Fatalf("decrypt: %q", out)
	}
	if code, _, errOut := kms("", "decrypt", "conf", "-p", "web", "--in", ctFile, "--context", "dev"); code != 1 || !strings.Contains(errOut, "上下文与加密时不同") {
		t.Fatalf("wrong context: %d %s", code, errOut)
	}
	if code, _, errOut := kms(strings.Repeat("x", 64<<10+1), "encrypt", "conf", "-p", "web"); code != 1 || !strings.Contains(errOut, "明文超过 64 KiB") {
		t.Fatalf("too large: %d %s", code, errOut)
	}

	// A protected key: the command waits for approval, then prints the signature.
	defer func(d time.Duration) { approvalPoll = d }(approvalPoll)
	approvalPoll = 50 * time.Millisecond
	alice.must("PUT", "/orgs/"+org+"/approval-protection/kms-keys/web/release", map[string]bool{"protected": true}, nil)
	pending := func() int {
		t.Helper()
		var out struct {
			Requests []struct {
				Number int `json:"number"`
			} `json:"requests"`
		}
		for range 100 {
			alice.must("GET", "/orgs/"+org+"/approval-requests?view=pending", nil, &out)
			if len(out.Requests) == 1 {
				return out.Requests[0].Number
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("no pending request")
		return 0
	}
	type result struct {
		code        int
		out, errOut string
	}
	signAsync := func(args ...string) chan result {
		done := make(chan result, 1)
		go func() {
			code, out, errOut := kms("", append([]string{"sign", "release", "-p", "web", "--file", artifact}, args...)...)
			done <- result{code, out, errOut}
		}()
		return done
	}
	done := signAsync("--note", "v1.2.0")
	n := pending()
	alice.must("POST", "/orgs/"+org+"/approval-requests/"+strconv.Itoa(n)+"/approve", nil, nil)
	r := <-done
	if r.code != 0 || !strings.Contains(r.errOut, "已提交签名请求 #"+strconv.Itoa(n)) || !strings.Contains(r.errOut, "已由 alice 批准") {
		t.Fatalf("approved sign: %d %s", r.code, r.errOut)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.out))
	if err != nil || rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA256, digest[:], raw) != nil {
		t.Fatalf("approved signature %q: %v", r.out, err)
	}

	done = signAsync()
	n = pending()
	alice.must("POST", "/orgs/"+org+"/approval-requests/"+strconv.Itoa(n)+"/reject", map[string]string{"reason": "wrong build"}, nil)
	if r = <-done; r.code != 1 || !strings.Contains(r.errOut, "签名请求 #"+strconv.Itoa(n)+" 被拒绝：wrong build") {
		t.Fatalf("rejected sign: %d %s", r.code, r.errOut)
	}

	if r = <-signAsync("--wait", "200ms"); r.code != 1 || !strings.Contains(r.errOut, "等待超时") {
		t.Fatalf("timed out sign: %d %s", r.code, r.errOut)
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}
