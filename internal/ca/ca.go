// Package ca runs the private certificate authorities of an organization:
// root CAs, intermediate CAs below them, and the certificates they sign. CA
// private keys never leave the server: they are sealed with the organization
// master key and opened only to sign.
package ca

import (
	stdcrypto "crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

// Kinds of CA.
const (
	KindRoot         = "root"
	KindIntermediate = "intermediate"
)

// Key algorithms of CAs, in the order the console offers them.
var Algorithms = []string{"ecdsa-p256", "ecdsa-p384", "rsa-2048", "rsa-3072", "rsa-4096"}

// Default and longest validity, in days.
const (
	DefaultRootDays         = 3650
	DefaultIntermediateDays = 1825
	MaxDays                 = 7300
)

// ErrAlgorithm reports an algorithm this package does not offer.
var ErrAlgorithm = errors.New("unknown algorithm")

// NewKey creates a private key of alg.
func NewKey(alg string) (stdcrypto.Signer, error) {
	switch alg {
	case "ecdsa-p256":
		return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case "ecdsa-p384":
		return ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	case "rsa-2048", "rsa-3072", "rsa-4096":
		bits := map[string]int{"rsa-2048": 2048, "rsa-3072": 3072, "rsa-4096": 4096}[alg]
		return rsa.GenerateKey(rand.Reader, bits)
	}
	return nil, ErrAlgorithm
}

// keyAAD binds a sealed CA key to its CA.
func keyAAD(id uuid.UUID) []byte { return []byte("envark/ca-key/v1:" + id.String()) }

// SealKey seals a CA private key with the organization key.
func SealKey(orgKey crypto.Key, id uuid.UUID, k stdcrypto.Signer) ([]byte, error) {
	raw, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return crypto.Seal(orgKey, raw, keyAAD(id)), nil
}

// OpenKey unseals a CA private key for one signing.
func OpenKey(orgKey crypto.Key, id uuid.UUID, sealed []byte) (stdcrypto.Signer, error) {
	raw, err := crypto.Open(orgKey, sealed, keyAAD(id))
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	k, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return nil, err
	}
	s, ok := k.(stdcrypto.Signer)
	if !ok {
		return nil, fmt.Errorf("CA key of type %T cannot sign", k)
	}
	return s, nil
}

// Serial is a random positive 128-bit serial number.
func Serial() (*big.Int, error) {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	return n.Add(n, big.NewInt(1)), nil
}

// keyID is the subject key identifier of a public key: the SHA-1 of its
// encoded form, as RFC 5280 suggests.
func keyID(pub stdcrypto.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(der)
	return sum[:], nil
}

// Subject names a CA.
type Subject struct {
	CommonName   string
	Organization string
}

func (s Subject) name() pkix.Name {
	n := pkix.Name{CommonName: s.CommonName}
	if s.Organization != "" {
		n.Organization = []string{s.Organization}
	}
	return n
}

// Issuer is a CA that signs: its certificate and opened key.
type Issuer struct {
	Cert *x509.Certificate
	Key  stdcrypto.Signer
}

// ErrOutlives reports a validity that ends after the issuer's.
var ErrOutlives = errors.New("validity ends after the issuing CA expires")

// NewCA signs the certificate of a CA with key: self-signed when parent is
// nil, else by parent. The validity starts a minute ago, so clocks slightly
// behind accept it at once.
//
// crlURL, when set, is where relying parties find the CRL of parent; it is
// written into the certificate of an intermediate CA.
func NewCA(key stdcrypto.Signer, subject Subject, days int, parent *Issuer, crlURL string, now time.Time) ([]byte, error) {
	serial, err := Serial()
	if err != nil {
		return nil, err
	}
	ski, err := keyID(key.Public())
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               subject.name(),
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(0, 0, days),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		SubjectKeyId:          ski,
	}
	issuerCert, signer := tpl, key
	if parent != nil {
		if tpl.NotAfter.After(parent.Cert.NotAfter) {
			return nil, ErrOutlives
		}
		issuerCert, signer = parent.Cert, parent.Key
		tpl.AuthorityKeyId = parent.Cert.SubjectKeyId
		if crlURL != "" {
			tpl.CRLDistributionPoints = []string{crlURL}
		}
	}
	return x509.CreateCertificate(rand.Reader, tpl, issuerCert, key.Public(), signer)
}

// PEM encodes DER certificates as PEM blocks, in order.
func PEM(ders ...[]byte) string {
	var out []byte
	for _, d := range ders {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	return string(out)
}
