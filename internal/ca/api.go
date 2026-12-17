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
	CodeParentRevoked = "parent_revoked"
	CodeRevoked       = "ca_revoked"
	CodeRootRevoke    = "root_not_revocable"
	CodeInvalidReason = "invalid_reason"
	CodeNameRequired  = "required"
)

// Service serves the private CAs of organizations.
type Service struct {
	DB     *db.DB
	Keys   *seal.Keyring
	Access *policy.Loader
	Log    *slog.Logger
	// PublicURL is the address of the instance without a trailing slash;
	// when set, intermediate CAs carry where to find their issuer's CRL.
	PublicURL string
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
}

// crlURL is the absolute address of the CRL of the CA with id, or empty
// without a public address.
func (s *Service) crlURL(id uuid.UUID) string {
	if s.PublicURL == "" {
		return ""
	}
	return s.PublicURL + httpapi.Prefix + CRLPath(id)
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
	names := reg(huma.Operation{
		OperationID: "listCACertificates", Method: http.MethodGet, Path: "/orgs/{org}/ca-certificates", Summary: "The CAs whose certificate a member may download",
		Description: "Every member and machine identity of the organization may list them: only names and kinds, to download each certificate. Revoked CAs are left out.",
	})
	names.Security = httpapi.SessionOrMachineAuth
	huma.Register(api.V1, names, s.certificates)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteCA", Method: http.MethodDelete, Path: c + "/{ca}", Summary: "Delete a CA that has no CAs below it", DefaultStatus: http.StatusNoContent}), s.delete)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "revokeCA", Method: http.MethodPost, Path: c + "/{ca}/revoke", Summary: "Revoke an intermediate CA: its parent lists it in the CRL at once"}), s.revoke)
	huma.Register(api.V1, huma.Operation{
		OperationID: "getCRL", Method: http.MethodGet, Path: "/crl/{id}", Tags: []string{"private-ca"},
		Summary:     "The certificate revocation list of a CA, as DER",
		Description: "Public, as relying parties fetch it without credentials. The CA signs a new list on the first request a day, and at every revocation.",
	}, s.crl)
	registerTemplates(api, s)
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
	// RevokedAt is when the CA was revoked; absent while it is not.
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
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
		CAs []CA `json:"cas"`
		// Templates lists every issuing template, to show below its CA.
		Templates []TemplateRef `json:"templates"`
		Manage    bool          `json:"manage" doc:"May create and delete CAs"`
	}
}

// TemplateRef names a template and its CA.
type TemplateRef struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	CA      string `json:"ca"`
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
			CreatedBy: r.CreatedByName, CreatedAt: r.CreatedAt, RevokedAt: r.RevokedAt,
		}
	}
	tpls, err := s.DB.ListOrgTemplates(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.Templates = make([]TemplateRef, len(tpls))
	for i, t := range tpls {
		out.Body.Templates[i] = TemplateRef{Name: t.Name, Project: t.ProjectName, CA: t.CaName}
	}
	out.Body.Manage = acc.Settings.Can(SettingsItem, policy.Edit) && acc.Principal.Machine == nil
	return out, nil
}

func view(c gen.CertificateAuthority, parent *string) CA {
	return CA{
		Name: c.Name, Description: c.Description, Kind: c.Kind, Parent: parent, Algorithm: c.Algorithm,
		Subject: c.Subject, Serial: c.Serial, NotBefore: c.NotBefore, NotAfter: c.NotAfter,
		CreatedBy: c.CreatedByName, CreatedAt: c.CreatedAt, RevokedAt: c.RevokedAt,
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
		// Revocation tells why and by whom this CA was revoked; absent while it is not.
		Revocation *CARevocation `json:"revocation,omitempty"`
		// Revoked lists what this CA revoked, latest first.
		Revoked []RevokedEntry `json:"revoked"`
		// Templates lists the issuing templates of this CA.
		Templates []Template `json:"templates"`
		// Issued lists the latest certificates this CA issued, newest first.
		Issued []IssuedCertificate `json:"issued"`
		// IssuedTotal counts every certificate this CA issued.
		IssuedTotal int64 `json:"issued_total"`
		// CRLPath is where the CRL of this CA is served, below the API prefix.
		CRLPath string `json:"crl_path" doc:"Such as /crl/0190…; the absolute address adds the public URL and /api/v1"`
	}
}

// CARevocation is the revocation of a CA.
type CARevocation struct {
	Reason    string    `json:"reason"`
	RevokedAt time.Time `json:"revoked_at"`
	RevokedBy string    `json:"revoked_by"`
}

