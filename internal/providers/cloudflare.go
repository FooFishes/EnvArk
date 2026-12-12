package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Cloudflare pushes to the secrets of one Worker. The credential is an API
// token with the "Workers Scripts: Edit" permission on the account. A secret
// that changes takes effect in the Worker's latest deployment at once.
type Cloudflare struct{}

// CloudflareConfig is the non-secret setting of a Cloudflare target.
type CloudflareConfig struct {
	AccountID string `json:"account_id"`
	// Script is the Worker's name.
	Script string `json:"script"`
}

const cloudflareAPI = "https://api.cloudflare.com/client/v4"

// Workers allow 5 KiB per secret.
const cloudflareMaxValue = 5 * 1024

var (
	cloudflareAccount = regexp.MustCompile(`^[0-9a-f]{32}$`)
	cloudflareScript  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	cloudflareName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// cloudflareBase is replaced by tests.
var cloudflareBase = cloudflareAPI

func (Cloudflare) Kind() string { return "cloudflare" }

func (Cloudflare) Validate(raw json.RawMessage) (json.RawMessage, map[string]string) {
	var c CloudflareConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, map[string]string{"account_id": "invalid"}
	}
	c.AccountID = strings.ToLower(strings.TrimSpace(c.AccountID))
	c.Script = strings.TrimSpace(c.Script)
	bad := map[string]string{}
	if !cloudflareAccount.MatchString(c.AccountID) {
		bad["account_id"] = "invalid"
	}
	if !cloudflareScript.MatchString(c.Script) {
		bad["script"] = "invalid"
	}
	if len(bad) > 0 {
		return nil, bad
	}
	out, _ := json.Marshal(c)
	return out, nil
}

func (Cloudflare) CheckName(name string) string {
	if !cloudflareName.MatchString(name) {
		return "name_invalid"
	}
	return ""
}

func (Cloudflare) CheckValue(v Value) string {
	if len(encodeText(v)) > cloudflareMaxValue {
		return "value_too_large"
	}
	return ""
}

func (Cloudflare) Describe(raw json.RawMessage) string {
	var c CloudflareConfig
	_ = json.Unmarshal(raw, &c)
	return c.Script
}

func (Cloudflare) Open(raw json.RawMessage, token string) (Pusher, error) {
	var c CloudflareConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	return &cloudflarePusher{
		secrets: cloudflareBase + "/accounts/" + c.AccountID + "/workers/scripts/" + url.PathEscape(c.Script) + "/secrets",
		token:   token,
	}, nil
}

type cloudflarePusher struct {
	secrets, token string
}

func (c *cloudflarePusher) do(ctx context.Context, method, u string, body any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := HTTPClient.Do(req)
	if err != nil {
		return Fail(ReasonUnreachable, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if method == http.MethodDelete && resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode >= 300 {
		return StatusError(resp.StatusCode, string(b))
	}
	return nil
}

func (c *cloudflarePusher) Put(ctx context.Context, v Value) error {
	return c.do(ctx, http.MethodPut, c.secrets, map[string]string{"name": v.Name, "text": string(encodeText(v)), "type": "secret_text"})
}

func (c *cloudflarePusher) Delete(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, c.secrets+"/"+url.PathEscape(name), nil)
}

func (c *cloudflarePusher) Test(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, c.secrets, nil)
}
