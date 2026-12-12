package pki

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// CertDetails is everything parsed from an upload, for display. It never holds
// key material.
type CertDetails struct {
	Certificates []CertInfo `json:"certificates" doc:"Leaf first, then its issuers in order, then other certificates of the upload"`
	ChainLength  int        `json:"chain_length" doc:"How many of certificates form the chain starting at the leaf"`
	// ChainComplete is false when the chain stops before a self-signed or trusted root.
	ChainComplete bool         `json:"chain_complete"`
	MissingIssuer *CertDN      `json:"missing_issuer,omitempty" doc:"Issuer of the last certificate of an incomplete chain"`
	PrivateKey    *CertKeyInfo `json:"private_key,omitempty" doc:"Present when the upload holds a private key"`
	Alias         string       `json:"alias,omitempty" doc:"Alias of the key entry in a JKS upload"`
}

// CertKeyInfo describes a private key without revealing it.
type CertKeyInfo struct {
	Algorithm string `json:"algorithm" doc:"For example RSA 2048 or ECDSA P-256"`
}

// CertDN is a distinguished name.
type CertDN struct {
	Text       string        `json:"text" doc:"CN=example.com, O=Example, C=CN"`
	Attributes []CertDNField `json:"attributes"`
}

// CertDNField is one attribute of a distinguished name.
type CertDNField struct {
	Type  string `json:"type" doc:"Short name such as CN, or the dotted OID of other attributes"`
	Value string `json:"value"`
}

// CertSAN lists the subject alternative names.
type CertSAN struct {
	DNS   []string `json:"dns"`
	IP    []string `json:"ip"`
	Email []string `json:"email"`
	URI   []string `json:"uri"`
}

// CertBasicConstraints of a certificate.
type CertBasicConstraints struct {
	Present    bool `json:"present"`
	IsCA       bool `json:"is_ca"`
	MaxPathLen *int `json:"max_path_len,omitempty" doc:"Absent when there is no limit"`
}

// CertExtension is an extension not shown by the other fields, as stored.
type CertExtension struct {
	OID      string   `json:"oid"`
	Name     string   `json:"name,omitempty" doc:"Known extensions: subject_key_id, authority_key_id, certificate_policies, sct_list, ct_poison, name_constraints, issuer_alt_name, tls_feature, netscape_cert_type, netscape_comment, policy_constraints, inhibit_any_policy, subject_info_access, freshest_crl"`
	Critical bool     `json:"critical"`
	Items    []string `json:"items,omitempty" doc:"Readable values, when the extension could be decoded"`
	Count    *int     `json:"count,omitempty" doc:"Number of entries, for lists such as SCTs"`
	Value    string   `json:"value" doc:"The raw value in hexadecimal"`
}

// CertInfo is one parsed certificate.
type CertInfo struct {
	Subject            CertDN               `json:"subject"`
	Issuer             CertDN               `json:"issuer"`
	Serial             string               `json:"serial" doc:"Colon-separated hexadecimal"`
	Version            int                  `json:"version"`
	NotBefore          time.Time            `json:"not_before"`
	NotAfter           time.Time            `json:"not_after"`
	SAN                CertSAN              `json:"san"`
	PublicKey          string               `json:"public_key" doc:"For example RSA 2048 or ECDSA P-256"`
	SignatureAlgorithm string               `json:"signature_algorithm" doc:"For example SHA256-RSA"`
	KeyUsage           []string             `json:"key_usage" doc:"digital_signature, content_commitment, key_encipherment, data_encipherment, key_agreement, cert_sign, crl_sign, encipher_only, decipher_only"`
	ExtKeyUsage        []string             `json:"ext_key_usage" doc:"server_auth, client_auth, code_signing, email_protection, time_stamping, ocsp_signing, any, ipsec_end_system, ipsec_tunnel, ipsec_user, microsoft_sgc, netscape_sgc, microsoft_commercial_code_signing, microsoft_kernel_code_signing, or a dotted OID"`
	BasicConstraints   CertBasicConstraints `json:"basic_constraints"`
	SHA1               string               `json:"sha1"`
	SHA256             string               `json:"sha256"`
	OCSP               []string             `json:"ocsp"`
	CRL                []string             `json:"crl"`
	IssuingCertURLs    []string             `json:"issuing_certificate_urls"`
	SelfSigned         bool                 `json:"self_signed"`
	Extensions         []CertExtension      `json:"extensions" doc:"Extensions not covered by the fields above"`
}