// RevokedEntry is one entry of a CRL.
type RevokedEntry struct {
	Kind      string    `json:"kind" enum:"ca,certificate"`
	Name      string    `json:"name"`
	Subject   string    `json:"subject"`
	Serial    string    `json:"serial"`
	Reason    string    `json:"reason"`
	RevokedAt time.Time `json:"revoked_at"`
	RevokedBy string    `json:"revoked_by"`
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
		if parent.RevokedAt != nil {
			return nil, apierr.Invalid(apierr.Field("body.parent", CodeParentRevoked, "the parent CA was revoked"))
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
		issuer, err = issuerOf(orgKey, *parent)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		pc := issuer.Cert
		// Without a validity of its own, an intermediate CA ends with its parent at the latest.
		if !explicit && now.AddDate(0, 0, days).After(pc.NotAfter) {
			days = int(pc.NotAfter.Sub(now).Hours() / 24)
		}
	}
	crlURL := ""
	if parent != nil {
		crlURL = s.crlURL(parent.ID)
	}
	key, err := NewKey(alg)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	der, err := NewCA(key, Subject{CommonName: cn, Organization: strings.TrimSpace(b.Organization)}, days, issuer, crlURL, now)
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
	b.CRLPath = CRLPath(c.ID)
	if c.RevokedAt != nil {
		b.Revocation = &CARevocation{Reason: deref(c.RevocationReason), RevokedAt: *c.RevokedAt, RevokedBy: c.RevokedByName}
	}
	revoked, err := s.DB.ListRevocations(ctx, c.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	b.Revoked = make([]RevokedEntry, len(revoked))
	for i, r := range revoked {
		b.Revoked[i] = RevokedEntry{
			Kind: r.Kind, Name: r.Name, Subject: r.Subject, Serial: r.Serial, Reason: r.Reason,
			RevokedAt: r.RevokedAt, RevokedBy: r.RevokedByName,
		}
	}
	templates, err := s.DB.ListCATemplates(ctx, c.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	b.Templates = make([]Template, len(templates))
	for i, r := range templates {
		b.Templates[i] = s.templateView(acc, gen.CertTemplate{
			ID: r.ID, ProjectID: r.ProjectID, CaID: r.CaID, Name: r.Name, Description: r.Description, Domains: r.Domains,
			IpRanges: r.IpRanges, Usage: r.Usage, MaxDays: r.MaxDays, CreatedByName: r.CreatedByName, UpdatedAt: r.UpdatedAt,
		}, r.ProjectName, c.Name)
	}
	issued, err := s.DB.ListIssuedCertificates(ctx, gen.ListIssuedCertificatesParams{CaID: c.ID, Limit: MaxIssuedShown})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	b.Issued = make([]IssuedCertificate, len(issued))
	for i, r := range issued {
		b.Issued[i] = issuedView(r)
	}
	if b.IssuedTotal, err = s.DB.CountIssuedCertificates(ctx, c.ID); err != nil {
		return nil, apierr.Internal(err)
	}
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

// CACertificateRef is a CA as every member sees it: enough to download its certificate.
type CACertificateRef struct {
	Name string `json:"name"`
	Kind string `json:"kind" enum:"root,intermediate" doc:"An intermediate CA also offers its chain up to the root"`
}

// CACertificateListOutput lists the CAs whose certificate may be downloaded.
type CACertificateListOutput struct {
	Body struct {
		CAs []CACertificateRef `json:"cas"`
	}
}

func (s *Service) certificates(ctx context.Context, in *OrgParam) (*CACertificateListOutput, error) {
	// CA certificates are public: anyone in the organization finds them.
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListCAs(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &CACertificateListOutput{}
	out.Body.CAs = []CACertificateRef{}
	for _, r := range rows {
		if r.RevokedAt != nil {
			continue
		}
		out.Body.CAs = append(out.Body.CAs, CACertificateRef{Name: r.Name, Kind: r.Kind})
	}
	return out, nil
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
	if n, err = s.DB.CountCATemplates(ctx, c.ID); err != nil {
		return nil, apierr.Internal(err)
	}
	if n > 0 {
		return nil, apierr.Conflict(CodeHasTemplates, "delete its templates first")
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

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// RevokeCAInput revokes an intermediate CA.
type RevokeCAInput struct {
	CAParam
	Body struct {
		Reason string `json:"reason,omitempty" enum:"unspecified,key_compromise,ca_compromise,affiliation_changed,superseded,cessation_of_operation" default:"unspecified"`
	}
}

func (s *Service) revoke(ctx context.Context, in *RevokeCAInput) (*CADetailOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	if acc.Principal.Machine != nil {
		return nil, apierr.Forbidden()
	}
	reason := in.Body.Reason
	if reason == "" {
		reason = "unspecified"
	}
	if _, ok := Reasons[reason]; !ok {
		return nil, apierr.Invalid(apierr.Field("body.reason", CodeInvalidReason, "unknown reason"))
	}
	c, err := s.load(ctx, acc, in.CA)
	if err != nil {
		return nil, err
	}
	if c.ParentID == nil {
		return nil, apierr.Conflict(CodeRootRevoke, "a root CA has no issuer to revoke it; delete it instead")
	}
	if c.RevokedAt != nil {
		return nil, apierr.Conflict(CodeRevoked, "the CA was revoked already")
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(c.Certificate)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	now := s.now()
	by := acc.Principal.Name()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.RevokeCA(ctx, gen.RevokeCAParams{ID: c.ID, RevokedAt: &now, Reason: &reason, RevokedByName: by}); err != nil {
			return err
		}
		if err := q.CreateRevocation(ctx, gen.CreateRevocationParams{
			ID: uuid.NewV7(), IssuerID: *c.ParentID, Serial: SerialHex(cert), Kind: "ca", Name: c.Name,
			Subject: c.Subject, Reason: reason, RevokedAt: now, RevokedByName: by,
		}); err != nil {
			return err
		}
		// The parent lists the CA at once rather than at its next daily CRL.
		if _, err := s.resign(ctx, q, *c.ParentID, false); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCARevoke, ResourceType: "ca", Resource: c.Name,
			Detail: map[string]any{"reason": reason, "serial": c.Serial},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	c.RevokedAt, c.RevocationReason, c.RevokedByName = &now, &reason, by
	parent, err := s.parentName(ctx, c)
	if err != nil {
		return nil, err
	}
	return s.detail(ctx, acc, c, parent)
}

// CRLInput names a CA by id, as CRL addresses do.
type CRLInput struct {
	ID string `path:"id"`
}

// CRLOutput is a DER-encoded CRL.
type CRLOutput struct {
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	Body         []byte
}

func (s *Service) crl(ctx context.Context, in *CRLInput) (*CRLOutput, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, apierr.NotFound("CRL")
	}
	der, err := s.currentCRL(ctx, id)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("CRL")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &CRLOutput{ContentType: "application/pkix-crl", CacheControl: "public, max-age=3600", Body: der}, nil
}
