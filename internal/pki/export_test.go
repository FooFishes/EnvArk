package pki

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/pavlo-v-chernykh/keystore-go/v4"
)

func TestExportRoundTrips(t *testing.T) {
	p := newPKI(t)
	src := parse(t, Input{File: append(certPEM(p.leaf.cert, p.inter.cert, p.root.cert), keyPEM(t, p.leaf.key)...)})

	same := func(t *testing.T, b *Bundle, withKey bool) {
		t.Helper()
		if len(b.Certs) != 3 || b.ChainLen != 3 || !b.ChainComplete {
			t.Fatalf("certificates %d chain %d", len(b.Certs), b.ChainLen)
		}
		for i := range b.Certs {
			if !b.Certs[i].Equal(src.Certs[i]) {
				t.Fatalf("certificate %d differs", i)
			}
		}
		if withKey != (b.Key != nil) {
			t.Fatalf("key present %v, want %v", b.Key != nil, withKey)
		}
		if withKey && !sameKey(publicOf(b.Key), publicOf(src.Key)) {
			t.Fatal("key differs")
		}
	}

	for _, withKey := range []bool{true, false} {
		pemOut, err := Export(src, ExportPEM, "", withKey, "api")
		if err != nil {
			t.Fatal(err)
		}
		same(t, parse(t, Input{File: pemOut}), withKey)

		b64, err := Export(src, ExportBase64, "", withKey, "api")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(string(b64))
		if err != nil || !bytes.Equal(raw, pemOut) {
			t.Fatal("base64 is not the PEM text")
		}

		p12, err := Export(src, ExportPKCS12, "export-pass", withKey, "api")
		if err != nil {
			t.Fatal(err)
		}
		b := parse(t, Input{File: p12, Password: "export-pass"})
		if b.Format != FormatPKCS12 {
			t.Fatalf("format %q", b.Format)
		}
		same(t, b, withKey)
		if pe := parseErr(t, Input{File: p12}); pe.Code != CodePasswordRequired {
			t.Fatalf("p12 without password: %s", pe.Code)
		}

		jks, err := Export(src, ExportJKS, "export-pass", withKey, "api")
		if err != nil {
			t.Fatal(err)
		}
		b = parse(t, Input{File: jks, Password: "export-pass"})
		if b.Format != FormatJKS {
			t.Fatalf("format %q", b.Format)
		}
		same(t, b, withKey)
		if withKey && b.Alias != "api" {
			t.Fatalf("alias %q", b.Alias)
		}
	}
}

func TestExportKeepsJKSAlias(t *testing.T) {
	p := newPKI(t)
	src := parse(t, Input{File: append(certPEM(p.leaf.cert), keyPEM(t, p.leaf.key)...)})
	src.Alias = "upload"
	out, err := Export(src, ExportJKS, "export-pass", true, "fallback")
	if err != nil {
		t.Fatal(err)
	}
	ks := keystore.New()
	if err := ks.Load(bytes.NewReader(out), []byte("export-pass")); err != nil {
		t.Fatal(err)
	}
	if !ks.IsPrivateKeyEntry("upload") {
		t.Fatalf("aliases %v", ks.Aliases())
	}
}

func TestExportKeyWithoutCertificate(t *testing.T) {
	src := parse(t, Input{File: keyPEM(t, ecKey(t))})
	out, err := Export(src, ExportPEM, "", true, "apns")
	if err != nil {
		t.Fatal(err)
	}
	if b := parse(t, Input{File: out}); b.Format != FormatPKCS8 || b.Key == nil {
		t.Fatal("key did not round-trip")
	}
	if _, err := Export(src, ExportPKCS12, "export-pass", true, "apns"); !errors.Is(err, ErrNoCertificate) {
		t.Fatalf("pkcs12: %v", err)
	}
	if _, err := Export(src, ExportJKS, "export-pass", true, "apns"); !errors.Is(err, ErrNoCertificate) {
		t.Fatalf("jks: %v", err)
	}
	if _, err := Export(src, ExportPEM, "", false, "apns"); !errors.Is(err, ErrNothingToExport) {
		t.Fatalf("without key: %v", err)
	}
}

func TestStoredFormRoundTrip(t *testing.T) {
	p := newPKI(t)
	src := parse(t, Input{File: append(certPEM(p.leaf.cert, p.inter.cert), keyPEM(t, p.leaf.key)...)})
	stored, err := Encode(src)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Decode(stored, Describe(src), src.Format)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Certs) != 2 || b.ChainLen != 2 || b.Key == nil || !b.Certs[0].Equal(p.leaf.cert) {
		t.Fatal("stored form did not round-trip")
	}
}