// Describe turns a bundle into its details.
func Describe(b *Bundle) CertDetails {
	d := CertDetails{
		Certificates:  make([]CertInfo, 0, len(b.Certs)),
		ChainLength:   b.ChainLen,
		ChainComplete: b.ChainComplete,
		Alias:         b.Alias,
	}
	for _, c := range b.Certs {
		d.Certificates = append(d.Certificates, describeCert(c))
	}
	if b.MissingIssuer != nil {
		dn := describeDN(b.MissingIssuer.Issuer)
		d.MissingIssuer = &dn
	}
	if b.Key != nil {
		d.PrivateKey = &CertKeyInfo{Algorithm: keyAlgorithm(publicOf(b.Key))}
	}
	return d
}

var dnNames = map[string]string{
	"2.5.4.3":                    "CN",
	"2.5.4.4":                    "SN",
	"2.5.4.5":                    "SERIALNUMBER",
	"2.5.4.6":                    "C",
	"2.5.4.7":                    "L",
	"2.5.4.8":                    "ST",
	"2.5.4.9":                    "STREET",
	"2.5.4.10":                   "O",
	"2.5.4.11":                   "OU",
	"2.5.4.12":                   "T",
	"2.5.4.15":                   "businessCategory",
	"2.5.4.17":                   "postalCode",
	"2.5.4.42":                   "GN",
	"2.5.4.97":                   "organizationIdentifier",
	"0.9.2342.19200300.100.1.1":  "UID",
	"0.9.2342.19200300.100.1.25": "DC",
	"1.2.840.113549.1.9.1":       "emailAddress",
	"1.3.6.1.4.1.311.60.2.1.1":   "jurisdictionL",
	"1.3.6.1.4.1.311.60.2.1.2":   "jurisdictionST",
	"1.3.6.1.4.1.311.60.2.1.3":   "jurisdictionC",
}

// describeDN lists the attributes most specific first, like OpenSSL's one-line form.
func describeDN(n pkix.Name) CertDN {
	dn := CertDN{Attributes: []CertDNField{}}
	parts := make([]string, 0, len(n.Names))
	for i := len(n.Names) - 1; i >= 0; i-- {
		a := n.Names[i]
		typ := a.Type.String()
		if short, ok := dnNames[typ]; ok {
			typ = short
		}
		val := attrValue(a.Value)
		dn.Attributes = append(dn.Attributes, CertDNField{Type: typ, Value: val})
		parts = append(parts, typ+"="+val)
	}
	dn.Text = strings.Join(parts, ", ")
	return dn
}

func attrValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return hexColon(x)
	default:
		if b, err := asn1.Marshal(v); err == nil {
			return "#" + hex.EncodeToString(b)
		}
		return ""
	}
}

func hexColon(b []byte) string {
	const digits = "0123456789ABCDEF"
	var sb strings.Builder
	for i, c := range b {
		if i > 0 {
			sb.WriteByte(':')
		}
		sb.WriteByte(digits[c>>4])
		sb.WriteByte(digits[c&0x0f])
	}
	return sb.String()
}

func keyAlgorithm(pub crypto.PublicKey) string {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		return "RSA " + strconv.Itoa(k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case ed25519.PublicKey:
		return "Ed25519"
	case *ecdh.PublicKey:
		return "ECDH"
	default:
		return "—"
	}
}

var keyUsageNames = []struct {
	bit  x509.KeyUsage
	name string
}{
	{x509.KeyUsageDigitalSignature, "digital_signature"},
	{x509.KeyUsageContentCommitment, "content_commitment"},
	{x509.KeyUsageKeyEncipherment, "key_encipherment"},
	{x509.KeyUsageDataEncipherment, "data_encipherment"},
	{x509.KeyUsageKeyAgreement, "key_agreement"},
	{x509.KeyUsageCertSign, "cert_sign"},
	{x509.KeyUsageCRLSign, "crl_sign"},
	{x509.KeyUsageEncipherOnly, "encipher_only"},
	{x509.KeyUsageDecipherOnly, "decipher_only"},
}

