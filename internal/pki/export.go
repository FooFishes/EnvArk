package pki

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"strconv"
	"time"

	"github.com/pavlo-v-chernykh/keystore-go/v4"
	"software.sslmate.com/src/go-pkcs12"
)

// Export formats.
const (
	ExportPEM    = "pem"
	ExportPKCS12 = "pkcs12"
	ExportJKS    = "jks"
	ExportBase64 = "base64"
)

// ExportFormats in display order.
var ExportFormats = []string{ExportPEM, ExportPKCS12, ExportJKS, ExportBase64}

// MinExportPassword is the shortest password a PKCS#12 or JKS export accepts;
// Java's keytool refuses shorter key store passwords.
const MinExportPassword = 6

// ErrNoCertificate means the format needs a certificate and the upload has none.
var ErrNoCertificate = errors.New("pki: the format needs a certificate")

// ErrNothingToExport means the export would be empty: a key without a
// certificate, exported without its key.
var ErrNothingToExport = errors.New("pki: nothing to export")

// NeedsPassword reports whether the format is protected by an export password.
func NeedsPassword(format string) bool { return format == ExportPKCS12 || format == ExportJKS }

// Available lists the export formats that can hold the bundle.
func Available(hasCerts bool) []string {
	if hasCerts {
		return ExportFormats
	}
	return []string{ExportPEM, ExportBase64}
}

// CertExtension is the file name extension of an export.
func FileExtension(format string) string {
	switch format {
	case ExportPKCS12:
		return ".p12"
	case ExportJKS:
		return ".jks"
	case ExportBase64:
		return ".txt"
	default:
		return ".pem"
	}
}

// Export writes the bundle in the format. withKey includes the private key.
// alias names the JKS entry.
func Export(b *Bundle, format, password string, withKey bool, alias string) ([]byte, error) {
	key := b.Key
	if !withKey {
		key = nil
	}
	if len(b.Certs) == 0 && key == nil {
		return nil, ErrNothingToExport
	}
	switch format {
	case ExportPEM:
		return encodePEM(b.Certs, key)
	case ExportBase64:
		p, err := encodePEM(b.Certs, key)
		if err != nil {
			return nil, err
		}
		return []byte(base64.StdEncoding.EncodeToString(p)), nil
	case ExportPKCS12:
		if len(b.Certs) == 0 {
			return nil, ErrNoCertificate
		}
		if key != nil {
			return pkcs12.Modern.Encode(key, b.Certs[0], b.Certs[1:], password)
		}
		return pkcs12.Modern.EncodeTrustStore(b.Certs, password)
	case ExportJKS:
		if len(b.Certs) == 0 {
			return nil, ErrNoCertificate
		}
		return encodeJKS(b, key, password, alias)
	}
	return nil, errors.New("pki: unknown export format " + format)
}

func encodePEM(certs []*x509.Certificate, key any) ([]byte, error) {
	var buf bytes.Buffer
	for _, c := range certs {
		if err := pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}); err != nil {
			return nil, err
		}
	}
	if key != nil {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		if err := pem.Encode(&buf, &pem.Block{Type: "PRIVATE KEY", Bytes: der}); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

func encodeJKS(b *Bundle, key any, password, alias string) ([]byte, error) {
	if b.Alias != "" {
		alias = b.Alias
	}
	ks := keystore.New(keystore.WithOrderedAliases(), keystore.WithCaseExactAliases())
	now := time.Now()
	certs := b.Certs
	if key != nil {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		n := max(b.ChainLen, 1)
		chain := make([]keystore.Certificate, 0, n)
		for _, c := range certs[:n] {
			chain = append(chain, keystore.Certificate{Type: "X509", Content: c.Raw})
		}
		if err := ks.SetPrivateKeyEntry(alias, keystore.PrivateKeyEntry{CreationTime: now, PrivateKey: der, CertificateChain: chain}, []byte(password)); err != nil {
			return nil, err
		}
		certs = certs[n:]
	}
	// Other certificates follow as trusted entries: alias, alias-2, alias-3…
	first := 1
	if key != nil {
		first = 2
	}
	for i, c := range certs {
		name := alias
		if n := first + i; n > 1 {
			name = alias + "-" + strconv.Itoa(n)
		}
		if err := ks.SetTrustedCertificateEntry(name, keystore.TrustedCertificateEntry{
			CreationTime: now, Certificate: keystore.Certificate{Type: "X509", Content: c.Raw},
		}); err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	if err := ks.Store(&buf, []byte(password)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Seal and unseal: a bundle is stored as one PEM document holding the
// certificates in order and the private key.

// Encode returns the stored form of a bundle.
func Encode(b *Bundle) ([]byte, error) { return encodePEM(b.Certs, b.Key) }

// Decode reads the stored form back. Format, chain and alias come from the
// version's details.
func Decode(stored []byte, d CertDetails, format string) (*Bundle, error) {
	b := &Bundle{Format: format, ChainLen: d.ChainLength, ChainComplete: d.ChainComplete, Alias: d.Alias}
	rest := stored
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch block.Type {
		case "CERTIFICATE":
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
			b.Certs = append(b.Certs, c)
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, err
			}
			b.Key = k
		}
	}
	return b, nil
}
