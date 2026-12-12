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
