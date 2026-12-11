package pki

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pavlo-v-chernykh/keystore-go/v4"
	"software.sslmate.com/src/go-pkcs12"
)

// noRoots trusts nothing, so only certificates in the upload complete a chain.
var noRoots = x509.NewCertPool()

func parse(t *testing.T, in Input) *Bundle {
	t.Helper()
	if in.Roots == nil {
		in.Roots = noRoots
	}
	b, err := Parse(in)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return b
}

func parseErr(t *testing.T, in Input) *ParseError {
	t.Helper()
	if in.Roots == nil {
		in.Roots = noRoots
	}
	_, err := Parse(in)
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("want a parse error, got %v", err)
	}
	return pe
}

func TestParsePEMChainOrderAndCompleteness(t *testing.T) {
	p := newPKI(t)

	// Shuffled full chain with the key: put in order and complete.
	file := append(certPEM(p.root.cert, p.leaf.cert, p.inter.cert), keyPEM(t, p.leaf.key)...)
	b := parse(t, Input{File: file})
	if b.Format != FormatPEM || b.Key == nil {
		t.Fatalf("format %q key %v", b.Format, b.Key != nil)
	}
	if !b.Certs[0].Equal(p.leaf.cert) || !b.Certs[1].Equal(p.inter.cert) || !b.Certs[2].Equal(p.root.cert) {
		t.Fatal("certificates not in chain order")
	}
	if b.ChainLen != 3 || !b.ChainComplete || b.MissingIssuer != nil {
		t.Fatalf("chain %d complete %v", b.ChainLen, b.ChainComplete)
	}

	// Leaf alone: the intermediate is missing.
	b = parse(t, Input{File: certPEM(p.leaf.cert)})
	if b.ChainComplete || b.ChainLen != 1 || b.Key != nil {
		t.Fatalf("leaf alone: chain %d complete %v", b.ChainLen, b.ChainComplete)
	}
	d := Describe(b)
	if d.MissingIssuer == nil || d.MissingIssuer.Text != "CN=Test Intermediate CA, O=Test" {
		t.Fatalf("missing issuer %+v", d.MissingIssuer)
	}

	// Leaf and intermediate without the root: complete when the root is trusted.
	roots := x509.NewCertPool()
	roots.AddCert(p.root.cert)
	b = parse(t, Input{File: certPEM(p.leaf.cert, p.inter.cert), Roots: roots})
	if !b.ChainComplete || b.ChainLen != 2 {
		t.Fatalf("trusted root: chain %d complete %v", b.ChainLen, b.ChainComplete)
	}
	b = parse(t, Input{File: certPEM(p.leaf.cert, p.inter.cert)})
	if b.ChainComplete || b.MissingIssuer == nil || !b.MissingIssuer.Equal(p.inter.cert) {
		t.Fatal("untrusted root: chain should be incomplete at the intermediate")
	}

	// A self-signed certificate is a complete chain of one.
	b = parse(t, Input{File: certPEM(p.root.cert)})
	if !b.ChainComplete || b.ChainLen != 1 {
		t.Fatal("self-signed certificate should be complete")
	}
}

func TestParseSeparateKeyFileAndMismatch(t *testing.T) {
	p := newPKI(t)
	b := parse(t, Input{File: certPEM(p.leaf.cert, p.inter.cert), KeyFile: keyPEM(t, p.leaf.key)})
	if b.Key == nil || !b.Certs[0].Equal(p.leaf.cert) {
		t.Fatal("key file not combined with the certificate")
	}

	pe := parseErr(t, Input{File: certPEM(p.leaf.cert), KeyFile: keyPEM(t, p.inter.key)})
	if pe.Code != CodeKeyMismatch || pe.Field != "key_file" {
		t.Fatalf("got %s at %s", pe.Code, pe.Field)
	}
	pe = parseErr(t, Input{File: append(certPEM(p.leaf.cert), keyPEM(t, p.root.key)...)})
	if pe.Code != CodeKeyMismatch || pe.Field != "file" {
		t.Fatalf("got %s at %s", pe.Code, pe.Field)
	}
	pe = parseErr(t, Input{File: append(certPEM(p.leaf.cert), keyPEM(t, p.leaf.key)...), KeyFile: keyPEM(t, p.leaf.key)})
	if pe.Code != CodeKeyPresent {
		t.Fatalf("got %s", pe.Code)
	}
	pe = parseErr(t, Input{File: append(append(certPEM(p.leaf.cert, p.inter.cert), keyPEM(t, p.leaf.key)...), keyPEM(t, p.inter.key)...)})
	if pe.Code != CodeMultipleKeys {
		t.Fatalf("got %s", pe.Code)
	}
}

