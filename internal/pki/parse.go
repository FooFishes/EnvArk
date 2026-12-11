// Package pki hosts certificates uploaded by members: parsing, encrypted
// storage, versions, export to other formats and expiry reminders.
package pki

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pavlo-v-chernykh/keystore-go/v4"
	"software.sslmate.com/src/go-pkcs12"
)

// Source formats of an upload.
const (
	FormatPEM    = "pem"
	FormatDER    = "der"
	FormatPKCS12 = "pkcs12"
	FormatJKS    = "jks"
	// FormatPKCS8 is a private key without a certificate, such as an Apple .p8 key.
	FormatPKCS8 = "pkcs8"
)

// Error codes of uploads that cannot be read. Clients show their own text for each.
const (
	CodeUnreadable          = "cert_unreadable"
	CodeUnsupported         = "cert_unsupported"
	CodePasswordRequired    = "cert_password_required"
	CodePasswordIncorrect   = "cert_password_incorrect"
	CodeKeyPasswordRequired = "cert_key_password_required"
	CodeKeyPasswordWrong    = "cert_key_password_incorrect"
	CodeKeyMismatch         = "cert_key_mismatch"
	CodeMultipleKeys        = "cert_multiple_keys"
	CodeKeyPresent          = "cert_key_present"
	CodeEmpty               = "cert_empty"
)

// ParseError says why an upload cannot be read. Field names the input that
// caused it: file, password, key_file or key_password.
type ParseError struct {
	Code   string
	Field  string
	Detail string
}

func (e *ParseError) Error() string { return e.Code + ": " + e.Detail }

func fileErr(code, detail string) *ParseError {
	return &ParseError{Code: code, Field: "file", Detail: detail}
}

// Input is one upload: the file, an optional separate private key file and
// the passwords that open them.
type Input struct {
	File        []byte
	Password    string
	KeyFile     []byte
	KeyPassword string
	// Roots decides whether a chain that ends without its root is complete.
	// Nil uses the system trust store.
	Roots *x509.CertPool
	// Now is used to pick a time at which to check the chain; zero means time.Now.
	Now time.Time
}

// Bundle is what an upload holds, normalized.
type Bundle struct {
	// Format of the uploaded file.
	Format string
	// Certs starts with the leaf, followed by its issuers in order, followed
	// by any other certificates of the upload.
	Certs []*x509.Certificate
	// ChainLen is how many of Certs form the chain starting at the leaf.
	ChainLen int
	// ChainComplete is true when the chain reaches a self-signed or trusted root.
	ChainComplete bool
	// MissingIssuer is the issuer of the last certificate of an incomplete chain.
	MissingIssuer *x509.Certificate
	// Key is the private key, or nil.
	Key crypto.PrivateKey
	// Alias is the alias of the key entry in a JKS upload.
	Alias string
}

// Parse reads an upload in any supported format.
func Parse(in Input) (*Bundle, error) {
	// Binary formats end with digests that may look like white space: only
	// text is trimmed.
	if len(bytes.TrimSpace(in.File)) == 0 {
		return nil, fileErr(CodeEmpty, "file is empty")
	}
	p, err := readFile(in.File, in)
	if err != nil {
		return nil, err
	}
	if len(in.KeyFile) > 0 {
		if len(p.keys) > 0 {
			return nil, &ParseError{Code: CodeKeyPresent, Field: "key_file", Detail: "the file already holds a private key"}
		}
		keys, err := readKeyFile(in.KeyFile, in.KeyPassword)
		if err != nil {
			return nil, err
		}
		p.keys = keys
	}
	return assemble(p, in)
}

// parsed is the raw content of an upload before it is put in order.
type parsed struct {
	format string
	certs  []*x509.Certificate
	keys   []crypto.PrivateKey
	alias  string
}

var (
	jksMagic   = []byte{0xfe, 0xed, 0xfe, 0xed}
	jceksMagic = []byte{0xce, 0xce, 0xce, 0xce}
)

func readFile(data []byte, in Input) (*parsed, error) {
	switch {
	case bytes.Contains(data, []byte("-----BEGIN ")):
		return readPEM(data, in.Password, "password")
	case bytes.HasPrefix(data, jksMagic):
		return readJKS(data, in.Password, in.KeyPassword)
	case bytes.HasPrefix(data, jceksMagic):
		return nil, fileErr(CodeUnsupported, "JCEKS key stores are not supported")
	case data[0] == 0x30:
		return readDER(data, in.Password)
	}
	// A base64 text of a binary file, as kept in CI variables.
	if raw, err := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(data), nil))); err == nil && len(raw) > 0 {
		if raw[0] == 0x30 || bytes.HasPrefix(raw, jksMagic) || bytes.Contains(raw, []byte("-----BEGIN ")) {
			return readFile(raw, in)
		}
	}
	return nil, fileErr(CodeUnreadable, "not a certificate, key store or private key")
}

