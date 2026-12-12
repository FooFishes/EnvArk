package ca

import (
	"context"
	"crypto/x509"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/pki"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// SettingsItem grants the private CAs: view lists and shows them, edit
// creates and deletes them.
const SettingsItem = "certificates.private_ca"

// Error codes.
const (
	CodeNotFound      = "ca_not_found"
	CodeInvalidName   = "invalid_ca_name"
	CodeInvalidAlg    = "invalid_algorithm"
	CodeInvalidDays   = "invalid_validity"
	CodeOutlives      = "validity_exceeds_parent"
	CodeParentExpired = "parent_expired"
	CodeHasChildren   = "ca_has_children"
	CodeNameRequired  = "required"
)

// Service serves the private CAs of organizations.
type Service struct {
	DB     *db.DB
	Keys   *seal.Keyring
	Access *policy.Loader
	Log    *slog.Logger
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"private-ca"}
		return op
	}
	const c = "/orgs/{org}/cas"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listCAs", Method: http.MethodGet, Path: c, Summary: "List the private CAs of an organization"}), s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createCA", Method: http.MethodPost, Path: c, Summary: "Create a root CA, or an intermediate CA below an existing CA", DefaultStatus: http.StatusCreated}), s.create)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getCA", Method: http.MethodGet, Path: c + "/{ca}", Summary: "A CA with its certificate and the CAs below it"}), s.get)
	dl := reg(huma.Operation{
		OperationID: "getCACertificate", Method: http.MethodGet, Path: c + "/{ca}/certificate", Summary: "The certificate of a CA as PEM, for installing as trusted",
		Description: "Every member and machine identity of the organization may read CA certificates: they are public.",
	})
	dl.Security = httpapi.SessionOrMachineAuth
	huma.Register(api.V1, dl, s.certificate)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteCA", Method: http.MethodDelete, Path: c + "/{ca}", Summary: "Delete a CA that has no CAs below it", DefaultStatus: http.StatusNoContent}), s.delete)
}