var extKeyUsageNames = map[x509.ExtKeyUsage]string{
	x509.ExtKeyUsageAny:                            "any",
	x509.ExtKeyUsageServerAuth:                     "server_auth",
	x509.ExtKeyUsageClientAuth:                     "client_auth",
	x509.ExtKeyUsageCodeSigning:                    "code_signing",
	x509.ExtKeyUsageEmailProtection:                "email_protection",
	x509.ExtKeyUsageIPSECEndSystem:                 "ipsec_end_system",
	x509.ExtKeyUsageIPSECTunnel:                    "ipsec_tunnel",
	x509.ExtKeyUsageIPSECUser:                      "ipsec_user",
	x509.ExtKeyUsageTimeStamping:                   "time_stamping",
	x509.ExtKeyUsageOCSPSigning:                    "ocsp_signing",
	x509.ExtKeyUsageMicrosoftServerGatedCrypto:     "microsoft_sgc",
	x509.ExtKeyUsageNetscapeServerGatedCrypto:      "netscape_sgc",
	x509.ExtKeyUsageMicrosoftCommercialCodeSigning: "microsoft_commercial_code_signing",
	x509.ExtKeyUsageMicrosoftKernelCodeSigning:     "microsoft_kernel_code_signing",
}

// Extensions shown by their own fields.
var classified = map[string]bool{
	"2.5.29.15":         true, // key usage
	"2.5.29.37":         true, // extended key usage
	"2.5.29.19":         true, // basic constraints
	"2.5.29.17":         true, // subject alternative names
	"2.5.29.31":         true, // CRL distribution points
	"1.3.6.1.5.5.7.1.1": true, // authority information access (OCSP, CA issuers)
}

var extensionNames = map[string]string{
	"2.5.29.14":               "subject_key_id",
	"2.5.29.35":               "authority_key_id",
	"2.5.29.32":               "certificate_policies",
	"2.5.29.30":               "name_constraints",
	"2.5.29.18":               "issuer_alt_name",
	"2.5.29.36":               "policy_constraints",
	"2.5.29.54":               "inhibit_any_policy",
	"2.5.29.46":               "freshest_crl",
	"1.3.6.1.5.5.7.1.11":      "subject_info_access",
	"1.3.6.1.5.5.7.1.24":      "tls_feature",
	"1.3.6.1.4.1.11129.2.4.2": "sct_list",
	"1.3.6.1.4.1.11129.2.4.3": "ct_poison",
	"2.16.840.1.113730.1.1":   "netscape_cert_type",
	"2.16.840.1.113730.1.13":  "netscape_comment",
}

// DescribeCert lists the fields of one certificate as the console shows them.
func DescribeCert(c *x509.Certificate) CertInfo { return describeCert(c) }

func describeCert(c *x509.Certificate) CertInfo {
	s1 := sha1.Sum(c.Raw)
	s256 := sha256.Sum256(c.Raw)
	info := CertInfo{
		Subject:            describeDN(c.Subject),
		Issuer:             describeDN(c.Issuer),
		Serial:             serial(c),
		Version:            c.Version,
		NotBefore:          c.NotBefore.UTC(),
		NotAfter:           c.NotAfter.UTC(),
		PublicKey:          keyAlgorithm(c.PublicKey),
		SignatureAlgorithm: c.SignatureAlgorithm.String(),
		KeyUsage:           []string{},
		ExtKeyUsage:        []string{},
		SHA1:               hexColon(s1[:]),
		SHA256:             hexColon(s256[:]),
		OCSP:               nonNil(c.OCSPServer),
		CRL:                nonNil(c.CRLDistributionPoints),
		IssuingCertURLs:    nonNil(c.IssuingCertificateURL),
		SelfSigned:         selfSigned(c),
		Extensions:         []CertExtension{},
		SAN: CertSAN{
			DNS:   nonNil(c.DNSNames),
			IP:    []string{},
			Email: nonNil(c.EmailAddresses),
			URI:   []string{},
		},
	}
	for _, ip := range c.IPAddresses {
		info.SAN.IP = append(info.SAN.IP, ip.String())
	}
	for _, u := range c.URIs {
		info.SAN.URI = append(info.SAN.URI, u.String())
	}
	for _, ku := range keyUsageNames {
		if c.KeyUsage&ku.bit != 0 {
			info.KeyUsage = append(info.KeyUsage, ku.name)
		}
	}
	for _, eku := range c.ExtKeyUsage {
		if name, ok := extKeyUsageNames[eku]; ok {
			info.ExtKeyUsage = append(info.ExtKeyUsage, name)
		}
	}
	for _, oid := range c.UnknownExtKeyUsage {
		info.ExtKeyUsage = append(info.ExtKeyUsage, oid.String())
	}
	if c.BasicConstraintsValid {
		info.BasicConstraints = CertBasicConstraints{Present: true, IsCA: c.IsCA}
		if c.IsCA && (c.MaxPathLen > 0 || c.MaxPathLenZero) {
			n := max(c.MaxPathLen, 0)
			info.BasicConstraints.MaxPathLen = &n
		}
	}
	for _, e := range c.Extensions {
		oid := e.Id.String()
		if classified[oid] {
			continue
		}
		info.Extensions = append(info.Extensions, describeExtension(c, oid, e))
	}
	return info
}