func readKeyFile(data []byte, password string) ([]crypto.PrivateKey, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &ParseError{Code: CodeEmpty, Field: "key_file", Detail: "key file is empty"}
	}
	var p *parsed
	var err error
	if bytes.Contains(data, []byte("-----BEGIN ")) {
		p, err = readPEM(data, password, "key_password")
	} else if key, kerr := parseKeyDER(data); kerr == nil {
		p = &parsed{keys: []crypto.PrivateKey{key}}
	} else {
		err = &ParseError{Code: CodeUnreadable, Field: "key_file", Detail: "not a private key"}
	}
	if err != nil {
		var pe *ParseError
		if errors.As(err, &pe) && pe.Field == "file" {
			pe.Field = "key_file"
		}
		return nil, err
	}
	if len(p.certs) > 0 || len(p.keys) == 0 {
		return nil, &ParseError{Code: CodeUnreadable, Field: "key_file", Detail: "the key file must hold one private key only"}
	}
	return p.keys, nil
}

// readPEM reads every certificate and private key of a PEM text.
// passwordField names the input whose password opens encrypted keys.
func readPEM(data []byte, password, passwordField string) (*parsed, error) {
	p := &parsed{format: FormatPEM}
	known := false
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch block.Type {
		case "CERTIFICATE", "X509 CERTIFICATE", "TRUSTED CERTIFICATE":
			known = true
			der := block.Bytes
			// OpenSSL trusted certificates carry trust settings after the certificate.
			var raw asn1.RawValue
			if _, err := asn1.Unmarshal(der, &raw); err == nil {
				der = raw.FullBytes
			}
			c, err := x509.ParseCertificate(der)
			if err != nil {
				return nil, fileErr(CodeUnreadable, "certificate: "+err.Error())
			}
			p.certs = append(p.certs, c)
		case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY":
			known = true
			der := block.Bytes
			//nolint:staticcheck // Legacy encrypted PEM keys are still produced by OpenSSL 1.x.
			if x509.IsEncryptedPEMBlock(block) {
				if password == "" {
					return nil, &ParseError{Code: passwordCode(passwordField, true), Field: passwordField, Detail: "the private key is encrypted"}
				}
				var err error
				//nolint:staticcheck // See above.
				der, err = x509.DecryptPEMBlock(block, []byte(password))
				if err != nil {
					return nil, &ParseError{Code: passwordCode(passwordField, false), Field: passwordField, Detail: "cannot decrypt the private key"}
				}
			}
			key, err := parseKeyDER(der)
			if err != nil {
				return nil, fileErr(CodeUnreadable, "private key: "+err.Error())
			}
			p.keys = append(p.keys, key)
		case "ENCRYPTED PRIVATE KEY":
			known = true
			if password == "" {
				return nil, &ParseError{Code: passwordCode(passwordField, true), Field: passwordField, Detail: "the private key is encrypted"}
			}
			der, err := decryptPKCS8(block.Bytes, password)
			if errors.Is(err, errUnsupportedEncryption) {
				return nil, fileErr(CodeUnsupported, err.Error())
			}
			if err != nil {
				return nil, &ParseError{Code: passwordCode(passwordField, false), Field: passwordField, Detail: "cannot decrypt the private key"}
			}
			key, err := parseKeyDER(der)
			if err != nil {
				return nil, &ParseError{Code: passwordCode(passwordField, false), Field: passwordField, Detail: "cannot decrypt the private key"}
			}
			p.keys = append(p.keys, key)
		case "PKCS7", "CMS", "CERTIFICATE REQUEST", "NEW CERTIFICATE REQUEST", "DSA PRIVATE KEY", "OPENSSH PRIVATE KEY":
			return nil, fileErr(CodeUnsupported, block.Type+" blocks are not supported")
		}
	}
	if !known {
		return nil, fileErr(CodeUnreadable, "no certificate or private key in the PEM text")
	}
	return p, nil
}

func passwordCode(field string, missing bool) string {
	switch {
	case field == "key_password" && missing:
		return CodeKeyPasswordRequired
	case field == "key_password":
		return CodeKeyPasswordWrong
	case missing:
		return CodePasswordRequired
	default:
		return CodePasswordIncorrect
	}
}

// readDER reads binary DER certificates, a PKCS#12 file or a DER private key.
func readDER(data []byte, password string) (*parsed, error) {
	if certs, err := x509.ParseCertificates(data); err == nil && len(certs) > 0 {
		return &parsed{format: FormatDER, certs: certs}, nil
	}
	if key, err := parseKeyDER(data); err == nil {
		return &parsed{format: FormatDER, keys: []crypto.PrivateKey{key}}, nil
	}
	if p, err, ok := readPKCS12(data, password); ok {
		return p, err
	}
	return nil, fileErr(CodeUnreadable, "not a certificate, PKCS#12 file or private key")
}