// CA is a private CA as listed.
type CA struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Kind        string    `json:"kind" enum:"root,intermediate"`
	Parent      *string   `json:"parent,omitempty" doc:"The CA that signed this one; absent for root CAs"`
	Algorithm   string    `json:"algorithm"`
	Subject     string    `json:"subject"`
	Serial      string    `json:"serial"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// OrgParam names the organization.
type OrgParam struct {
	Org string `path:"org"`
}

// CAParam names one CA.
type CAParam struct {
	OrgParam
	CA string `path:"ca"`
}

// CAListOutput lists the CAs, roots and intermediates alike, by name.
type CAListOutput struct {
	Body struct {
		CAs    []CA `json:"cas"`
		Manage bool `json:"manage" doc:"May create and delete CAs"`
	}
}

func (s *Service) access(ctx context.Context, org string, level policy.Level) (*policy.Access, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require(SettingsItem, level); err != nil {
		return nil, err
	}
	return acc, nil
}

func (s *Service) list(ctx context.Context, in *OrgParam) (*CAListOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.View)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListCAs(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &CAListOutput{}
	out.Body.CAs = make([]CA, len(rows))
	for i, r := range rows {
		out.Body.CAs[i] = CA{
			Name: r.Name, Description: r.Description, Kind: r.Kind, Parent: r.ParentName, Algorithm: r.Algorithm,
			Subject: r.Subject, Serial: r.Serial, NotBefore: r.NotBefore, NotAfter: r.NotAfter,
			CreatedBy: r.CreatedByName, CreatedAt: r.CreatedAt,
		}
	}
	out.Body.Manage = acc.Settings.Can(SettingsItem, policy.Edit) && acc.Principal.Machine == nil
	return out, nil
}

func view(c gen.CertificateAuthority, parent *string) CA {
	return CA{
		Name: c.Name, Description: c.Description, Kind: c.Kind, Parent: parent, Algorithm: c.Algorithm,
		Subject: c.Subject, Serial: c.Serial, NotBefore: c.NotBefore, NotAfter: c.NotAfter,
		CreatedBy: c.CreatedByName, CreatedAt: c.CreatedAt,
	}
}

// CreateCAInput creates a CA.
type CreateCAInput struct {
	OrgParam
	Body struct {
		Name         string `json:"name" maxLength:"63" doc:"Lowercase letters, digits and hyphens; unique in the organization"`
		Description  string `json:"description,omitempty" maxLength:"500"`
		Parent       string `json:"parent,omitempty" doc:"The CA to sign this one; empty for a root CA"`
		Algorithm    string `json:"algorithm,omitempty" enum:"ecdsa-p256,ecdsa-p384,rsa-2048,rsa-3072,rsa-4096" default:"ecdsa-p256"`
		CommonName   string `json:"common_name" maxLength:"64" doc:"The subject common name, such as Acme Internal Root CA"`
		Organization string `json:"organization,omitempty" maxLength:"64"`
		ValidityDays int    `json:"validity_days,omitempty" doc:"3650 for a root CA and 1825 for an intermediate CA by default; at most 7300, and never past the parent"`
	}
}

// CADetailOutput is a CA with its certificate.
type CADetailOutput struct {
	Body struct {
		CA
		// Chain lists the CAs from this one up to its root, by name.
		Chain []string `json:"chain"`
		// Children lists the CAs this one signed, by name.
		Children    []string     `json:"children"`
		Certificate pki.CertInfo `json:"certificate"`
		Manage      bool         `json:"manage"`
	}
}

func (s *Service) create(ctx context.Context, in *CreateCAInput) (*CADetailOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	if acc.Principal.Machine != nil {
		return nil, apierr.Forbidden()
	}
	b := in.Body
	name, cn := strings.TrimSpace(b.Name), strings.TrimSpace(b.CommonName)
	alg := b.Algorithm
	if alg == "" {
		alg = Algorithms[0]
	}
	var fields []apierr.FieldError
	if !policy.ValidName(name) {
		fields = append(fields, apierr.Field("body.name", CodeInvalidName, "lowercase letters, digits and hyphens"))
	}
	if cn == "" {
		fields = append(fields, apierr.Field("body.common_name", CodeNameRequired, "the subject needs a common name"))
	}
	if !slices.Contains(Algorithms, alg) {
		fields = append(fields, apierr.Field("body.algorithm", CodeInvalidAlg, "unknown algorithm"))
	}
	if b.ValidityDays < 0 || b.ValidityDays > MaxDays {
		fields = append(fields, apierr.Field("body.validity_days", CodeInvalidDays, "between 1 and 7300 days"))
	}
	var parent *gen.CertificateAuthority
	if p := strings.TrimSpace(b.Parent); p != "" {
		row, err := s.DB.GetCA(ctx, gen.GetCAParams{OrgID: acc.Org.ID, Name: p})
		switch {
		case db.IsNotFound(err):
			fields = append(fields, apierr.Field("body.parent", CodeNotFound, "no CA of this name"))
		case err != nil:
			return nil, apierr.Internal(err)
		default:
			parent = &row
		}
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}

	now := s.now()
	kind, days := KindRoot, DefaultRootDays
	if parent != nil {
		kind, days = KindIntermediate, DefaultIntermediateDays
		if !parent.NotAfter.After(now) {
			return nil, apierr.Invalid(apierr.Field("body.parent", CodeParentExpired, "the parent CA has expired"))
		}
	}
	explicit := b.ValidityDays > 0
	if explicit {
		days = b.ValidityDays
	}
	orgKey, err := s.Keys.UnwrapOrgKey(acc.Org.ID, acc.Org.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var issuer *Issuer
	if parent != nil {
		pc, err := x509.ParseCertificate(parent.Certificate)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		pk, err := OpenKey(orgKey, parent.ID, parent.PrivateKey)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		issuer = &Issuer{Cert: pc, Key: pk}
		// Without a validity of its own, an intermediate CA ends with its parent at the latest.
		if !explicit && now.AddDate(0, 0, days).After(pc.NotAfter) {
			days = int(pc.NotAfter.Sub(now).Hours() / 24)
		}
	}
	key, err := NewKey(alg)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	der, err := NewCA(key, Subject{CommonName: cn, Organization: strings.TrimSpace(b.Organization)}, days, issuer, now)
	if errors.Is(err, ErrOutlives) {
		return nil, apierr.Invalid(apierr.Field("body.validity_days", CodeOutlives, "the CA would outlive its parent"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	id := uuid.NewV7()
	sealed, err := SealKey(orgKey, id, key)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var parentID *uuid.UUID
	var parentName *string
	if parent != nil {
		parentID, parentName = &parent.ID, &parent.Name
	}
	info := pki.DescribeCert(cert)
	creator := acc.Principal.UserID
	row := gen.CertificateAuthority{
		ID: id, OrgID: acc.Org.ID, ParentID: parentID, Name: name, Description: strings.TrimSpace(b.Description),
		Kind: kind, Algorithm: alg, Certificate: der, PrivateKey: sealed, Subject: info.Subject.Text, Serial: info.Serial,
		NotBefore: cert.NotBefore, NotAfter: cert.NotAfter, CreatedBy: &creator, CreatedByName: acc.Principal.Name(),
		CreatedAt: now,
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateCA(ctx, gen.CreateCAParams{
			ID: row.ID, OrgID: row.OrgID, ParentID: row.ParentID, Name: row.Name, Description: row.Description,
			Kind: row.Kind, Algorithm: row.Algorithm, Certificate: row.Certificate, PrivateKey: row.PrivateKey,
			Subject: row.Subject, Serial: row.Serial, NotBefore: row.NotBefore, NotAfter: row.NotAfter,
			CreatedBy: row.CreatedBy, CreatedByName: row.CreatedByName,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCACreate, ResourceType: "ca", Resource: name,
			Detail: map[string]any{"kind": kind, "algorithm": alg, "parent": b.Parent, "not_after": cert.NotAfter},
		})
	})
	if db.IsUniqueViolation(err, "certificate_authorities_name_key") {
		return nil, apierr.Conflict("name_taken", "a CA of this name exists", apierr.Field("body.name", "name_taken", "taken"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.detail(ctx, acc, row, parentName)
}

func (s *Service) load(ctx context.Context, acc *policy.Access, name string) (gen.CertificateAuthority, error) {
	c, err := s.DB.GetCA(ctx, gen.GetCAParams{OrgID: acc.Org.ID, Name: name})
	if db.IsNotFound(err) {
		return c, apierr.NotFound("CA")
	}
	if err != nil {
		return c, apierr.Internal(err)
	}
	return c, nil
}

func (s *Service) detail(ctx context.Context, acc *policy.Access, c gen.CertificateAuthority, parent *string) (*CADetailOutput, error) {
	cert, err := x509.ParseCertificate(c.Certificate)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	all, err := s.DB.ListCAs(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &CADetailOutput{}
	b := &out.Body
	b.CA = view(c, parent)
	b.Certificate = pki.DescribeCert(cert)
	b.Manage = acc.Settings.Can(SettingsItem, policy.Edit) && acc.Principal.Machine == nil
	b.Children = []string{}
	byID := map[uuid.UUID]gen.ListCAsRow{}
	for _, r := range all {
		byID[r.ID] = r
		if r.ParentID != nil && *r.ParentID == c.ID {
			b.Children = append(b.Children, r.Name)
		}
	}
	b.Chain = []string{c.Name}
	for p := c.ParentID; p != nil && len(b.Chain) < 16; {
		r, ok := byID[*p]
		if !ok {
			break
		}
		b.Chain = append(b.Chain, r.Name)
		p = r.ParentID
	}
	return out, nil
}

func (s *Service) parentName(ctx context.Context, c gen.CertificateAuthority) (*string, error) {
	if c.ParentID == nil {
		return nil, nil
	}
	p, err := s.DB.GetCAByID(ctx, *c.ParentID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &p.Name, nil
}

func (s *Service) get(ctx context.Context, in *CAParam) (*CADetailOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.View)
	if err != nil {
		return nil, err
	}
	c, err := s.load(ctx, acc, in.CA)
	if err != nil {
		return nil, err
	}
	parent, err := s.parentName(ctx, c)
	if err != nil {
		return nil, err
	}
	return s.detail(ctx, acc, c, parent)
}

// CACertificateInput asks for a CA certificate, alone or with its chain.
type CACertificateInput struct {
	CAParam
	Chain bool `query:"chain" doc:"Append the certificates of the CAs above, up to the root"`
}

// CACertificateOutput is PEM text.
type CACertificateOutput struct {
	Body struct {
		PEM      string `json:"pem"`
		FileName string `json:"file_name" doc:"A file name to save it under, such as acme-root.crt"`
	}
}

func (s *Service) certificate(ctx context.Context, in *CACertificateInput) (*CACertificateOutput, error) {
	// CA certificates are public: anyone in the organization reads them.
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	c, err := s.load(ctx, acc, in.CA)
	if err != nil {
		return nil, err
	}
	ders := [][]byte{c.Certificate}
	for p := c.ParentID; in.Chain && p != nil && len(ders) < 16; {
		up, err := s.DB.GetCAByID(ctx, *p)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		ders = append(ders, up.Certificate)
		p = up.ParentID
	}
	out := &CACertificateOutput{}
	out.Body.PEM = PEM(ders...)
	out.Body.FileName = c.Name + ".crt"
	if in.Chain && len(ders) > 1 {
		out.Body.FileName = c.Name + "-chain.crt"
	}
	return out, nil
}

func (s *Service) delete(ctx context.Context, in *CAParam) (*struct{}, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	if acc.Principal.Machine != nil {
		return nil, apierr.Forbidden()
	}
	c, err := s.load(ctx, acc, in.CA)
	if err != nil {
		return nil, err
	}
	n, err := s.DB.CountChildCAs(ctx, &c.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if n > 0 {
		return nil, apierr.Conflict(CodeHasChildren, "delete the CAs below it first")
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeleteCA(ctx, c.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCADelete, ResourceType: "ca", Resource: c.Name,
			Detail: map[string]any{"kind": c.Kind, "serial": c.Serial},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
