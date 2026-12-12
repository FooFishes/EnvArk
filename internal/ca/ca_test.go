package ca

import (
	stdcrypto "crypto"
	"crypto/x509"
	"net/netip"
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

func TestDomainAllowed(t *testing.T) {
	patterns := []string{"api.internal", "*.svc.internal"}
	for name, want := range map[string]bool{
		"api.internal": true, "x.api.internal": false, "a.svc.internal": true, "a.b.svc.internal": true,
		"*.svc.internal": true, "svc.internal": false, "evilsvc.internal": false, "other.internal": false,
	} {
		if got := DomainAllowed(patterns, name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	for p, want := range map[string]bool{"api.internal": true, "*.svc.internal": true, "*": false, "a.*.b": false, "Upper.internal": false, "": false} {
		if ValidDomainPattern(p) != want {
			t.Errorf("pattern %q", p)
		}
	}
}

func TestIssueLeaf(t *testing.T) {
	now := time.Now()
	caKey, _ := NewKey("ecdsa-p256")
	der, _ := NewCA(caKey, Subject{CommonName: "Root"}, 365, nil, "", now)
	root, _ := x509.ParseCertificate(der)
	leafKey, _ := NewKey("rsa-2048")
	ip, _ := netip.ParseAddr("10.0.0.5")
	out, err := IssueLeaf(&Issuer{root, caKey}, leafKey.Public(), Leaf{
		CommonName: "api.internal", DNS: []string{"api.internal"}, IPs: []netip.Addr{ip}, Usage: "server", NotAfter: now.AddDate(0, 0, 30),
	}, "https://envark.test/api/v1/crl/x", now)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(out)
	pool := x509.NewCertPool()
	pool.AddCert(root)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "api.internal"}); err != nil {
		t.Fatal(err)
	}
	if leaf.IsCA || len(leaf.IPAddresses) != 1 || leaf.KeyUsage&x509.KeyUsageKeyEncipherment == 0 || len(leaf.CRLDistributionPoints) != 1 {
		t.Fatalf("leaf %+v", leaf)
	}
	if !AddressAllowed([]string{"10.0.0.0/24"}, ip) || AddressAllowed([]string{"10.0.1.0/24", "10.0.0.6"}, ip) {
		t.Fatal("address ranges")
	}
}