// readPKCS12 reports ok=false when data is not a PKCS#12 file at all.
func readPKCS12(data []byte, password string) (*parsed, error, bool) {
	key, leaf, cas, err := pkcs12.DecodeChain(data, password)
	if err == nil {
		return &parsed{format: FormatPKCS12, certs: append([]*x509.Certificate{leaf}, cas...), keys: []crypto.PrivateKey{key}}, nil, true
	}
	if strings.Contains(err.Error(), "error reading P12 data") {
		return nil, nil, false
	}
	if errors.Is(err, pkcs12.ErrIncorrectPassword) || errors.Is(err, pkcs12.ErrDecryption) {
		if password == "" {
			return nil, &ParseError{Code: CodePasswordRequired, Field: "password", Detail: "the file is protected by a password"}, true
		}
		return nil, &ParseError{Code: CodePasswordIncorrect, Field: "password", Detail: "the password does not open the file"}, true
	}
	if strings.Contains(err.Error(), "private key missing") {
		if certs, terr := pkcs12.DecodeTrustStore(data, password); terr == nil && len(certs) > 0 {
			return &parsed{format: FormatPKCS12, certs: certs}, nil, true
		}
		return nil, fileErr(CodeUnsupported, "PKCS#12 files without a private key must be Java trust stores"), true
	}
	if strings.Contains(err.Error(), "exactly one key bag") {
		return nil, fileErr(CodeMultipleKeys, "the file holds more than one private key"), true
	}
	var ni pkcs12.NotImplementedError
	if errors.As(err, &ni) {
		return nil, fileErr(CodeUnsupported, err.Error()), true
	}
	return nil, fileErr(CodeUnreadable, err.Error()), true
}

// readJKS reads a Java key store. The key entry opens with keyPassword, or
// with the store password when keyPassword is empty.
func readJKS(data []byte, password, keyPassword string) (*parsed, error) {
	ks := keystore.New(keystore.WithOrderedAliases(), keystore.WithCaseExactAliases())
	if err := ks.Load(bytes.NewReader(data), []byte(password)); err != nil {
		if strings.Contains(err.Error(), "invalid digest") {
			if password == "" {
				return nil, &ParseError{Code: CodePasswordRequired, Field: "password", Detail: "the key store is protected by a password"}
			}
			return nil, &ParseError{Code: CodePasswordIncorrect, Field: "password", Detail: "the password does not open the key store"}
		}
		return nil, fileErr(CodeUnreadable, "key store: "+err.Error())
	}
	p := &parsed{format: FormatJKS}
	var keyAliases []string
	for _, a := range ks.Aliases() {
		if ks.IsPrivateKeyEntry(a) {
			keyAliases = append(keyAliases, a)
		} else if e, err := ks.GetTrustedCertificateEntry(a); err == nil {
			c, err := x509.ParseCertificate(e.Certificate.Content)
			if err != nil {
				return nil, fileErr(CodeUnreadable, "certificate "+a+": "+err.Error())
			}
			p.certs = append(p.certs, c)
		}
	}
	if len(keyAliases) > 1 {
		return nil, fileErr(CodeMultipleKeys, "the key store holds more than one private key entry")
	}
	if len(keyAliases) == 1 {
		alias := keyAliases[0]
		kp := keyPassword
		if kp == "" {
			kp = password
		}
		e, err := ks.GetPrivateKeyEntry(alias, []byte(kp))
		if err != nil {
			code := CodeKeyPasswordWrong
			if keyPassword == "" {
				code = CodeKeyPasswordRequired
			}
			return nil, &ParseError{Code: code, Field: "key_password", Detail: "the key entry has its own password"}
		}
		key, err := parseKeyDER(e.PrivateKey)
		if err != nil {
			return nil, fileErr(CodeUnsupported, "private key: "+err.Error())
		}
		var chain []*x509.Certificate
		for _, c := range e.CertificateChain {
			if c.Type != "" && c.Type != "X509" && c.Type != "X.509" {
				continue
			}
			cert, err := x509.ParseCertificate(c.Content)
			if err != nil {
				return nil, fileErr(CodeUnreadable, "certificate of "+alias+": "+err.Error())
			}
			chain = append(chain, cert)
		}
		p.certs = append(chain, p.certs...)
		p.keys = []crypto.PrivateKey{key}
		p.alias = alias
	}
	return p, nil
}

func parseKeyDER(der []byte) (crypto.PrivateKey, error) {
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(der); err == nil {
		return k, nil
	}
	return nil, errors.New("not a PKCS#8, PKCS#1 or SEC 1 private key")
}

