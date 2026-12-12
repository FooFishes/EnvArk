package ca

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"fmt"
	"math/big"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// Revocation reasons, as RFC 5280 numbers them.
var Reasons = map[string]int{
	"unspecified":            0,
	"key_compromise":         1,
	"ca_compromise":          2,
	"affiliation_changed":    3,
	"superseded":             4,
	"cessation_of_operation": 5,
}

// ReasonNames lists the reasons in the order the console offers them.
var ReasonNames = []string{"unspecified", "key_compromise", "ca_compromise", "affiliation_changed", "superseded", "cessation_of_operation"}

// CRL timing: a CRL stays valid for CRLValidity, and is signed anew on the
// first request once CRLRefresh has passed, as well as at every revocation.
const (
	CRLValidity = 7 * 24 * time.Hour
	CRLRefresh  = 24 * time.Hour
)

// CRLPath is where the CRL of a CA is served, below the API prefix.
func CRLPath(id uuid.UUID) string { return "/crl/" + id.String() }

// SerialHex is the serial of a certificate as lowercase hex, as revocations store it.
func SerialHex(c *x509.Certificate) string { return c.SerialNumber.Text(16) }

// SignCRL signs the revocation list of c with its key, numbered number.
func SignCRL(issuer *Issuer, number int64, entries []gen.CaRevocation, now time.Time) ([]byte, error) {
	list := &x509.RevocationList{
		Number:     big.NewInt(number),
		ThisUpdate: now.Add(-time.Minute),
		NextUpdate: now.Add(CRLValidity),
	}
	for _, e := range entries {
		n, ok := new(big.Int).SetString(e.Serial, 16)
		if !ok {
			return nil, fmt.Errorf("revocation %s: bad serial %q", e.ID, e.Serial)
		}
		list.RevokedCertificateEntries = append(list.RevokedCertificateEntries, x509.RevocationListEntry{
			SerialNumber: n, RevocationTime: e.RevokedAt, ReasonCode: Reasons[e.Reason],
		})
	}
	return x509.CreateRevocationList(rand.Reader, list, issuer.Cert, issuer.Key)
}

// issuerOf opens the certificate and key of a CA row.
func issuerOf(orgKey crypto.Key, c gen.CertificateAuthority) (*Issuer, error) {
	cert, err := x509.ParseCertificate(c.Certificate)
	if err != nil {
		return nil, err
	}
	key, err := OpenKey(orgKey, c.ID, c.PrivateKey)
	if err != nil {
		return nil, err
	}
	return &Issuer{Cert: cert, Key: key}, nil
}

// resign signs a new CRL for the CA with id inside q's transaction, holding
// the CA row so concurrent signers number their lists in turn. With fresh
// set, a CRL signed less than CRLRefresh ago is kept.
func (s *Service) resign(ctx context.Context, q *gen.Queries, id uuid.UUID, fresh bool) ([]byte, error) {
	c, err := q.LockCA(ctx, id)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if fresh && c.Crl != nil && c.CrlSignedAt != nil && now.Sub(*c.CrlSignedAt) < CRLRefresh {
		return c.Crl, nil
	}
	org, err := q.GetOrgByID(ctx, c.OrgID)
	if err != nil {
		return nil, err
	}
	orgKey, err := s.Keys.UnwrapOrgKey(org.ID, org.MasterKey)
	if err != nil {
		return nil, err
	}
	issuer, err := issuerOf(orgKey, c)
	if err != nil {
		return nil, err
	}
	entries, err := q.ListRevocations(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	der, err := SignCRL(issuer, c.CrlNumber+1, entries, now)
	if err != nil {
		return nil, err
	}
	if err := q.SaveCRL(ctx, gen.SaveCRLParams{ID: c.ID, Crl: der, CrlNumber: c.CrlNumber + 1, SignedAt: &now}); err != nil {
		return nil, err
	}
	return der, nil
}

// currentCRL returns the CRL of a CA, signing one when none is fresh.
func (s *Service) currentCRL(ctx context.Context, id uuid.UUID) ([]byte, error) {
	var der []byte
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		var err error
		der, err = s.resign(ctx, q, id, true)
		return err
	})
	return der, err
}
