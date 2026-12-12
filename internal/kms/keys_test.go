package kms

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

func TestSignAndVerify(t *testing.T) {
	pk := crypto.NewKey()
	sum := sha256.Sum256([]byte("app-release.apk"))
	digest, err := ParseDigest("sha256:" + hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	for _, alg := range []string{AlgECDSAP256, AlgECDSAP384, AlgRSA2048} {
		id := uuid.NewV7()
		g, err := Generate(pk, id, alg)
		if err != nil {
			t.Fatal(alg, err)
		}
		schemes := []string{""}
		if alg == AlgRSA2048 {
			schemes = []string{"", SchemePSS}
		}
		for _, scheme := range schemes {
			sig, used, err := Sign(pk, id, alg, g.Material, digest, scheme)
			if err != nil {
				t.Fatal(alg, scheme, err)
			}
			if alg == AlgRSA2048 && used == "" {
				t.Fatal("RSA reports no scheme")
			}
			ok, err := Verify(alg, g.PublicKey, digest, sig, scheme)
			if err != nil || !ok {
				t.Fatalf("%s %s: verify %v %v", alg, scheme, ok, err)
			}
			other := sha256.Sum256([]byte("tampered"))
			if ok, _ := Verify(alg, g.PublicKey, other[:], sig, scheme); ok {
				t.Fatalf("%s: a signature verifies another digest", alg)
			}
		}
		// The material is bound to its key id.
		if _, _, err := Sign(pk, uuid.NewV7(), alg, g.Material, digest, ""); err == nil {
			t.Fatalf("%s: material opened under another id", alg)
		}
	}

	// ECDSA signatures are ASN.1 DER, verifiable with the standard library.
	id := uuid.NewV7()
	g, _ := Generate(pk, id, AlgECDSAP256)
	sig, _, _ := Sign(pk, id, AlgECDSAP256, g.Material, digest, "")
	pub, _ := x509.ParsePKIXPublicKey(g.PublicKey)
	if !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), digest, sig) {
		t.Fatal("not an ASN.1 ECDSA signature")
	}
	if _, _, err := Sign(pk, id, AlgECDSAP256, g.Material, digest, SchemePSS); !errors.Is(err, ErrScheme) {
		t.Fatalf("ECDSA with a scheme: %v", err)
	}
}

func TestParseDigest(t *testing.T) {
	for _, bad := range []string{"", "abc", "sha512:" + string(make([]byte, 64)), "zz" + hex.EncodeToString(make([]byte, 31))} {
		if _, err := ParseDigest(bad); !errors.Is(err, ErrDigest) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := ParseDigest("ABCDEF" + hex.EncodeToString(make([]byte, 29))); err != nil {
		t.Errorf("upper case: %v", err)
	}
}

func TestEncryptDecrypt(t *testing.T) {
	pk := crypto.NewKey()
	id := uuid.NewV7()
	g, err := Generate(pk, id, AlgAES256GCM)
	if err != nil {
		t.Fatal(err)
	}
	if g.PublicKey != nil {
		t.Fatal("a symmetric key has a public key")
	}
	ct, err := Encrypt(pk, id, g.Material, []byte("db-password"), "payment-api")
	if err != nil {
		t.Fatal(err)
	}
	pt, err := Decrypt(pk, id, g.Material, ct, "payment-api")
	if err != nil || string(pt) != "db-password" {
		t.Fatalf("decrypt %q %v", pt, err)
	}
	if _, err := Decrypt(pk, id, g.Material, ct, "other"); !errors.Is(err, ErrCiphertext) {
		t.Fatalf("another context: %v", err)
	}
	if _, err := Decrypt(pk, id, g.Material, "garbage", ""); !errors.Is(err, ErrCiphertext) {
		t.Fatalf("garbage: %v", err)
	}
	other := uuid.NewV7()
	g2, _ := Generate(pk, other, AlgAES256GCM)
	if _, err := Decrypt(pk, other, g2.Material, ct, "payment-api"); !errors.Is(err, ErrCiphertext) {
		t.Fatalf("another key: %v", err)
	}
}
