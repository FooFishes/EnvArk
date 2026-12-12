package api

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

// KMSKey is a KMS key with its public key (PEM, empty for symmetric keys).
type KMSKey struct {
	Project   string `json:"project"`
	Name      string `json:"name"`
	Purpose   string `json:"purpose"`
	Algorithm string `json:"algorithm"`
	PublicKey string `json:"public_key"`
}

// Signature is a signature over a digest, base64 encoded; ASN.1 DER for ECDSA.
// For a protected key Approval names the request that holds the signing,
// and Signature is empty.
type Signature struct {
	Signature string       `json:"signature"`
	Algorithm string       `json:"algorithm"`
	Scheme    string       `json:"scheme"`
	Approval  *ApprovalRef `json:"approval"`
}

// ApprovalRef names an approval request.
type ApprovalRef struct {
	Number    int       `json:"number"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Approval is an approval request as its submitter sees it.
type Approval struct {
	Number    int    `json:"number"`
	Status    string `json:"status"`
	Signature string `json:"signature"`
	Decision  *struct {
		By      string `json:"by"`
		Reason  string `json:"reason"`
		Failure string `json:"failure"`
	} `json:"decision"`
}

// GetApproval reads an approval request the caller submitted.
func (c *Client) GetApproval(ctx context.Context, org string, number int) (*Approval, error) {
	var out Approval
	if err := c.call(ctx, http.MethodGet, "/orgs/"+esc(org)+"/approval-requests/"+strconv.Itoa(number), nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

func kmsPath(org, project, key string) string {
	return "/orgs/" + esc(org) + "/projects/" + esc(project) + "/kms/keys/" + esc(key)
}

// GetKMSKey reads a KMS key and its public key.
func (c *Client) GetKMSKey(ctx context.Context, org, project, key string) (*KMSKey, error) {
	var out KMSKey
	if err := c.call(ctx, http.MethodGet, kmsPath(org, project, key), nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// KMSSign signs a SHA-256 digest (hex) with a key; scheme is "" or "pss" for
// RSA keys. note is shown to approvers when the key is protected.
func (c *Client) KMSSign(ctx context.Context, org, project, key, digest, scheme, note string) (*Signature, error) {
	body := map[string]string{"digest": digest}
	if scheme != "" {
		body["scheme"] = scheme
	}
	if note != "" {
		body["note"] = note
	}
	var out Signature
	if err := c.call(ctx, http.MethodPost, kmsPath(org, project, key)+"/sign", body, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// KMSVerify checks a base64 signature over a SHA-256 digest.
func (c *Client) KMSVerify(ctx context.Context, org, project, key, digest, signature, scheme string) (bool, error) {
	body := map[string]string{"digest": digest, "signature": signature}
	if scheme != "" {
		body["scheme"] = scheme
	}
	var out struct {
		Valid bool `json:"valid"`
	}
	if err := c.call(ctx, http.MethodPost, kmsPath(org, project, key)+"/verify", body, &out, true); err != nil {
		return false, err
	}
	return out.Valid, nil
}

// KMSEncrypt encrypts base64 plaintext and returns the envark:v1: ciphertext.
func (c *Client) KMSEncrypt(ctx context.Context, org, project, key, plaintext, aad string) (string, error) {
	body := map[string]string{"plaintext": plaintext}
	if aad != "" {
		body["context"] = aad
	}
	var out struct {
		Ciphertext string `json:"ciphertext"`
	}
	if err := c.call(ctx, http.MethodPost, kmsPath(org, project, key)+"/encrypt", body, &out, true); err != nil {
		return "", err
	}
	return out.Ciphertext, nil
}

// KMSDecrypt decrypts a ciphertext and returns the plaintext, base64 encoded.
func (c *Client) KMSDecrypt(ctx context.Context, org, project, key, ciphertext, aad string) (string, error) {
	body := map[string]string{"ciphertext": ciphertext}
	if aad != "" {
		body["context"] = aad
	}
	var out struct {
		Plaintext string `json:"plaintext"`
	}
	if err := c.call(ctx, http.MethodPost, kmsPath(org, project, key)+"/decrypt", body, &out, true); err != nil {
		return "", err
	}
	return out.Plaintext, nil
}
