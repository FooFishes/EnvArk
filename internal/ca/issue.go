package ca

import (
	stdcrypto "crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Usages of a template: what its certificates authenticate.
var Usages = []string{"server", "client", "both"}

// MaxTemplateDays bounds the longest validity a template allows.
const MaxTemplateDays = 3650

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidDNSName reports whether name is a lowercase host name such as
// api.internal, or a wildcard name such as *.svc.internal.
func ValidDNSName(name string) bool {
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	for i, l := range labels {
		if i == 0 && l == "*" && len(labels) > 1 {
			continue
		}
		if !dnsLabel.MatchString(l) {
			return false
		}
	}
	return true
}

// ValidDomainPattern reports whether p may stand in a template: a host name,
// or *. and a host name for every name below it.
func ValidDomainPattern(p string) bool { return ValidDNSName(p) }

// DomainAllowed reports whether a template's patterns allow name. A pattern
// without a wildcard allows only itself; *.example.internal allows every name
// that ends in .example.internal, wildcard names included.
func DomainAllowed(patterns []string, name string) bool {
	for _, p := range patterns {
		if suffix, ok := strings.CutPrefix(p, "*"); ok {
			if strings.HasSuffix(name, suffix) && len(name) > len(suffix) {
				return true
			}
			continue
		}
		if p == name {
			return true
		}
	}
	return false
}

// ParseRange reads a CIDR block, or a single address as a block of one.
func ParseRange(s string) (netip.Prefix, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

// AddressAllowed reports whether any of the ranges holds addr.
func AddressAllowed(ranges []string, addr netip.Addr) bool {
	for _, r := range ranges {
		if p, ok := ParseRange(r); ok && p.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}

// Leaf is a certificate to issue.
type Leaf struct {
	CommonName string
	DNS        []string
	IPs        []netip.Addr
	Usage      string
	NotAfter   time.Time
}

// ErrCSR reports a certificate request that does not parse or whose
// signature does not match its key.
var ErrCSR = errors.New("invalid certificate request")

// ParseCSR reads a PEM certificate request and checks its signature.
func ParseCSR(text string) (*x509.CertificateRequest, error) {
	b, _ := pem.Decode([]byte(text))
	if b == nil || b.Type != "CERTIFICATE REQUEST" && b.Type != "NEW CERTIFICATE REQUEST" {
		return nil, ErrCSR
	}
	csr, err := x509.ParseCertificateRequest(b.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		return nil, ErrCSR
	}
	return csr, nil
}

// IssueLeaf signs a certificate for pub. crlURL, when set, tells relying
// parties where the issuer's CRL is.
func IssueLeaf(issuer *Issuer, pub stdcrypto.PublicKey, l Leaf, crlURL string, now time.Time) ([]byte, error) {
	serial, err := Serial()
	if err != nil {
		return nil, err
	}
	ski, err := keyID(pub)
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: l.CommonName},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              l.NotAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		SubjectKeyId:          ski,
		AuthorityKeyId:        issuer.Cert.SubjectKeyId,
		DNSNames:              slices.Clone(l.DNS),
	}
	if _, ok := pub.(*rsa.PublicKey); ok {
		tpl.KeyUsage |= x509.KeyUsageKeyEncipherment
	}
	switch l.Usage {
	case "server":
		tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	case "client":
		tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	default:
		tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	}
	for _, a := range l.IPs {
		tpl.IPAddresses = append(tpl.IPAddresses, net.IP(a.AsSlice()))
	}
	if crlURL != "" {
		tpl.CRLDistributionPoints = []string{crlURL}
	}
	return x509.CreateCertificate(rand.Reader, tpl, issuer.Cert, pub, issuer.Key)
}

// KeyPEM encodes a private key as PKCS #8 PEM.
func KeyPEM(k stdcrypto.Signer) (string, error) {
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return "", err
	}
	defer clear(der)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
}