func TestParseEncryptedPEMKey(t *testing.T) {
	p := newPKI(t)
	file := append(certPEM(p.leaf.cert), encryptPKCS8(t, p.leaf.key, "s3cret-pass")...)
	if pe := parseErr(t, Input{File: file}); pe.Code != CodePasswordRequired || pe.Field != "password" {
		t.Fatalf("no password: %s at %s", pe.Code, pe.Field)
	}
	if pe := parseErr(t, Input{File: file, Password: "wrong"}); pe.Code != CodePasswordIncorrect {
		t.Fatalf("wrong password: %s", pe.Code)
	}
	if b := parse(t, Input{File: file, Password: "s3cret-pass"}); b.Key == nil {
		t.Fatal("key not decrypted")
	}

	// A separate encrypted key file opens with the key password.
	key := encryptPKCS8(t, p.leaf.key, "key-pass")
	if pe := parseErr(t, Input{File: certPEM(p.leaf.cert), KeyFile: key}); pe.Code != CodeKeyPasswordRequired || pe.Field != "key_password" {
		t.Fatalf("key file: %s at %s", pe.Code, pe.Field)
	}
	if b := parse(t, Input{File: certPEM(p.leaf.cert), KeyFile: key, KeyPassword: "key-pass"}); b.Key == nil {
		t.Fatal("key file not decrypted")
	}

	// Legacy OpenSSL encryption.
	der := x509.MarshalPKCS1PrivateKey(rsaKey(t))
	//nolint:staticcheck // Testing the legacy format on purpose.
	block, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", der, []byte("legacy"), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	legacy := append(certPEM(p.leaf.cert), pem.EncodeToMemory(block)...)
	if b := parse(t, Input{File: legacy, Password: "legacy"}); b.Key == nil {
		t.Fatal("legacy key not decrypted")
	}
}

func TestParsePKCS12WithPassword(t *testing.T) {
	p := newPKI(t)
	pfx, err := pkcs12.Modern.Encode(p.leaf.key, p.leaf.cert, []*x509.Certificate{p.inter.cert, p.root.cert}, "partner-2026!")
	if err != nil {
		t.Fatal(err)
	}
	b := parse(t, Input{File: pfx, Password: "partner-2026!"})
	if b.Format != FormatPKCS12 || b.Key == nil || b.ChainLen != 3 || !b.ChainComplete {
		t.Fatalf("format %q key %v chain %d complete %v", b.Format, b.Key != nil, b.ChainLen, b.ChainComplete)
	}
	if pe := parseErr(t, Input{File: pfx}); pe.Code != CodePasswordRequired || pe.Field != "password" {
		t.Fatalf("no password: %s at %s", pe.Code, pe.Field)
	}
	if pe := parseErr(t, Input{File: pfx, Password: "nope"}); pe.Code != CodePasswordIncorrect {
		t.Fatalf("wrong password: %s", pe.Code)
	}

	// The leaf is found by its key even when it is not the first certificate.
	pfx, err = pkcs12.Legacy.Encode(p.leaf.key, p.inter.cert, []*x509.Certificate{p.leaf.cert}, "")
	if err != nil {
		t.Fatal(err)
	}
	b = parse(t, Input{File: pfx})
	if !b.Certs[0].Equal(p.leaf.cert) || b.ChainLen != 2 {
		t.Fatal("leaf not put first")
	}
}