// publicOf returns the public half of a private key.
func publicOf(key crypto.PrivateKey) crypto.PublicKey {
	if s, ok := key.(interface{ Public() crypto.PublicKey }); ok {
		return s.Public()
	}
	return nil
}

func sameKey(a, b crypto.PublicKey) bool {
	e, ok := a.(interface{ Equal(crypto.PublicKey) bool })
	return ok && b != nil && e.Equal(b)
}

// assemble puts the parsed content in order: leaf, chain, others.
func assemble(p *parsed, in Input) (*Bundle, error) {
	certs := dedupeCerts(p.certs)
	keys := dedupeKeys(p.keys)
	if len(certs) == 0 && len(keys) == 0 {
		return nil, fileErr(CodeEmpty, "no certificate or private key")
	}
	if len(keys) > 1 {
		return nil, fileErr(CodeMultipleKeys, "more than one private key")
	}
	b := &Bundle{Format: p.format, Alias: p.alias}
	if len(keys) == 1 {
		b.Key = keys[0]
		switch b.Key.(type) {
		case *rsa.PrivateKey, *ecdsa.PrivateKey, ed25519.PrivateKey:
		default:
			return nil, fileErr(CodeUnsupported, fmt.Sprintf("private keys of type %T are not supported", b.Key))
		}
	}
	if len(certs) == 0 {
		b.Format = FormatPKCS8
		return b, nil
	}

	leaf := -1
	if b.Key != nil {
		pub := publicOf(b.Key)
		leaf = slices.IndexFunc(certs, func(c *x509.Certificate) bool { return sameKey(pub, c.PublicKey) })
		if leaf < 0 {
			field := "file"
			if len(in.KeyFile) > 0 {
				field = "key_file"
			}
			return nil, &ParseError{Code: CodeKeyMismatch, Field: field, Detail: "the private key does not belong to any certificate"}
		}
	} else {
		// The leaf is the first certificate that issued none of the others.
		leaf = slices.IndexFunc(certs, func(c *x509.Certificate) bool {
			return !slices.ContainsFunc(certs, func(d *x509.Certificate) bool { return d != c && issued(c, d) })
		})
		if leaf < 0 {
			leaf = 0
		}
	}

	chain := []*x509.Certificate{certs[leaf]}
	rest := slices.Delete(slices.Clone(certs), leaf, leaf+1)
	complete := false
	for {
		cur := chain[len(chain)-1]
		if selfSigned(cur) {
			complete = true
			break
		}
		i := slices.IndexFunc(rest, func(c *x509.Certificate) bool { return issued(c, cur) })
		if i < 0 {
			complete = trusted(cur, chain, in)
			if !complete {
				b.MissingIssuer = cur
			}
			break
		}
		chain = append(chain, rest[i])
		rest = slices.Delete(rest, i, i+1)
	}
	b.Certs = append(chain, rest...)
	b.ChainLen = len(chain)
	b.ChainComplete = complete
	return b, nil
}

// issued reports whether parent signed child.
func issued(parent, child *x509.Certificate) bool {
	return bytes.Equal(child.RawIssuer, parent.RawSubject) && child.CheckSignatureFrom(parent) == nil
}

func selfSigned(c *x509.Certificate) bool {
	return bytes.Equal(c.RawIssuer, c.RawSubject) && c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
}

// trusted reports whether the top of a chain is issued by a trusted root.
func trusted(top *x509.Certificate, chain []*x509.Certificate, in Input) bool {
	roots := in.Roots
	if roots == nil {
		var err error
		if roots, err = x509.SystemCertPool(); err != nil {
			return false
		}
	}
	inter := x509.NewCertPool()
	for _, c := range chain {
		inter.AddCert(c)
	}
	// Check at a time the certificate was valid, so that expired uploads still
	// tell whether their chain is complete.
	at := in.Now
	if at.IsZero() {
		at = time.Now()
	}
	if at.Before(top.NotBefore) || at.After(top.NotAfter) {
		at = top.NotBefore.Add(top.NotAfter.Sub(top.NotBefore) / 2)
	}
	_, err := top.Verify(x509.VerifyOptions{
		Roots: roots, Intermediates: inter, CurrentTime: at,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	return err == nil
}

func dedupeCerts(in []*x509.Certificate) []*x509.Certificate {
	out := make([]*x509.Certificate, 0, len(in))
	for _, c := range in {
		if !slices.ContainsFunc(out, func(d *x509.Certificate) bool { return d.Equal(c) }) {
			out = append(out, c)
		}
	}
	return out
}

func dedupeKeys(in []crypto.PrivateKey) []crypto.PrivateKey {
	out := make([]crypto.PrivateKey, 0, len(in))
	for _, k := range in {
		if !slices.ContainsFunc(out, func(o crypto.PrivateKey) bool { return sameKey(publicOf(o), publicOf(k)) }) {
			out = append(out, k)
		}
	}
	return out
}