func describeExtension(c *x509.Certificate, oid string, e pkix.Extension) CertExtension {
	x := CertExtension{OID: oid, Name: extensionNames[oid], Critical: e.Critical, Value: hex.EncodeToString(e.Value)}
	switch x.Name {
	case "subject_key_id":
		x.Items = []string{hexColon(c.SubjectKeyId)}
	case "authority_key_id":
		x.Items = []string{hexColon(c.AuthorityKeyId)}
	case "certificate_policies":
		for _, p := range c.Policies {
			x.Items = append(x.Items, p.String())
		}
	case "sct_list":
		if n, ok := countSCTs(e.Value); ok {
			x.Count = &n
		}
	default:
		// Strings are shown as text.
		var raw asn1.RawValue
		if rest, err := asn1.Unmarshal(e.Value, &raw); err == nil && len(rest) == 0 && raw.Class == asn1.ClassUniversal {
			switch raw.Tag {
			case asn1.TagUTF8String, asn1.TagPrintableString, asn1.TagIA5String, asn1.TagT61String:
				if utf8.Valid(raw.Bytes) {
					x.Items = []string{string(raw.Bytes)}
				}
			}
		}
	}
	return x
}

// countSCTs counts the entries of a TLS-encoded SignedCertificateTimestampList
// wrapped in an OCTET STRING.
func countSCTs(v []byte) (int, bool) {
	var list []byte
	if rest, err := asn1.Unmarshal(v, &list); err != nil || len(rest) > 0 || len(list) < 2 {
		return 0, false
	}
	total := int(list[0])<<8 | int(list[1])
	b := list[2:]
	if total != len(b) {
		return 0, false
	}
	n := 0
	for len(b) > 0 {
		if len(b) < 2 {
			return 0, false
		}
		l := int(b[0])<<8 | int(b[1])
		if len(b) < 2+l {
			return 0, false
		}
		b = b[2+l:]
		n++
	}
	return n, true
}

func serial(c *x509.Certificate) string {
	if c.SerialNumber == nil {
		return ""
	}
	b := c.SerialNumber.Bytes()
	if len(b) == 0 {
		b = []byte{0}
	}
	s := hexColon(b)
	if c.SerialNumber.Sign() < 0 {
		s = "-" + s
	}
	return s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// SuggestCategory guesses the category of an upload from its content: web,
// mobile, payment or client. Members can change it before saving.
func SuggestCategory(b *Bundle) string {
	if len(b.Certs) == 0 || b.Format == FormatJKS {
		return CategoryMobile
	}
	leaf := b.Certs[0]
	names := strings.ToLower(leaf.Subject.String() + " " + leaf.Issuer.String())
	switch {
	case strings.Contains(names, "apple") || strings.Contains(names, "iphone"):
		return CategoryMobile
	case containsAny(names, "tenpay", "wechat", "微信", "财付通", "alipay", "支付宝", "unionpay", "银联"):
		return CategoryPayment
	}
	for _, u := range leaf.ExtKeyUsage {
		if u == x509.ExtKeyUsageServerAuth {
			return CategoryWeb
		}
	}
	if len(leaf.DNSNames) > 0 {
		return CategoryWeb
	}
	for _, u := range leaf.ExtKeyUsage {
		if u == x509.ExtKeyUsageClientAuth {
			return CategoryClient
		}
	}
	return CategoryWeb
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// Categories of hosted certificates.
const (
	CategoryWeb     = "web"
	CategoryMobile  = "mobile"
	CategoryPayment = "payment"
	CategoryClient  = "client"
)

// Categories in display order.
var Categories = []string{CategoryWeb, CategoryMobile, CategoryPayment, CategoryClient}