func TestParseJKS(t *testing.T) {
	p := newPKI(t)
	store := func(storePass, keyPass string) []byte {
		ks := keystore.New()
		der, _ := x509.MarshalPKCS8PrivateKey(p.leaf.key)
		if err := ks.SetPrivateKeyEntry("release", keystore.PrivateKeyEntry{
			CreationTime: time.Now(), PrivateKey: der,
			CertificateChain: []keystore.Certificate{{Type: "X509", Content: p.leaf.cert.Raw}, {Type: "X509", Content: p.inter.cert.Raw}},
		}, []byte(keyPass)); err != nil {
			t.Fatal(err)
		}
		if err := ks.SetTrustedCertificateEntry("root", keystore.TrustedCertificateEntry{
			CreationTime: time.Now(), Certificate: keystore.Certificate{Type: "X509", Content: p.root.cert.Raw},
		}); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := ks.Store(&buf, []byte(storePass)); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	jks := store("android", "android")
	b := parse(t, Input{File: jks, Password: "android"})
	if b.Format != FormatJKS || b.Alias != "release" || b.Key == nil || b.ChainLen != 3 || !b.ChainComplete {
		t.Fatalf("format %q alias %q key %v chain %d", b.Format, b.Alias, b.Key != nil, b.ChainLen)
	}
	if pe := parseErr(t, Input{File: jks}); pe.Code != CodePasswordRequired {
		t.Fatalf("no password: %s", pe.Code)
	}
	if pe := parseErr(t, Input{File: jks, Password: "ios"}); pe.Code != CodePasswordIncorrect {
		t.Fatalf("wrong password: %s", pe.Code)
	}

	// The key entry has its own password.
	jks = store("store-pass", "key-pass")
	if pe := parseErr(t, Input{File: jks, Password: "store-pass"}); pe.Code != CodeKeyPasswordRequired || pe.Field != "key_password" {
		t.Fatalf("key password: %s at %s", pe.Code, pe.Field)
	}
	if pe := parseErr(t, Input{File: jks, Password: "store-pass", KeyPassword: "wrong"}); pe.Code != CodeKeyPasswordWrong {
		t.Fatalf("wrong key password: %s", pe.Code)
	}
	if b := parse(t, Input{File: jks, Password: "store-pass", KeyPassword: "key-pass"}); b.Key == nil {
		t.Fatal("key entry not opened")
	}
}

func TestParseP8KeyWithoutCertificate(t *testing.T) {
	// An Apple .p8 key is a PKCS#8 EC key in PEM.
	k := ecKey(t)
	b := parse(t, Input{File: keyPEM(t, k)})
	if b.Format != FormatPKCS8 || len(b.Certs) != 0 || b.Key == nil {
		t.Fatalf("format %q certs %d", b.Format, len(b.Certs))
	}
	d := Describe(b)
	if len(d.Certificates) != 0 || d.PrivateKey == nil || d.PrivateKey.Algorithm != "ECDSA P-256" {
		t.Fatalf("details %+v", d)
	}
	if SuggestCategory(b) != CategoryMobile {
		t.Fatal("a key without a certificate should suggest mobile")
	}
	// DER keys too.
	der, _ := x509.MarshalPKCS8PrivateKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)))
	if b := parse(t, Input{File: der}); b.Format != FormatPKCS8 {
		t.Fatalf("DER key: %q", b.Format)
	}
}

func TestParseDERAndBase64(t *testing.T) {
	p := newPKI(t)
	b := parse(t, Input{File: p.leaf.cert.Raw})
	if b.Format != FormatDER || len(b.Certs) != 1 {
		t.Fatalf("DER: %q %d", b.Format, len(b.Certs))
	}
	// Base64 text of a DER certificate, wrapped like a CI variable.
	text := base64.StdEncoding.EncodeToString(p.leaf.cert.Raw)
	text = text[:40] + "\n" + text[40:]
	if b := parse(t, Input{File: []byte(text)}); b.Format != FormatDER {
		t.Fatalf("base64: %q", b.Format)
	}
}

func TestParseGarbage(t *testing.T) {
	cases := map[string]struct {
		file []byte
		code string
	}{
		"empty":        {[]byte("  \n"), CodeEmpty},
		"text":         {[]byte("hello, this is not a certificate"), CodeUnreadable},
		"binary":       {[]byte{0x30, 0x82, 0x01, 0x00, 0xde, 0xad, 0xbe, 0xef}, CodeUnreadable},
		"random":       {bytes.Repeat([]byte{0x9a, 0x11}, 64), CodeUnreadable},
		"broken pem":   {[]byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), CodeUnreadable},
		"unknown pem":  {[]byte("-----BEGIN SOMETHING-----\nAAAA\n-----END SOMETHING-----\n"), CodeUnreadable},
		"csr":          {pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: []byte{1}}), CodeUnsupported},
		"jceks":        {[]byte{0xce, 0xce, 0xce, 0xce, 0, 0, 0, 2}, CodeUnsupported},
		"truncated jk": {[]byte{0xfe, 0xed, 0xfe, 0xed, 0, 0}, CodeUnreadable},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			pe := parseErr(t, Input{File: c.file})
			if pe.Code != c.code || pe.Field == "" {
				t.Fatalf("got %s at %q (%s), want %s", pe.Code, pe.Field, pe.Detail, c.code)
			}
		})
	}
}

