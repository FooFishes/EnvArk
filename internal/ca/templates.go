package ca

import (
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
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
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Error codes of templates and issuance.
const (
	CodeTemplateNotFound = "template_not_found"
	CodeNotIntermediate  = "ca_not_intermediate"
	CodeInvalidDomain    = "invalid_domain"
	CodeInvalidRange     = "invalid_ip_range"
	CodeNoNames          = "template_without_names"
	CodeInvalidUsage     = "invalid_usage"
	CodeHasTemplates     = "ca_has_templates"
	CodeDomainDenied     = "domain_not_allowed"
	CodeAddressDenied    = "ip_not_allowed"
	CodeNoSubject        = "no_names"
	CodeTooLong          = "validity_exceeds_template"
	CodeOutlivesCA       = "validity_exceeds_ca"
	CodeInvalidCSR       = "invalid_csr"
	CodeKeyChoice        = "csr_or_key"
	CodeCAUnusable       = "ca_unusable"
	CodeCertNotFound     = "certificate_not_found"
	CodeCertRevoked      = "certificate_revoked"
)

// MaxIssuedShown bounds the issued certificates a CA detail lists.
const MaxIssuedShown = 200

func registerTemplates(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"private-ca"}
		return op
	}
	const t = "/orgs/{org}/projects/{project}/cert-templates"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createCertTemplate", Method: http.MethodPost, Path: "/orgs/{org}/cas/{ca}/templates", Summary: "Create an issuing template of an intermediate CA, in a project", DefaultStatus: http.StatusCreated}), s.createTemplate)
	list := reg(huma.Operation{OperationID: "listCertTemplates", Method: http.MethodGet, Path: t, Summary: "The issuing templates of a project the caller sees"})
	list.Security = httpapi.SessionOrMachineAuth
	huma.Register(api.V1, list, s.listTemplates)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateCertTemplate", Method: http.MethodPut, Path: t + "/{template}", Summary: "Change what a template allows"}), s.updateTemplate)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteCertTemplate", Method: http.MethodDelete, Path: t + "/{template}", Summary: "Delete a template; the certificates it issued stay valid", DefaultStatus: http.StatusNoContent}), s.deleteTemplate)
	issue := reg(huma.Operation{
		OperationID: "issueCertificate", Method: http.MethodPost, Path: t + "/{template}/issue", Summary: "Issue a certificate within a template",
		Description: "Send a CSR to keep the private key, or ask for a key to have EnvArk make one and return it once.",
	})
	issue.Security = httpapi.SessionOrMachineAuth
	huma.Register(api.V1, issue, s.issue)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "revokeIssuedCertificate", Method: http.MethodPost, Path: "/orgs/{org}/cas/{ca}/certificates/{serial}/revoke", Summary: "Revoke a certificate the CA issued: its CRL lists it at once"}), s.revokeIssued)
}

// Template is an issuing template.
type Template struct {
	Name        string    `json:"name"`
	Project     string    `json:"project"`
	CA          string    `json:"ca"`
	Description string    `json:"description"`
	Domains     []string  `json:"domains" doc:"api.internal, or *.svc.internal for every name below svc.internal"`
	IPRanges    []string  `json:"ip_ranges" doc:"CIDR blocks such as 10.0.0.0/16"`
	Usage       string    `json:"usage" enum:"server,client,both"`
	MaxDays     int       `json:"max_days"`
	CreatedBy   string    `json:"created_by"`
	UpdatedAt   time.Time `json:"updated_at"`
	// CanIssue tells whether the caller may issue within the template.
	CanIssue bool `json:"can_issue"`
	version.Field
}

// templateVersion covers what updateTemplate changes.
func templateVersion(t gen.CertTemplate) string {
	return version.Of(t.Description, t.Domains, t.IpRanges, t.Usage, t.MaxDays)
}

