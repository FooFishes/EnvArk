package pki

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// ListCertsInput selects projects; none lists every project the caller sees.
type ListCertsInput struct {
	Org      string   `path:"org" doc:"Organization slug"`
	Projects []string `query:"project" doc:"Project names; repeat for several"`
}

// CertProjectPath selects a project.
type CertProjectPath struct {
	Org     string `path:"org" doc:"Organization slug"`
	Project string `path:"project" doc:"Project name"`
}

// CertPath selects a certificate of a project.
type CertPath struct {
	Org     string `path:"org" doc:"Organization slug"`
	Project string `path:"project" doc:"Project name"`
	Cert    string `path:"cert" doc:"Certificate name"`
}

// CertCan is what the caller may do with a certificate besides viewing it
// and downloading it without its private key.
type CertCan struct {
	PrivateKey bool `json:"private_key" doc:"Download with the private key"`
	Manage     bool `json:"manage" doc:"Upload new versions and delete"`
}

func canOf(acc *policy.Access, project uuid.UUID, name string) CertCan {
	return CertCan{
		PrivateKey: can(acc, project, name, policy.ActionPrivateKey),
		Manage:     can(acc, project, name, policy.ActionManage),
	}
}

// CertSummary is a row of the certificate list.
type CertSummary struct {
	ID            string     `json:"id"`
	Project       string     `json:"project"`
	Name          string     `json:"name"`
	Category      string     `json:"category" enum:"web,mobile,payment,client"`
	Subject       string     `json:"subject" doc:"Subject of the leaf certificate; empty without a certificate"`
	NotAfter      *time.Time `json:"not_after,omitempty" doc:"Absent when the upload holds no X.509 certificate"`
	Status        string     `json:"status" enum:"expired,expiring,valid,none" doc:"expiring: the days left reached the earliest reminder point; none: no X.509 certificate"`
	DaysLeft      int        `json:"days_left" doc:"Days until expiry, a started day counting as one; 0 when expired or without expiry"`
	HasPrivateKey bool       `json:"has_private_key"`
	ChainComplete *bool      `json:"chain_complete,omitempty"`
	SourceFormat  string     `json:"source_format" enum:"pem,der,pkcs12,jks,pkcs8"`
	Version       int        `json:"version"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Can           CertCan    `json:"can"`
}

// CertListOutput lists the certificates of an organization.
type CertListOutput struct {
	Body struct {
		Certificates []CertSummary `json:"certificates"`
		ReminderDays []int         `json:"reminder_days" doc:"The organization's reminder points, largest first"`
	}
}

func (s *Service) list(ctx context.Context, in *ListCertsInput) (*CertListOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListCertificates(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	pts, err := reminderPoints(ctx, s.DB.Queries, acc.Org.Settings)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	at := time.Now()
	out := &CertListOutput{}
	out.Body.ReminderDays = pts
	out.Body.Certificates = make([]CertSummary, 0, len(rows))
	for _, r := range rows {
		if len(in.Projects) > 0 && !slices.Contains(in.Projects, r.ProjectName) {
			continue
		}
		if !sees(acc, r.ProjectID, r.Name) {
			continue
		}
		status, left := Status(r.NotAfter, at, pts)
		out.Body.Certificates = append(out.Body.Certificates, CertSummary{
			ID: r.ID.String(), Project: r.ProjectName, Name: r.Name, Category: r.Category, Subject: r.Subject, NotAfter: utc(r.NotAfter),
			Status: status, DaysLeft: left, HasPrivateKey: r.HasPrivateKey, ChainComplete: r.ChainComplete,
			SourceFormat: r.SourceFormat, Version: int(r.CurrentVersion), UpdatedAt: r.UpdatedAt, Can: canOf(acc, r.ProjectID, r.Name),
		})
	}
	return out, nil
}

// CertVersion is one uploaded version.
type CertVersion struct {
	Version       int        `json:"version"`
	SourceFormat  string     `json:"source_format" enum:"pem,der,pkcs12,jks,pkcs8"`
	FileName      string     `json:"file_name"`
	Size          int        `json:"size"`
	Subject       string     `json:"subject"`
	NotBefore     *time.Time `json:"not_before,omitempty"`
	NotAfter      *time.Time `json:"not_after,omitempty"`
	Status        string     `json:"status" enum:"expired,expiring,valid,none"`
	DaysLeft      int        `json:"days_left"`
	HasPrivateKey bool       `json:"has_private_key"`
	ChainComplete *bool      `json:"chain_complete,omitempty"`
	UploadedBy    string     `json:"uploaded_by"`
	UploadedAt    time.Time  `json:"uploaded_at"`
}

// CertDetailOutput is a certificate with everything parsed from its current version.
type CertDetailOutput struct {
	Body struct {
		Certificate CertSummary    `json:"certificate"`
		Current     CertVersion    `json:"current"`
		Details     CertDetails    `json:"details"`
		Versions    []CertVersion  `json:"versions" doc:"Newest first"`
		Reminders   []CertReminder `json:"reminders" doc:"Expiry reminders of the current version; empty without expiry"`
		Formats     []string       `json:"formats" doc:"Export formats the certificate can be downloaded in"`
	}
}

func (s *Service) get(ctx context.Context, in *CertPath) (*CertDetailOutput, error) {
	acc, p, err := s.project(ctx, in.Org, in.Project)
	if err != nil {
		return nil, err
	}
	c, err := s.load(ctx, acc, p, in.Cert)
	if err != nil {
		return nil, err
	}
	return s.detail(ctx, s.DB.Queries, acc, p, c)
}

func (s *Service) detail(ctx context.Context, q *gen.Queries, acc *policy.Access, p gen.Project, c gen.Certificate) (*CertDetailOutput, error) {
	org := acc.Org
	versions, err := q.ListCertificateVersions(ctx, c.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cur, err := q.GetCertificateVersion(ctx, gen.GetCertificateVersionParams{CertificateID: c.ID, Version: c.CurrentVersion})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var d CertDetails
	if err := json.Unmarshal(cur.Details, &d); err != nil {
		return nil, apierr.Internal(err)
	}
	pts, err := reminderPoints(ctx, q, org.Settings)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	at := time.Now()
	out := &CertDetailOutput{}
	out.Body.Details = d
	out.Body.Versions = make([]CertVersion, 0, len(versions))
	for _, v := range versions {
		status, left := Status(v.NotAfter, at, pts)
		cv := CertVersion{
			Version: int(v.Version), SourceFormat: v.SourceFormat, FileName: v.FileName, Size: int(v.Size), Subject: v.Subject,
			NotBefore: utc(v.NotBefore), NotAfter: utc(v.NotAfter), Status: status, DaysLeft: left,
			HasPrivateKey: v.HasPrivateKey, ChainComplete: v.ChainComplete, UploadedBy: v.UploadedByName, UploadedAt: v.CreatedAt,
		}
		out.Body.Versions = append(out.Body.Versions, cv)
		if v.Version == c.CurrentVersion {
			out.Body.Current = cv
		}
	}
	cv := out.Body.Current
	out.Body.Certificate = CertSummary{
		ID: c.ID.String(), Project: p.Name, Name: c.Name, Category: c.Category, Subject: cv.Subject, NotAfter: cv.NotAfter,
		Status: cv.Status, DaysLeft: cv.DaysLeft, HasPrivateKey: cv.HasPrivateKey, ChainComplete: cv.ChainComplete,
		SourceFormat: cv.SourceFormat, Version: cv.Version, UpdatedAt: c.UpdatedAt, Can: canOf(acc, p.ID, c.Name),
	}
	out.Body.Reminders = []CertReminder{}
	if cur.NotAfter != nil {
		sent, err := q.ListCertificateReminders(ctx, cur.ID)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		m := make(map[int]time.Time, len(sent))
		for _, r := range sent {
			m[int(r.Days)] = r.SentAt
		}
		out.Body.Reminders = ReminderStates(pts, *cur.NotAfter, at, m)
		counts, err := q.CountReminderDeliveries(ctx, cur.ID)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		for i := range out.Body.Reminders {
			out.Body.Reminders[i].Deliveries = deliveriesOf(counts, out.Body.Reminders[i].Days)
		}
	}
	out.Body.Formats = Available(len(d.Certificates) > 0)
	return out, nil
}

// CertUploadBody is a certificate file with what opens it.
type CertUploadBody struct {
	File        []byte `json:"file" doc:"The certificate, key store or key file"`
	FileName    string `json:"file_name,omitempty" maxLength:"255"`
	Password    string `json:"password,omitempty" maxLength:"1024" doc:"Opens a PKCS#12 file, a JKS key store or an encrypted private key"`
	KeyFile     []byte `json:"key_file,omitempty" doc:"A separate private key for a certificate uploaded without one"`
	KeyPassword string `json:"key_password,omitempty" maxLength:"1024" doc:"Opens the separate key file, or a JKS key entry whose password differs from the store's"`
}

// CertInspection is what an upload holds.
type CertInspection struct {
	SourceFormat      string      `json:"source_format" enum:"pem,der,pkcs12,jks,pkcs8"`
	SuggestedCategory string      `json:"suggested_category" enum:"web,mobile,payment,client"`
	Details           CertDetails `json:"details"`
	NotAfter          *time.Time  `json:"not_after,omitempty"`
	Status            string      `json:"status" enum:"expired,expiring,valid,none"`
	DaysLeft          int         `json:"days_left"`
}

// InspectCertInput parses an upload without saving it.
type InspectCertInput struct {
	CertProjectPath
	Body CertUploadBody
}

// InspectCertOutput is the parse result shown before saving.
type InspectCertOutput struct {
	Body CertInspection
}

func (s *Service) parseUpload(b CertUploadBody) (*Bundle, error) {
	var fields []apierr.FieldError
	if len(b.File) > MaxFileSize {
		fields = append(fields, apierr.Field("body.file", apierr.CodeFileTooLarge, "larger than 1 MiB"))
	}
	if len(b.KeyFile) > MaxFileSize {
		fields = append(fields, apierr.Field("body.key_file", apierr.CodeFileTooLarge, "larger than 1 MiB"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	bundle, err := Parse(Input{File: b.File, Password: b.Password, KeyFile: b.KeyFile, KeyPassword: b.KeyPassword, Roots: s.Roots})
	var pe *ParseError
	if errors.As(err, &pe) {
		return nil, apierr.Invalid(apierr.Field("body."+pe.Field, pe.Code, pe.Detail))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return bundle, nil
}

func inspection(b *Bundle, pts []int) CertInspection {
	d := Describe(b)
	out := CertInspection{SourceFormat: b.Format, SuggestedCategory: SuggestCategory(b), Details: d, Status: StatusNone}
	if len(b.Certs) > 0 {
		na := b.Certs[0].NotAfter.UTC()
		out.NotAfter = &na
		out.Status, out.DaysLeft = Status(&na, time.Now(), pts)
	}
	return out
}

// uploader finds a project the caller may upload certificates to.
func (s *Service) uploader(ctx context.Context, org, project string) (*policy.Access, gen.Project, error) {
	acc, p, err := s.project(ctx, org, project)
	if err != nil {
		return nil, p, err
	}
	if !canUpload(acc, p.ID) {
		return nil, p, apierr.Forbidden()
	}
	return acc, p, nil
}

func (s *Service) inspect(ctx context.Context, in *InspectCertInput) (*InspectCertOutput, error) {
	acc, _, err := s.uploader(ctx, in.Org, in.Project)
	if err != nil {
		return nil, err
	}
	b, err := s.parseUpload(in.Body)
	if err != nil {
		return nil, err
	}
	pts, err := reminderPoints(ctx, s.DB.Queries, acc.Org.Settings)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &InspectCertOutput{Body: inspection(b, pts)}, nil
}

// CreateCertInput uploads a new certificate.
type CreateCertInput struct {
	CertProjectPath
	Body struct {
		CertUploadBody
		Name     string `json:"name" doc:"1 to 63 lowercase letters, digits and hyphens, not starting with a hyphen; others fail with invalid_name"`
		Category string `json:"category" enum:"web,mobile,payment,client"`
	}
}

func (s *Service) create(ctx context.Context, in *CreateCertInput) (*CertDetailOutput, error) {
	acc, p, err := s.uploader(ctx, in.Org, in.Project)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Body.Name)
	if !namePattern.MatchString(name) {
		return nil, apierr.Invalid(apierr.Field("body.name", "invalid_name", "lowercase letters, digits and hyphens"))
	}
	b, err := s.parseUpload(in.Body.CertUploadBody)
	if err != nil {
		return nil, err
	}
	id := uuid.NewV7()
	var c gen.Certificate
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateCertificate(ctx, gen.CreateCertificateParams{ID: id, OrgID: acc.Org.ID, ProjectID: p.ID, Name: name, Category: in.Body.Category}); err != nil {
			return err
		}
		if err := s.insertVersion(ctx, q, p, id, 1, b, in.Body.CertUploadBody); err != nil {
			return err
		}
		var err error
		if c, err = q.LockCertificate(ctx, gen.LockCertificateParams{OrgID: acc.Org.ID, ID: id}); err != nil {
			return err
		}
		if err := grantUploader(ctx, q, acc, p.ID, name); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCertCreate, ResourceType: "certificate", Resource: p.Name + "/" + name,
			Detail: map[string]any{"category": in.Body.Category, "format": b.Format, "private_key": b.Key != nil},
		})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "certificate name taken", apierr.Field("body.name", apierr.CodeNameTaken, "certificate name taken"))
	}
	if err != nil {
		return nil, fail(err)
	}
	if acc, err = s.Access.ForOrg(ctx, in.Org); err != nil {
		return nil, err
	}
	return s.detail(ctx, s.DB.Queries, acc, p, c)
}

// grantUploader gives a user who uploads a certificate every action on it
// when no policy or 证书托管 gives them any, so the uploader keeps it in
// view and in hand. A user who holds some action already gets nothing more:
// in particular not the private key their policies withhold. Machine
// identities get no policy: an administrator grants them.
func grantUploader(ctx context.Context, q *gen.Queries, acc *policy.Access, project uuid.UUID, name string) error {
	if acc.Principal.Machine != nil {
		return nil
	}
	for _, a := range policy.CertActions {
		if can(acc, project, name, a) {
			return nil
		}
	}
	acts := make([]string, len(policy.CertActions))
	for i, a := range policy.CertActions {
		acts[i] = string(a)
	}
	creator := acc.Principal.UserID
	return q.CreatePathPolicy(ctx, gen.CreatePathPolicyParams{
		ID: uuid.NewV7(), OrgID: acc.Org.ID, ProjectID: project, SubjectType: "user", SubjectID: creator,
		Scope: policy.CertScope(name), Actions: acts, CreatedBy: &creator,
	})
}

func (s *Service) insertVersion(ctx context.Context, q *gen.Queries, p gen.Project, certID uuid.UUID, version int32, b *Bundle, up CertUploadBody) error {
	id := uuid.NewV7()
	plain, err := Encode(b)
	if err != nil {
		return err
	}
	defer clear(plain)
	ct, dk, err := s.seal(p, id, plain)
	if err != nil {
		return err
	}
	d := Describe(b)
	details, err := json.Marshal(d)
	if err != nil {
		return err
	}
	row := gen.InsertCertificateVersionParams{
		ID: id, CertificateID: certID, Version: version, SourceFormat: b.Format, FileName: cleanFileName(up.FileName),
		Size: int32(len(up.File) + len(up.KeyFile)), HasPrivateKey: b.Key != nil, Details: details, Ciphertext: ct, DataKey: dk,
	}
	if len(b.Certs) > 0 {
		leaf := b.Certs[0]
		row.Subject = d.Certificates[0].Subject.Text
		row.NotBefore, row.NotAfter = ptr(leaf.NotBefore.UTC()), ptr(leaf.NotAfter.UTC())
		row.ChainComplete = ptr(b.ChainComplete)
	}
	if pr := auth.FromContext(ctx); pr != nil {
		row.UploadedByName = pr.Name()
		if pr.Machine == nil {
			row.UploadedBy = ptr(pr.UserID)
		}
	}
	return q.InsertCertificateVersion(ctx, row)
}

func cleanFileName(n string) string {
	n = strings.TrimSpace(n)
	if i := strings.LastIndexAny(n, `/\`); i >= 0 {
		n = n[i+1:]
	}
	for utf8.RuneCountInString(n) > 255 {
		_, size := utf8.DecodeLastRuneInString(n)
		n = n[:len(n)-size]
	}
	return n
}

// NewCertVersionInput uploads a version that replaces the current one.
type NewCertVersionInput struct {
	CertPath
	Body CertUploadBody
}

// manager finds a certificate the caller may manage: 404 when the caller
// does not see it, 403 when they see it without manage.
func (s *Service) manager(ctx context.Context, in *CertPath) (*policy.Access, gen.Project, gen.Certificate, error) {
	acc, p, err := s.project(ctx, in.Org, in.Project)
	if err != nil {
		return nil, p, gen.Certificate{}, err
	}
	c, err := s.load(ctx, acc, p, in.Cert)
	if err != nil {
		return nil, p, c, err
	}
	if !can(acc, p.ID, c.Name, policy.ActionManage) {
		return nil, p, c, apierr.Forbidden()
	}
	return acc, p, c, nil
}

func (s *Service) newVersion(ctx context.Context, in *NewCertVersionInput) (*CertDetailOutput, error) {
	acc, p, c, err := s.manager(ctx, &in.CertPath)
	if err != nil {
		return nil, err
	}
	b, err := s.parseUpload(in.Body)
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		locked, err := q.LockCertificate(ctx, gen.LockCertificateParams{OrgID: acc.Org.ID, ID: c.ID})
		if db.IsNotFound(err) {
			return apierr.NotFound("certificate")
		}
		if err != nil {
			return err
		}
		next := locked.CurrentVersion + 1
		if err := s.insertVersion(ctx, q, p, c.ID, next, b, in.Body); err != nil {
			return err
		}
		if err := q.SetCertificateVersion(ctx, gen.SetCertificateVersionParams{ID: c.ID, CurrentVersion: next}); err != nil {
			return err
		}
		if c, err = q.LockCertificate(ctx, gen.LockCertificateParams{OrgID: acc.Org.ID, ID: c.ID}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCertVersion, ResourceType: "certificate", Resource: p.Name + "/" + c.Name,
			Detail: map[string]any{"version": next, "format": b.Format, "private_key": b.Key != nil},
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	return s.detail(ctx, s.DB.Queries, acc, p, c)
}

func (s *Service) delete(ctx context.Context, in *CertPath) (*struct{}, error) {
	acc, p, c, err := s.manager(ctx, in)
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		n, err := q.DeleteCertificate(ctx, gen.DeleteCertificateParams{OrgID: acc.Org.ID, ID: c.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.NotFound("certificate")
		}
		// Policies on this one certificate go with it.
		if err := q.DeleteScopePolicies(ctx, gen.DeleteScopePoliciesParams{ProjectID: p.ID, Scope: policy.CertScope(c.Name)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCertDelete, ResourceType: "certificate", Resource: p.Name + "/" + c.Name,
			Detail: map[string]any{"versions": c.CurrentVersion},
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

// ExportCertInput downloads a certificate.
type ExportCertInput struct {
	CertPath
	Body struct {
		Format   string `json:"format" enum:"pem,pkcs12,jks,base64"`
		Password string `json:"password,omitempty" maxLength:"1024" doc:"Export password; required for pkcs12 and jks"`
		Version  int    `json:"version,omitempty" minimum:"1" doc:"Defaults to the current version"`
	}
}

// ExportCertOutput is the downloaded file.
type ExportCertOutput struct {
	Body struct {
		FileName   string `json:"file_name"`
		Content    []byte `json:"content"`
		PrivateKey bool   `json:"private_key" doc:"Whether the file includes the private key; only callers granted private_key get it"`
	}
}

func (s *Service) export(ctx context.Context, in *ExportCertInput) (*ExportCertOutput, error) {
	acc, p, err := s.project(ctx, in.Org, in.Project)
	if err != nil {
		return nil, err
	}
	c, err := s.load(ctx, acc, p, in.Cert)
	if err != nil {
		return nil, err
	}
	version := c.CurrentVersion
	if in.Body.Version > 0 {
		version = int32(in.Body.Version)
	}
	v, err := s.DB.GetCertificateVersion(ctx, gen.GetCertificateVersionParams{CertificateID: c.ID, Version: version})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("certificate version")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	b, err := s.open(p, v)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	format := in.Body.Format
	if !slices.Contains(Available(len(b.Certs) > 0), format) {
		return nil, apierr.Invalid(apierr.Field("body.format", CodeFormatUnavailable, "the upload holds no certificate"))
	}
	if NeedsPassword(format) {
		switch n := utf8.RuneCountInString(in.Body.Password); {
		case n == 0:
			return nil, apierr.Invalid(apierr.Field("body.password", CodeExportPasswordRequired, "PKCS#12 and JKS need an export password"))
		case n < MinExportPassword:
			return nil, apierr.Invalid(apierr.Field("body.password", CodeExportPasswordTooShort, "at least 6 characters"))
		}
	}
	withKey := b.Key != nil && can(acc, p.ID, c.Name, policy.ActionPrivateKey)
	if len(b.Certs) == 0 && !withKey {
		return nil, apierr.Forbidden()
	}
	// A download uses a single-use grant on the certificate.
	action := policy.ActionView
	if withKey {
		action = policy.ActionPrivateKey
	}
	// The checks above allowed the download; this notes the use when only a
	// single-use grant allows it.
	if !acc.Settings.Can(itemHosted, policy.Edit) {
		acc.Paths.UseNamed(policy.KindCert, p.ID, c.Name, action)
	}
	data, err := Export(b, format, in.Body.Password, withKey, c.Name)
	if err != nil {
		if strings.HasPrefix(err.Error(), "pkcs12: ") {
			return nil, apierr.Invalid(apierr.Field("body.password", CodeExportPasswordInvalid, err.Error()))
		}
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := acc.Claim(ctx, q); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionCertExport, ResourceType: "certificate", Resource: p.Name + "/" + c.Name,
			Detail: map[string]any{"version": v.Version, "format": format, "private_key": withKey},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ExportCertOutput{}
	out.Body.FileName = c.Name
	if version != c.CurrentVersion {
		out.Body.FileName += "-v" + strconv.Itoa(int(version))
	}
	out.Body.FileName += FileExtension(format)
	out.Body.Content = data
	out.Body.PrivateKey = withKey
	return out, nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	return ptr(t.UTC())
}
