package gateway

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
	"uuid"

	ecrypto "github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/gateway/wire"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Validity of the certificates the gateway CA issues itself.
const (
	caTTL     = 20 * 365 * 24 * time.Hour
	serverTTL = 90 * 24 * time.Hour
	// serverRenew: the server certificate is replaced this long before expiry.
	serverRenew = 30 * 24 * time.Hour
)

func caKeyAAD() []byte { return []byte("envark/gateway-ca/v1") }

// authority signs gateway and server certificates. It is loaded once, made
// on first use.
type authority struct {
	cert *x509.Certificate
	key  crypto.Signer
	pool *x509.CertPool

	mu     sync.Mutex
	server *tls.Certificate
}

// loadCA reads the gateway CA, creating it the first time.
func loadCA(ctx context.Context, d *db.DB, keys *seal.Keyring) (*authority, error) {
	row, err := d.GetGatewayCA(ctx)
	if db.IsNotFound(err) {
		if err = createCA(ctx, d, keys); err != nil {
			return nil, err
		}
		row, err = d.GetGatewayCA(ctx)
	}
	if err != nil {
		return nil, err
	}
	sys, err := systemKey(ctx, d, keys)
	if err != nil {
		return nil, err
	}
	der, err := ecrypto.Open(sys, row.KeySealed, caKeyAAD())
	if err != nil {
		return nil, fmt.Errorf("gateway CA key: %w", err)
	}
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	signer, ok := k.(crypto.Signer)
	if !ok {
		return nil, errors.New("gateway CA key cannot sign")
	}
	cert, err := x509.ParseCertificate(row.Cert)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &authority{cert: cert, key: signer, pool: pool}, nil
}

func systemKey(ctx context.Context, d *db.DB, keys *seal.Keyring) (ecrypto.Key, error) {
	inst, err := d.GetInstance(ctx)
	if err != nil {
		return ecrypto.Key{}, err
	}
	return keys.UnwrapSystemKey(inst.SystemKey)
}

func createCA(ctx context.Context, d *db.DB, keys *seal.Keyring) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          newSerial(),
		Subject:               pkix.Name{CommonName: "EnvArk Gateway CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(caTTL),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	sys, err := systemKey(ctx, d, keys)
	if err != nil {
		return err
	}
	// Two servers starting together: the first insert wins, both read it.
	return d.CreateGatewayCA(ctx, gen.CreateGatewayCAParams{Cert: der, KeySealed: ecrypto.Seal(sys, pk, caKeyAAD())})
}

func newSerial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n.Add(n, big.NewInt(1))
}

// serialText is how a serial is stored.
func serialText(n *big.Int) string { return n.Text(16) }

// signGateway issues the client certificate of a gateway for a DER request.
// The certificate names the gateway by its id.
func (a *authority) signGateway(csrDER []byte, gatewayID uuid.UUID, now time.Time) (der []byte, serial string, notAfter time.Time, err error) {
	if err := checkCSR(csrDER); err != nil {
		return nil, "", time.Time{}, err
	}
	csr, _ := x509.ParseCertificateRequest(csrDER)
	sn := newSerial()
	notAfter = now.Add(wire.CertTTL)
	tmpl := &x509.Certificate{
		SerialNumber: sn,
		Subject:      pkix.Name{CommonName: gatewayID.String()},
		NotBefore:    now.Add(-5 * time.Minute),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err = x509.CreateCertificate(rand.Reader, tmpl, a.cert, csr.PublicKey, a.key)
	return der, serialText(sn), notAfter, err
}

// checkCSR accepts a request signed by its own ECDSA P-256 or P-384 key.
func checkCSR(der []byte) error {
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return err
	}
	if err := csr.CheckSignature(); err != nil {
		return err
	}
	k, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || (k.Curve != elliptic.P256() && k.Curve != elliptic.P384()) {
		return errors.New("the key must be ECDSA P-256 or P-384")
	}
	return nil
}

// serverCert is the certificate of the gateway port, replaced before it
// expires. Its key lives only in memory.
func (a *authority) serverCert(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.server != nil && a.server.Leaf != nil && now.Before(a.server.Leaf.NotAfter.Add(-serverRenew)) {
		return a.server, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: newSerial(),
		Subject:      pkix.Name{CommonName: wire.ServerName},
		DNSNames:     []string{wire.ServerName},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(serverTTL),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	a.server = &tls.Certificate{Certificate: [][]byte{der, a.cert.Raw}, PrivateKey: key, Leaf: leaf}
	return a.server, nil
}