// IssuedCertificate is a certificate a CA issued, as its CA lists it.
type IssuedCertificate struct {
	Serial     string     `json:"serial"`
	CommonName string     `json:"common_name"`
	DNS        []string   `json:"dns"`
	IPs        []string   `json:"ips"`
	Template   string     `json:"template"`
	Project    *string    `json:"project,omitempty" doc:"Absent once the project is deleted"`
	NotBefore  time.Time  `json:"not_before"`
	NotAfter   time.Time  `json:"not_after"`
	KeySource  string     `json:"key_source" enum:"csr,server"`
	IssuedBy   string     `json:"issued_by"`
	IssuedType string     `json:"issued_by_type" enum:"user,machine"`
	IssuedAt   time.Time  `json:"issued_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Reason     string     `json:"revocation_reason,omitempty"`
	RevokedBy  string     `json:"revoked_by,omitempty"`
}

// TemplateFields are what a template allows.
type TemplateFields struct {
	Description string   `json:"description,omitempty" maxLength:"500"`
	Domains     []string `json:"domains,omitempty" maxItems:"100"`
	IPRanges    []string `json:"ip_ranges,omitempty" maxItems:"100"`
	Usage       string   `json:"usage" enum:"server,client,both"`
	MaxDays     int      `json:"max_days" minimum:"1" maximum:"3650"`
}

// clean checks the fields and returns them normalized.
func (f TemplateFields) clean() (TemplateFields, []apierr.FieldError) {
	var fields []apierr.FieldError
	out := TemplateFields{Description: strings.TrimSpace(f.Description), Usage: f.Usage, MaxDays: f.MaxDays, Domains: []string{}, IPRanges: []string{}}
	for i, d := range f.Domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if !ValidDomainPattern(d) {
			fields = append(fields, apierr.Field("body.domains["+strconv.Itoa(i)+"]", CodeInvalidDomain, "a host name, or *. and a host name"))
			continue
		}
		if !slices.Contains(out.Domains, d) {
			out.Domains = append(out.Domains, d)
		}
	}
	for i, r := range f.IPRanges {
		p, ok := ParseRange(strings.TrimSpace(r))
		if !ok {
			fields = append(fields, apierr.Field("body.ip_ranges["+strconv.Itoa(i)+"]", CodeInvalidRange, "a CIDR block or an address"))
			continue
		}
		if s := p.String(); !slices.Contains(out.IPRanges, s) {
			out.IPRanges = append(out.IPRanges, s)
		}
	}
	if len(f.Domains) == 0 && len(f.IPRanges) == 0 {
		fields = append(fields, apierr.Field("body.domains", CodeNoNames, "allow at least one domain or IP range"))
	}
	if !slices.Contains(Usages, f.Usage) {
		fields = append(fields, apierr.Field("body.usage", CodeInvalidUsage, "server, client or both"))
	}
	if f.MaxDays < 1 || f.MaxDays > MaxTemplateDays {
		fields = append(fields, apierr.Field("body.max_days", CodeInvalidDays, "between 1 and 3650 days"))
	}
	return out, fields
}

// CreateTemplateInput creates a template.
type CreateTemplateInput struct {
	CAParam
	Body struct {
		Project string `json:"project"`
		Name    string `json:"name" maxLength:"63"`
		TemplateFields
	}
}

// TemplateOutput is one template.
type TemplateOutput struct {
	Body Template
}

func (s *Service) templateView(acc *policy.Access, t gen.CertTemplate, project, ca string) Template {
	return Template{
		Name: t.Name, Project: project, CA: ca, Description: t.Description, Domains: t.Domains, IPRanges: t.IpRanges,
		Usage: t.Usage, MaxDays: int(t.MaxDays), CreatedBy: t.CreatedByName, UpdatedAt: t.UpdatedAt,
		CanIssue: canIssue(acc, t.ProjectID, t.Name), Field: version.Field{Version: templateVersion(t)},
	}
}

// canIssue: 私有 CA 与签发模板 edit, or a path policy granting issue on the template.
func canIssue(acc *policy.Access, project uuid.UUID, name string) bool {
	return acc.Settings.Can(SettingsItem, policy.Edit) || acc.Paths.CanNamed(policy.KindTemplate, project, name, policy.ActionIssue)
}

func (s *Service) createTemplate(ctx context.Context, in *CreateTemplateInput) (*TemplateOutput, error) {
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
	if c.Kind != KindIntermediate {
		return nil, apierr.Conflict(CodeNotIntermediate, "templates belong to intermediate CAs")
	}
	if c.RevokedAt != nil || !c.NotAfter.After(s.now()) {
		return nil, apierr.Conflict(CodeCAUnusable, "the CA was revoked or has expired")
	}
	name := strings.TrimSpace(in.Body.Name)
	f, fields := in.Body.TemplateFields.clean()
	if !policy.ValidName(name) {
		fields = append(fields, apierr.Field("body.name", CodeInvalidName, "lowercase letters, digits and hyphens"))
	}
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: in.Body.Project})
	switch {
	case db.IsNotFound(err):
		fields = append(fields, apierr.Field("body.project", apierr.CodeNotFound, "no such project"))
	case err != nil:
		return nil, apierr.Internal(err)
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	creator := acc.Principal.UserID
	t := gen.CertTemplate{
		ID: uuid.NewV7(), OrgID: acc.Org.ID, ProjectID: p.ID, CaID: c.ID, Name: name, Description: f.Description,
		Domains: f.Domains, IpRanges: f.IPRanges, Usage: f.Usage, MaxDays: int32(f.MaxDays),
		CreatedBy: &creator, CreatedByName: acc.Principal.Name(), UpdatedAt: s.now(),
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateCertTemplate(ctx, gen.CreateCertTemplateParams{
			ID: t.ID, OrgID: t.OrgID, ProjectID: t.ProjectID, CaID: t.CaID, Name: t.Name, Description: t.Description,
			Domains: t.Domains, IpRanges: t.IpRanges, Usage: t.Usage, MaxDays: t.MaxDays, CreatedBy: t.CreatedBy, CreatedByName: t.CreatedByName,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCATemplateCreate, ResourceType: "cert_template", Resource: p.Name + "/" + name,
			Detail: map[string]any{"ca": c.Name, "domains": f.Domains, "ip_ranges": f.IPRanges, "usage": f.Usage, "max_days": f.MaxDays},
		})
	})
	if db.IsUniqueViolation(err, "cert_templates_name_key") {
		return nil, apierr.Conflict("name_taken", "the project has a template of this name", apierr.Field("body.name", "name_taken", "taken"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &TemplateOutput{Body: s.templateView(acc, t, p.Name, c.Name)}, nil
}

// ProjectParam names a project.
type ProjectParam struct {
	OrgParam
	Project string `path:"project"`
}

// TemplateParam names a template of a project.
type TemplateParam struct {
	ProjectParam
	Template string `path:"template"`
}

// TemplateListOutput lists templates.
type TemplateListOutput struct {
	Body struct {
		Templates []Template `json:"templates"`
	}
}

// project finds a project by name.
func (s *Service) project(ctx context.Context, acc *policy.Access, name string) (gen.Project, error) {
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: name})
	if db.IsNotFound(err) {
		return p, apierr.NotFound("project")
	}
	if err != nil {
		return p, apierr.Internal(err)
	}
	return p, nil
}

// seesTemplate: 私有 CA view, or any path policy naming the template.
func seesTemplate(acc *policy.Access, project uuid.UUID, name string) bool {
	return acc.Settings.Can(SettingsItem, policy.View) || acc.Paths.SeesNamed(policy.KindTemplate, project, name)
}

func (s *Service) listTemplates(ctx context.Context, in *ProjectParam) (*TemplateListOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, err := s.project(ctx, acc, in.Project)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListProjectTemplates(ctx, p.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &TemplateListOutput{}
	out.Body.Templates = []Template{}
	for _, r := range rows {
		t := gen.CertTemplate{
			ID: r.ID, ProjectID: r.ProjectID, CaID: r.CaID, Name: r.Name, Description: r.Description, Domains: r.Domains,
			IpRanges: r.IpRanges, Usage: r.Usage, MaxDays: r.MaxDays, CreatedByName: r.CreatedByName, UpdatedAt: r.UpdatedAt,
		}
		if seesTemplate(acc, p.ID, t.Name) {
			out.Body.Templates = append(out.Body.Templates, s.templateView(acc, t, p.Name, r.CaName))
		}
	}
	if len(out.Body.Templates) == 0 && !acc.Paths.SeesProject(p.ID) && !acc.Settings.Can(SettingsItem, policy.View) {
		return nil, apierr.NotFound("project")
	}
	return out, nil
}

// loadTemplate finds a template the caller sees, with its project and CA.
func (s *Service) loadTemplate(ctx context.Context, acc *policy.Access, project, name string) (gen.Project, gen.CertTemplate, gen.CertificateAuthority, error) {
	var t gen.CertTemplate
	var c gen.CertificateAuthority
	p, err := s.project(ctx, acc, project)
	if err != nil {
		return p, t, c, err
	}
	t, err = s.DB.GetCertTemplate(ctx, gen.GetCertTemplateParams{ProjectID: p.ID, Name: name})
	if db.IsNotFound(err) || err == nil && !seesTemplate(acc, p.ID, t.Name) {
		return p, t, c, apierr.NotFound("template")
	}
	if err != nil {
		return p, t, c, apierr.Internal(err)
	}
	c, err = s.DB.GetCAByID(ctx, t.CaID)
	if err != nil {
		return p, t, c, apierr.Internal(err)
	}
	return p, t, c, nil
}

// UpdateTemplateInput changes a template.
type UpdateTemplateInput struct {
	TemplateParam
	Body struct {
		TemplateFields
		version.Given
	}
}

func (s *Service) updateTemplate(ctx context.Context, in *UpdateTemplateInput) (*TemplateOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	if acc.Principal.Machine != nil {
		return nil, apierr.Forbidden()
	}
	p, t, c, err := s.loadTemplate(ctx, acc, in.Project, in.Template)
	if err != nil {
		return nil, err
	}
	if err := version.Check(in.Body.Version, templateVersion(t)); err != nil {
		return nil, err
	}
	f, fields := in.Body.clean()
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.UpdateCertTemplate(ctx, gen.UpdateCertTemplateParams{
			ID: t.ID, Description: f.Description, Domains: f.Domains, IpRanges: f.IPRanges, Usage: f.Usage, MaxDays: int32(f.MaxDays),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCATemplateUpdate, ResourceType: "cert_template", Resource: p.Name + "/" + t.Name,
			Detail: map[string]any{"domains": f.Domains, "ip_ranges": f.IPRanges, "usage": f.Usage, "max_days": f.MaxDays},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	t.Description, t.Domains, t.IpRanges, t.Usage, t.MaxDays, t.UpdatedAt = f.Description, f.Domains, f.IPRanges, f.Usage, int32(f.MaxDays), s.now()
	return &TemplateOutput{Body: s.templateView(acc, t, p.Name, c.Name)}, nil
}

func (s *Service) deleteTemplate(ctx context.Context, in *TemplateParam) (*struct{}, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	if acc.Principal.Machine != nil {
		return nil, apierr.Forbidden()
	}
	p, t, _, err := s.loadTemplate(ctx, acc, in.Project, in.Template)
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeleteCertTemplate(ctx, t.ID); err != nil {
			return err
		}
		// Policies naming only this template go with it.
		if err := q.DeleteScopePolicies(ctx, gen.DeleteScopePoliciesParams{ProjectID: p.ID, Scope: policy.TemplateScope(t.Name)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCATemplateDelete, ResourceType: "cert_template", Resource: p.Name + "/" + t.Name,
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// IssueInput issues a certificate.
type IssueInput struct {
	TemplateParam
	Body struct {
		// CSR is a PEM certificate request; its key becomes the certificate's.
		CSR string `json:"csr,omitempty" maxLength:"16384"`
		// KeyAlgorithm asks EnvArk to make the key and return it once.
		KeyAlgorithm string   `json:"key_algorithm,omitempty" enum:"ecdsa-p256,ecdsa-p384,rsa-2048,rsa-3072,rsa-4096"`
		CommonName   string   `json:"common_name,omitempty" maxLength:"64" doc:"A name or address the template allows, like the SAN names. Defaults to the CN of the CSR, then the first name, then the first address"`
		DNS          []string `json:"dns,omitempty" maxItems:"100" doc:"Defaults to the names of the CSR"`
		IPs          []string `json:"ips,omitempty" maxItems:"100" doc:"Defaults to the addresses of the CSR"`
		Days         int      `json:"days,omitempty" doc:"Defaults to the longest the template allows"`
	}
}

// IssueOutput is an issued certificate, with the key when EnvArk made it.
type IssueOutput struct {
	Body struct {
		Serial      string    `json:"serial"`
		NotBefore   time.Time `json:"not_before"`
		NotAfter    time.Time `json:"not_after"`
		Certificate string    `json:"certificate" doc:"PEM"`
		// Chain holds the intermediate CAs up to, not including, the root.
		Chain string `json:"chain" doc:"PEM"`
		Root  string `json:"root" doc:"PEM of the root CA, to install as trusted"`
		// PrivateKey is set only when EnvArk made the key; it is not kept.
		PrivateKey string `json:"private_key,omitempty" doc:"PKCS #8 PEM"`
	}
}

func (s *Service) issue(ctx context.Context, in *IssueInput) (*IssueOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, t, c, err := s.loadTemplate(ctx, acc, in.Project, in.Template)
	if err != nil {
		return nil, err
	}
	// Issuing uses a single-use grant on the template.
	if !acc.Settings.Can(SettingsItem, policy.Edit) && !acc.Paths.UseNamed(policy.KindTemplate, p.ID, t.Name, policy.ActionIssue) {
		return nil, apierr.Forbidden()
	}
	now := s.now()
	if c.RevokedAt != nil || !c.NotAfter.After(now) {
		return nil, apierr.Conflict(CodeCAUnusable, "the CA of the template was revoked or has expired")
	}
	b := in.Body
	var fields []apierr.FieldError
	var csr *x509.CertificateRequest
	switch {
	case (b.CSR == "") == (b.KeyAlgorithm == ""):
		fields = append(fields, apierr.Field("body.csr", CodeKeyChoice, "send a CSR, or a key algorithm for EnvArk to make the key"))
	case b.CSR != "":
		if csr, err = ParseCSR(b.CSR); err != nil {
			fields = append(fields, apierr.Field("body.csr", CodeInvalidCSR, "a PEM certificate request with a valid signature"))
		}
	case !slices.Contains(Algorithms, b.KeyAlgorithm):
		fields = append(fields, apierr.Field("body.key_algorithm", CodeInvalidAlg, "unknown algorithm"))
	}
	dns, ips := b.DNS, b.IPs
	if csr != nil && len(dns) == 0 && len(ips) == 0 {
		dns = csr.DNSNames
		for _, ip := range csr.IPAddresses {
			ips = append(ips, ip.String())
		}
	}
	var names []string
	for i, d := range dns {
		d = strings.ToLower(strings.TrimSpace(d))
		switch {
		case !ValidDNSName(d):
			fields = append(fields, apierr.Field("body.dns["+strconv.Itoa(i)+"]", CodeInvalidDomain, "a host name"))
		case !DomainAllowed(t.Domains, d):
			fields = append(fields, apierr.Field("body.dns["+strconv.Itoa(i)+"]", CodeDomainDenied, "the template does not allow this name"))
		case !slices.Contains(names, d):
			names = append(names, d)
		}
	}
	var addrs []netip.Addr
	for i, raw := range ips {
		a, err := netip.ParseAddr(strings.TrimSpace(raw))
		switch {
		case err != nil:
			fields = append(fields, apierr.Field("body.ips["+strconv.Itoa(i)+"]", CodeInvalidRange, "an IP address"))
		case !AddressAllowed(t.IpRanges, a):
			fields = append(fields, apierr.Field("body.ips["+strconv.Itoa(i)+"]", CodeAddressDenied, "the template does not allow this address"))
		case !slices.Contains(addrs, a.Unmap()):
			addrs = append(addrs, a.Unmap())
		}
	}
	if len(dns) == 0 && len(ips) == 0 {
		fields = append(fields, apierr.Field("body.dns", CodeNoSubject, "name at least one domain or IP address"))
	}
	days := b.Days
	if days == 0 {
		days = int(t.MaxDays)
	}
	notAfter := now.AddDate(0, 0, days)
	switch {
	case days < 1 || days > int(t.MaxDays):
		fields = append(fields, apierr.Field("body.days", CodeTooLong, "at most "+strconv.Itoa(int(t.MaxDays))+" days"))
	case notAfter.After(c.NotAfter) && b.Days != 0:
		fields = append(fields, apierr.Field("body.days", CodeOutlivesCA, "the certificate would outlive its CA"))
	case notAfter.After(c.NotAfter):
		// The template's default ends with the CA at the latest.
		notAfter = c.NotAfter
	}
	// A common name, given or taken from the CSR, is a name in the
	// certificate too: the template must allow it like the SAN names.
	cn, cnField := strings.TrimSpace(b.CommonName), "body.common_name"
	if cn == "" && csr != nil {
		cn, cnField = strings.TrimSpace(csr.Subject.CommonName), "body.csr"
	}
	if cn != "" {
		if a, err := netip.ParseAddr(cn); err == nil {
			if !AddressAllowed(t.IpRanges, a) {
				fields = append(fields, apierr.Field(cnField, CodeAddressDenied, "the template does not allow this address"))
			}
		} else {
			switch lower := strings.ToLower(cn); {
			case !ValidDNSName(lower):
				fields = append(fields, apierr.Field(cnField, CodeInvalidDomain, "a host name"))
			case !DomainAllowed(t.Domains, lower):
				fields = append(fields, apierr.Field(cnField, CodeDomainDenied, "the template does not allow this name"))
			}
		}
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	if cn == "" && len(names) > 0 {
		cn = names[0]
	}
	if cn == "" && len(addrs) > 0 {
		cn = addrs[0].String()
	}

	orgKey, err := s.Keys.UnwrapOrgKey(acc.Org.ID, acc.Org.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	issuer, err := issuerOf(orgKey, c)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &IssueOutput{}
	keySource := "csr"
	pub := any(nil)
	if csr != nil {
		pub = csr.PublicKey
	} else {
		k, err := NewKey(b.KeyAlgorithm)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		if out.Body.PrivateKey, err = KeyPEM(k); err != nil {
			return nil, apierr.Internal(err)
		}
		pub, keySource = k.Public(), "server"
	}
	der, err := IssueLeaf(issuer, pub, Leaf{CommonName: cn, DNS: names, IPs: addrs, Usage: t.Usage, NotAfter: notAfter}, s.crlURL(c.ID), now)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	chain, root, err := s.chainPEM(ctx, c)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	ipText := make([]string, len(addrs))
	for i, a := range addrs {
		ipText[i] = a.String()
	}
	actorType, actorID := "user", acc.Principal.UserID
	if acc.Principal.Machine != nil {
		actorType, actorID = "machine", acc.Principal.Machine.ID
	}
	serial := SerialHex(cert)
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := acc.Claim(ctx, q); err != nil {
			return err
		}
		if err := q.CreateIssuedCertificate(ctx, gen.CreateIssuedCertificateParams{
			ID: uuid.NewV7(), OrgID: acc.Org.ID, CaID: c.ID, TemplateID: &t.ID, ProjectID: &p.ID, TemplateName: t.Name,
			Serial: serial, CommonName: cn, Subject: cert.Subject.String(), DnsNames: nonNil(names), IpAddresses: ipText,
			NotBefore: cert.NotBefore, NotAfter: cert.NotAfter, Certificate: der, KeySource: keySource,
			IssuedByType: actorType, IssuedByID: &actorID, IssuedByName: acc.Principal.Name(), IssuedAt: now,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCAIssue, ResourceType: "cert_template", Resource: p.Name + "/" + t.Name,
			Detail: map[string]any{"ca": c.Name, "serial": serial, "common_name": cn, "dns": names, "ips": ipText, "not_after": cert.NotAfter, "key": keySource},
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.Serial, out.Body.NotBefore, out.Body.NotAfter = serial, cert.NotBefore, cert.NotAfter
	out.Body.Certificate, out.Body.Chain, out.Body.Root = PEM(der), chain, root
	return out, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// chainPEM returns the certificates from c up to, not including, its root,
// and the root apart.
func (s *Service) chainPEM(ctx context.Context, c gen.CertificateAuthority) (string, string, error) {
	var chain [][]byte
	for cur := c; ; {
		if cur.ParentID == nil {
			return PEM(chain...), PEM(cur.Certificate), nil
		}
		chain = append(chain, cur.Certificate)
		if len(chain) > 16 {
			return "", "", errChainTooLong
		}
		up, err := s.DB.GetCAByID(ctx, *cur.ParentID)
		if err != nil {
			return "", "", err
		}
		cur = up
	}
}

var errChainTooLong = errors.New("CA chain too long")

// RevokeIssuedInput revokes a certificate a CA issued.
type RevokeIssuedInput struct {
	CAParam
	Serial string `path:"serial" doc:"Lowercase hex, as the CA lists it"`
	Body   struct {
		Reason string `json:"reason,omitempty" enum:"unspecified,key_compromise,ca_compromise,affiliation_changed,superseded,cessation_of_operation" default:"unspecified"`
	}
}

// IssuedOutput is one issued certificate.
type IssuedOutput struct {
	Body IssuedCertificate
}

func (s *Service) revokeIssued(ctx context.Context, in *RevokeIssuedInput) (*IssuedOutput, error) {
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
	ic, err := s.DB.GetIssuedCertificate(ctx, gen.GetIssuedCertificateParams{CaID: c.ID, Serial: strings.ToLower(in.Serial)})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("certificate")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if ic.RevokedAt != nil {
		return nil, apierr.Conflict(CodeCertRevoked, "the certificate was revoked already")
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	now := s.now()
	by := acc.Principal.Name()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.RevokeIssuedCertificate(ctx, gen.RevokeIssuedCertificateParams{ID: ic.ID, RevokedAt: &now, Reason: &reason, RevokedByName: by}); err != nil {
			return err
		}
		if err := q.CreateRevocation(ctx, gen.CreateRevocationParams{
			ID: uuid.NewV7(), IssuerID: c.ID, Serial: ic.Serial, Kind: "certificate", Name: ic.CommonName,
			Subject: ic.Subject, Reason: reason, RevokedAt: now, RevokedByName: by,
		}); err != nil {
			return err
		}
		if _, err := s.resign(ctx, q, c.ID, false); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCACertRevoke, ResourceType: "ca", Resource: c.Name,
			Detail: map[string]any{"serial": ic.Serial, "common_name": ic.CommonName, "reason": reason},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	rows, err := s.DB.ListIssuedCertificates(ctx, gen.ListIssuedCertificatesParams{CaID: c.ID, Limit: MaxIssuedShown})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	for _, r := range rows {
		if r.Serial == ic.Serial {
			return &IssuedOutput{Body: issuedView(r)}, nil
		}
	}
	return &IssuedOutput{Body: IssuedCertificate{Serial: ic.Serial, CommonName: ic.CommonName, RevokedAt: &now, Reason: reason, RevokedBy: by}}, nil
}

func issuedView(r gen.ListIssuedCertificatesRow) IssuedCertificate {
	return IssuedCertificate{
		Serial: r.Serial, CommonName: r.CommonName, DNS: r.DnsNames, IPs: r.IpAddresses, Template: r.TemplateName,
		Project: r.ProjectName, NotBefore: r.NotBefore, NotAfter: r.NotAfter, KeySource: r.KeySource,
		IssuedBy: r.IssuedByName, IssuedType: r.IssuedByType, IssuedAt: r.IssuedAt,
		RevokedAt: r.RevokedAt, Reason: deref(r.RevocationReason), RevokedBy: r.RevokedByName,
	}
}
