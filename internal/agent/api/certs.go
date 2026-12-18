package api

import (
	"context"
	"net/http"
	"time"
)

// CertTemplate is an issuing template of a private CA.
type CertTemplate struct {
	Name     string   `json:"name"`
	Project  string   `json:"project"`
	CA       string   `json:"ca"`
	Domains  []string `json:"domains"`
	IPRanges []string `json:"ip_ranges"`
	Usage    string   `json:"usage"`
	MaxDays  int      `json:"max_days"`
	CanIssue bool     `json:"can_issue"`
}

func templatesPath(org, project string) string {
	return "/orgs/" + esc(org) + "/projects/" + esc(project) + "/cert-templates"
}

// ListCertTemplates lists the templates of a project the caller sees.
func (c *Client) ListCertTemplates(ctx context.Context, org, project string) ([]CertTemplate, error) {
	var out struct {
		Templates []CertTemplate `json:"templates"`
	}
	if err := c.call(ctx, http.MethodGet, templatesPath(org, project), nil, &out, true); err != nil {
		return nil, err
	}
	return out.Templates, nil
}

// IssueRequest asks a template for a certificate: with a CSR, or with a key
// algorithm for the server to make the key.
type IssueRequest struct {
	CSR          string   `json:"csr,omitempty"`
	KeyAlgorithm string   `json:"key_algorithm,omitempty"`
	CommonName   string   `json:"common_name,omitempty"`
	DNS          []string `json:"dns,omitempty"`
	IPs          []string `json:"ips,omitempty"`
	Days         int      `json:"days,omitempty"`
}

// Issued is an issued certificate; PrivateKey is set only when the server
// made the key.
type Issued struct {
	Serial      string    `json:"serial"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	Certificate string    `json:"certificate"`
	Chain       string    `json:"chain"`
	Root        string    `json:"root"`
	PrivateKey  string    `json:"private_key"`
}

// IssueCertificate issues a certificate within a template.
func (c *Client) IssueCertificate(ctx context.Context, org, project, template string, req IssueRequest) (*Issued, error) {
	var out Issued
	if err := c.call(ctx, http.MethodPost, templatesPath(org, project)+"/"+esc(template)+"/issue", req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// CertUpload is a certificate file with what opens it.
type CertUpload struct {
	File        []byte `json:"file"`
	FileName    string `json:"file_name,omitempty"`
	Password    string `json:"password,omitempty"`
	KeyFile     []byte `json:"key_file,omitempty"`
	KeyPassword string `json:"key_password,omitempty"`
}

// HostedCert is the current version of a hosted certificate.
type HostedCert struct {
	Certificate struct {
		Name     string `json:"name"`
		Category string `json:"category"`
	} `json:"certificate"`
	Current struct {
		Version       int        `json:"version"`
		Subject       string     `json:"subject"`
		NotAfter      *time.Time `json:"not_after"`
		HasPrivateKey bool       `json:"has_private_key"`
	} `json:"current"`
}

func certsPath(org, project string) string {
	return "/orgs/" + esc(org) + "/projects/" + esc(project) + "/certs"
}

// InspectCertificate tells what an upload holds, including the category it suggests.
func (c *Client) InspectCertificate(ctx context.Context, org, project string, up CertUpload) (category string, err error) {
	var out struct {
		SuggestedCategory string `json:"suggested_category"`
	}
	err = c.call(ctx, http.MethodPost, "/orgs/"+esc(org)+"/projects/"+esc(project)+"/inspect-certificate", up, &out, true)
	return out.SuggestedCategory, err
}

// CreateCertificate uploads a new certificate to a project.
func (c *Client) CreateCertificate(ctx context.Context, org, project, name, category string, up CertUpload) (*HostedCert, error) {
	body := struct {
		CertUpload
		Name     string `json:"name"`
		Category string `json:"category"`
	}{up, name, category}
	var out HostedCert
	if err := c.call(ctx, http.MethodPost, certsPath(org, project), body, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// UploadCertificateVersion uploads a new version that replaces the current one.
func (c *Client) UploadCertificateVersion(ctx context.Context, org, project, name string, up CertUpload) (*HostedCert, error) {
	var out HostedCert
	if err := c.call(ctx, http.MethodPost, certsPath(org, project)+"/"+esc(name)+"/versions", up, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetCertificate reads the current version of a hosted certificate.
func (c *Client) GetCertificate(ctx context.Context, org, project, name string) (*HostedCert, error) {
	var out HostedCert
	if err := c.call(ctx, http.MethodGet, certsPath(org, project)+"/"+esc(name), nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// CertExport chooses the format of a download.
type CertExport struct {
	Format   string `json:"format"`
	Password string `json:"password,omitempty"`
	Version  int    `json:"version,omitempty"`
}

// ExportedCert is a downloaded certificate file. PrivateKey reports whether
// the file holds the private key: only callers allowed to download it get it.
type ExportedCert struct {
	FileName   string `json:"file_name"`
	Content    []byte `json:"content"`
	PrivateKey bool   `json:"private_key"`
}

// ExportCertificate downloads a certificate in a chosen format.
func (c *Client) ExportCertificate(ctx context.Context, org, project, name string, x CertExport) (*ExportedCert, error) {
	var out ExportedCert
	if err := c.call(ctx, http.MethodPost, certsPath(org, project)+"/"+esc(name)+"/export", x, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// CAName is a CA whose certificate the caller may download.
type CAName struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// ListCACertificates lists the CAs of an organization whose certificate
// every member and machine identity may download; revoked CAs are left out.
func (c *Client) ListCACertificates(ctx context.Context, org string) ([]CAName, error) {
	var out struct {
		CAs []CAName `json:"cas"`
	}
	if err := c.call(ctx, http.MethodGet, "/orgs/"+esc(org)+"/ca-certificates", nil, &out, true); err != nil {
		return nil, err
	}
	return out.CAs, nil
}

// CACertificate is the certificate of a CA as PEM, with a file name to save
// it under.
type CACertificate struct {
	PEM      string `json:"pem"`
	FileName string `json:"file_name"`
}

// GetCACertificate reads the certificate of a CA; chain appends the
// certificates of the CAs above it, up to the root.
func (c *Client) GetCACertificate(ctx context.Context, org, ca string, chain bool) (*CACertificate, error) {
	path := "/orgs/" + esc(org) + "/cas/" + esc(ca) + "/certificate"
	if chain {
		path += "?chain=true"
	}
	var out CACertificate
	if err := c.call(ctx, http.MethodGet, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}
