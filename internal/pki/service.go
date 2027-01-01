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

// The settings item that grants the hosted certificates of every project:
// view lists, shows and downloads them without private keys; edit uploads,
// deletes and downloads with private keys.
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

// Register adds the operations to api. Machine identities and command-line
// logins call them too: a renewal job uploads new versions, a deployment
// downloads certificates.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionOrMachineAuth
		op.Tags = []string{"certificates"}
		return op
	}
	const c = "/orgs/{org}/projects/{project}/certs"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listCertificates", Method: http.MethodGet, Path: "/orgs/{org}/certs", Summary: "List the hosted certificates of some or all projects, nearest expiry first"}), s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "inspectCertificate", Method: http.MethodPost, Path: "/orgs/{org}/projects/{project}/inspect-certificate", Summary: "Parse an upload without saving it", MaxBodyBytes: 4 << 20}), s.inspect)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createCertificate", Method: http.MethodPost, Path: c, Summary: "Upload a certificate to a project", DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 20}), s.create)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getCertificate", Method: http.MethodGet, Path: c + "/{cert}", Summary: "A certificate with its parsed fields, versions and reminders"}), s.get)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createCertificateVersion", Method: http.MethodPost, Path: c + "/{cert}/versions", Summary: "Upload a new version that replaces the current one", DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 20}), s.newVersion)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteCertificate", Method: http.MethodDelete, Path: c + "/{cert}", Summary: "Delete a certificate with all its versions and its private key", DefaultStatus: http.StatusNoContent}), s.delete)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "exportCertificate", Method: http.MethodPost, Path: c + "/{cert}/export", Summary: "Download a certificate in a chosen format"}), s.export)
}

// Encryption: each version has its own data key, wrapped by the key of the
// certificate's project. Both bind to the version id.

func contentAAD(id uuid.UUID) []byte { return []byte("envark/certificate/v1:" + id.String()) }
func dataKeyAAD(id uuid.UUID) []byte { return []byte("envark/certificate-data-key/v1:" + id.String()) }

func (s *Service) seal(p gen.Project, id uuid.UUID, plain []byte) (ciphertext, wrapped []byte, err error) {
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, nil, err
	}
	dk := crypto.NewKey()
	return crypto.Seal(dk, plain, contentAAD(id)), crypto.Wrap(pk, dk, dataKeyAAD(id)), nil
}

func (s *Service) open(p gen.Project, v gen.CertificateVersion) (*Bundle, error) {
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, err
	}
	dk, err := crypto.Unwrap(pk, v.DataKey, dataKeyAAD(v.ID))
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

// Who may do what. 证书托管 grants every project's certificates: view as
// the view action, edit as every action. Path policies (cert:* or
// cert:<name>) grant one project's; any action shows the certificate.

func sees(acc *policy.Access, project uuid.UUID, name string) bool {
	return acc.Agent().AllowsProject(project) && acc.Settings.Can(itemHosted, policy.View) || acc.Paths.SeesNamed(policy.KindCert, project, name)
}

func can(acc *policy.Access, project uuid.UUID, name string, action policy.Action) bool {
	return acc.Settings.Can(itemHosted, policy.Edit) || acc.Paths.CanNamed(policy.KindCert, project, name, action)
}

// canUpload reports whether the caller may upload certificates to the project.
func canUpload(acc *policy.Access, project uuid.UUID) bool {
	return acc.Settings.Can(itemHosted, policy.Edit) || acc.Paths.CanAllNamed(policy.KindCert, project, policy.ActionManage)
}

// project finds a project the caller may see certificates of, or upload to; 404 otherwise.
func (s *Service) project(ctx context.Context, org string, name string) (*policy.Access, gen.Project, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, gen.Project{}, err
	}
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: name})
	if db.IsNotFound(err) {
		return nil, p, apierr.NotFound("project")
	}
	if err != nil {
		return nil, p, apierr.Internal(err)
	}
	if !acc.Settings.Can(itemHosted, policy.View) && !acc.Paths.SeesAnyNamed(policy.KindCert, p.ID) && !acc.Paths.SeesProject(p.ID) {
		return nil, p, apierr.NotFound("project")
	}
	return acc, p, nil
}

// load finds a certificate of the project the caller sees; 404 otherwise.
func (s *Service) load(ctx context.Context, acc *policy.Access, p gen.Project, name string) (gen.Certificate, error) {
	c, err := s.DB.GetCertificateByName(ctx, gen.GetCertificateByNameParams{ProjectID: p.ID, Name: name})
	if db.IsNotFound(err) || (err == nil && !sees(acc, p.ID, name)) {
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

// Sees reports whether the caller sees the hosted certificate in lists.
func Sees(acc *policy.Access, project uuid.UUID, name string) bool { return sees(acc, project, name) }
