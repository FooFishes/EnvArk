package ca

import (
	stdcrypto "crypto"
	"crypto/x509"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

func TestRootAndIntermediate(t *testing.T) {
	now := time.Now()
	for _, alg := range []string{"ecdsa-p256", "rsa-2048"} {
		rootKey, err := NewKey(alg)
		if err != nil {
			t.Fatal(err)
		}
		rootDER, err := NewCA(rootKey, Subject{CommonName: "Acme Root", Organization: "Acme"}, 3650, nil, "", now)
		if err != nil {
			t.Fatal(err)
		}
		root, _ := x509.ParseCertificate(rootDER)
		interKey, _ := NewKey("ecdsa-p256")
		interDER, err := NewCA(interKey, Subject{CommonName: "Acme Services"}, 365, &Issuer{root, rootKey}, "https://envark.test/api/v1/crl/x", now)
		if err != nil {
			t.Fatal(err)
		}
		inter, _ := x509.ParseCertificate(interDER)
		pool := x509.NewCertPool()
		pool.AddCert(root)
		if _, err := inter.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
			t.Fatalf("%s: intermediate does not chain: %v", alg, err)
		}
		if !inter.IsCA || string(inter.AuthorityKeyId) != string(root.SubjectKeyId) || len(inter.CRLDistributionPoints) != 1 {
			t.Fatalf("%s: intermediate %+v", alg, inter)
		}
		if _, err := NewCA(interKey, Subject{CommonName: "Too long"}, 4000, &Issuer{root, rootKey}, "", now); err != ErrOutlives {
			t.Fatalf("outliving the root: %v", err)
		}
	}
}

func TestSealKey(t *testing.T) {
	org := crypto.NewKey()
	id := uuid.NewV7()
	k, _ := NewKey("ecdsa-p384")
	sealed, err := SealKey(org, id, k)
	if err != nil {
		t.Fatal(err)
	}
	back, err := OpenKey(org, id, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if !back.Public().(interface {
		Equal(stdcrypto.PublicKey) bool
	}).Equal(k.Public()) {
		t.Fatal("key changed")
	}
	if _, err := OpenKey(org, uuid.NewV7(), sealed); err == nil {
		t.Fatal("opened with another CA's id")
	}
}