func TestDescribe(t *testing.T) {
	p := newPKI(t)
	b := parse(t, Input{File: append(certPEM(p.leaf.cert, p.inter.cert), keyPEM(t, p.leaf.key)...)})
	d := Describe(b)
	if len(d.Certificates) != 2 || d.ChainLength != 2 || d.ChainComplete {
		t.Fatalf("certificates %d chain %d", len(d.Certificates), d.ChainLength)
	}
	leaf := d.Certificates[0]
	if leaf.Subject.Text != "CN=api.example.com, O=示例组织, C=CN" {
		t.Fatalf("subject %q", leaf.Subject.Text)
	}
	if leaf.Issuer.Text != "CN=Test Intermediate CA, O=Test" {
		t.Fatalf("issuer %q", leaf.Issuer.Text)
	}
	if leaf.PublicKey != "RSA 2048" || leaf.SignatureAlgorithm != "ECDSA-SHA256" {
		t.Fatalf("key %q signature %q", leaf.PublicKey, leaf.SignatureAlgorithm)
	}
	if !slices.Equal(leaf.SAN.DNS, []string{"api.example.com", "api-cn.example.com"}) ||
		!slices.Equal(leaf.SAN.IP, []string{"10.0.0.1"}) || leaf.SAN.Email[0] != "ops@example.com" ||
		leaf.SAN.URI[0] != "spiffe://example.com/api" {
		t.Fatalf("san %+v", leaf.SAN)
	}
	if !slices.Equal(leaf.KeyUsage, []string{"digital_signature", "key_encipherment"}) ||
		!slices.Equal(leaf.ExtKeyUsage, []string{"server_auth", "client_auth"}) {
		t.Fatalf("usage %v %v", leaf.KeyUsage, leaf.ExtKeyUsage)
	}
	if !leaf.BasicConstraints.Present || leaf.BasicConstraints.IsCA || leaf.BasicConstraints.MaxPathLen != nil {
		t.Fatalf("basic constraints %+v", leaf.BasicConstraints)
	}
	inter := d.Certificates[1]
	if !inter.BasicConstraints.IsCA || inter.BasicConstraints.MaxPathLen == nil || *inter.BasicConstraints.MaxPathLen != 0 {
		t.Fatalf("intermediate constraints %+v", inter.BasicConstraints)
	}
	if len(leaf.SHA1) != 59 || len(leaf.SHA256) != 95 || strings.ToUpper(leaf.SHA256) != leaf.SHA256 {
		t.Fatalf("fingerprints %q %q", leaf.SHA1, leaf.SHA256)
	}
	if leaf.Serial == "" || leaf.OCSP[0] != "http://ocsp.example.com" || leaf.CRL[0] != "http://crl.example.com/inter.crl" ||
		leaf.IssuingCertURLs[0] != "http://ca.example.com/inter.crt" {
		t.Fatalf("serial %q revocation %v %v", leaf.Serial, leaf.OCSP, leaf.CRL)
	}
	ext := map[string]CertExtension{}
	for _, e := range leaf.Extensions {
		ext[e.OID] = e
	}
	for _, oid := range []string{"2.5.29.15", "2.5.29.37", "2.5.29.19", "2.5.29.17", "2.5.29.31", "1.3.6.1.5.5.7.1.1"} {
		if _, ok := ext[oid]; ok {
			t.Fatalf("classified extension %s listed as other", oid)
		}
	}
	if e := ext["2.5.29.32"]; e.Name != "certificate_policies" || !slices.Equal(e.Items, []string{"2.23.140.1.2.2"}) {
		t.Fatalf("policies %+v", e)
	}
	if e := ext["1.3.6.1.4.1.99999.1"]; e.Name != "" || !slices.Equal(e.Items, []string{"custom value"}) || e.Value == "" {
		t.Fatalf("custom extension %+v", e)
	}
	if e := ext["2.5.29.35"]; e.Name != "authority_key_id" || len(e.Items) != 1 {
		t.Fatalf("authority key id %+v", e)
	}
	if d.PrivateKey == nil || d.PrivateKey.Algorithm != "RSA 2048" {
		t.Fatalf("private key %+v", d.PrivateKey)
	}
	if SuggestCategory(b) != CategoryWeb {
		t.Fatal("server certificate should suggest web")
	}
}

func TestCountSCTs(t *testing.T) {
	// Two SCTs of 3 and 1 bytes inside an OCTET STRING.
	list := []byte{0, 8, 0, 3, 1, 2, 3, 0, 1, 9}
	v := append([]byte{0x04, byte(len(list))}, list...)
	if n, ok := countSCTs(v); !ok || n != 2 {
		t.Fatalf("got %d %v", n, ok)
	}
	if _, ok := countSCTs([]byte{0x04, 1, 0}); ok {
		t.Fatal("malformed list accepted")
	}
}
