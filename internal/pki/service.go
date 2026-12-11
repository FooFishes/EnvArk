package pki

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"uuid"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// MaxFileSize caps an uploaded certificate or key file.
const MaxFileSize = 1 << 20

// The settings item that grants hosted certificates: view lists, shows and
// downloads certificates without their private keys; edit uploads, deletes
// and downloads with private keys.
const itemHosted = "certificates.hosted"

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// Error codes of this package besides the parse errors.
const (
	CodeFormatUnavailable      = "format_unavailable"
	CodeExportPasswordRequired = "export_password_required"
	CodeExportPasswordTooShort = "export_password_too_short"
	CodeExportPasswordInvalid  = "export_password_invalid"
)

// Service implements the certificate endpoints.
type Service struct {
	DB     *db.DB
	Keys   *seal.Keyring
	Access *policy.Loader
	Log    *slog.Logger
	// Roots decides whether chains are complete; nil uses the system trust store.
	Roots *x509.CertPool
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"certificates"}
		return op
	}
	const c = "/orgs/{org}/certs"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listCertificates", Method: http.MethodGet, Path: c, Summary: "List hosted certificates, nearest expiry first"}), s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "inspectCertificate", Method: http.MethodPost, Path: "/orgs/{org}/inspect-certificate", Summary: "Parse an upload without saving it", MaxBodyBytes: 4 << 20}), s.inspect)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createCertificate", Method: http.MethodPost, Path: c, Summary: "Upload a certificate", DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 20}), s.create)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getCertificate", Method: http.MethodGet, Path: c + "/{cert}", Summary: "A certificate with its parsed fields, versions and reminders"}), s.get)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createCertificateVersion", Method: http.MethodPost, Path: c + "/{cert}/versions", Summary: "Upload a new version that replaces the current one", DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 20}), s.newVersion)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteCertificate", Method: http.MethodDelete, Path: c + "/{cert}", Summary: "Delete a certificate with all its versions and its private key", DefaultStatus: http.StatusNoContent}), s.delete)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "exportCertificate", Method: http.MethodPost, Path: c + "/{cert}/export", Summary: "Download a certificate in a chosen format"}), s.export)
}

// Encryption: each version has its own data key, wrapped by the organization
// key. Both bind to the version id.

func contentAAD(id uuid.UUID) []byte { return []byte("envark/certificate/v1:" + id.String()) }
func dataKeyAAD(id uuid.UUID) []byte { return []byte("envark/certificate-data-key/v1:" + id.String()) }

func (s *Service) seal(org gen.Org, id uuid.UUID, plain []byte) (ciphertext, wrapped []byte, err error) {
	ok, err := s.Keys.UnwrapOrgKey(org.ID, org.MasterKey)
	if err != nil {
		return nil, nil, err
	}
	dk := crypto.NewKey()
	return crypto.Seal(dk, plain, contentAAD(id)), crypto.Wrap(ok, dk, dataKeyAAD(id)), nil
}

func (s *Service) open(org gen.Org, v gen.CertificateVersion) (*Bundle, error) {
	ok, err := s.Keys.UnwrapOrgKey(org.ID, org.MasterKey)
	if err != nil {
		return nil, err
	}
	dk, err := crypto.Unwrap(ok, v.DataKey, dataKeyAAD(v.ID))
	if err != nil {
		return nil, err
	}
	plain, err := crypto.Open(dk, v.Ciphertext, contentAAD(v.ID))
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var d CertDetails
	if err := json.Unmarshal(v.Details, &d); err != nil {
		return nil, err
	}
	return Decode(plain, d, v.SourceFormat)
}

// access loads the caller's access and requires the level on hosted certificates.
func (s *Service) access(ctx context.Context, org string, want policy.Level) (*policy.Access, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require(itemHosted, want); err != nil {
		return nil, err
	}
	return acc, nil
}

func (s *Service) load(ctx context.Context, orgID uuid.UUID, name string) (gen.Certificate, error) {
	c, err := s.DB.GetCertificateByName(ctx, gen.GetCertificateByNameParams{OrgID: orgID, Name: name})
	if db.IsNotFound(err) {
		return c, apierr.NotFound("certificate")
	}
	if err != nil {
		return c, apierr.Internal(err)
	}
	return c, nil
}

func fail(err error) error {
	if err == nil {
		return nil
	}
	var p *apierr.Problem
	if errors.As(err, &p) {
		return p
	}
	return apierr.Internal(err)
}

func ptr[T any](v T) *T { return &v }
