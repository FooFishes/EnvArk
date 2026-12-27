package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// MachineToken is an access token of a machine identity.
type MachineToken struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	Org         string    `json:"org"`
	Identity    struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"identity"`
}

// LoginAppRole trades AppRole credentials for an access token.
func (c *Client) LoginAppRole(ctx context.Context, clientID, secret string) (*MachineToken, error) {
	var out MachineToken
	in := map[string]string{"client_id": clientID, "secret": secret}
	if err := c.call(ctx, http.MethodPost, "/auth/machine/approle", in, &out, false); err != nil {
		return nil, err
	}
	return &out, nil
}

// LoginOIDC trades a CI platform's OIDC token for an access token.
func (c *Client) LoginOIDC(ctx context.Context, org, jwt, rule string) (*MachineToken, error) {
	var out MachineToken
	in := map[string]string{"org": org, "token": jwt}
	if rule != "" {
		in["rule"] = rule
	}
	if err := c.call(ctx, http.MethodPost, "/auth/machine/oidc", in, &out, false); err != nil {
		return nil, err
	}
	return &out, nil
}

// GitHubOIDCToken asks the GitHub Actions runner for an OIDC token with the
// given audience. requestURL and requestToken are the runner's
// ACTIONS_ID_TOKEN_REQUEST_URL and ACTIONS_ID_TOKEN_REQUEST_TOKEN.
func GitHubOIDCToken(ctx context.Context, hc *http.Client, requestURL, requestToken, audience string) (string, error) {
	u, err := url.Parse(requestURL)
	if err != nil {
		return "", fmt.Errorf("ACTIONS_ID_TOKEN_REQUEST_URL: %w", err)
	}
	q := u.Query()
	q.Set("audience", audience)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "bearer "+requestToken)
	req.Header.Set("Accept", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", i18n.Errorf("GitHub Actions refused the OIDC token request: %s", "GitHub Actions 拒绝了 OIDC 令牌请求：%s", res.Status)
	}
	var body struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.Value == "" {
		return "", i18n.NewError("GitHub Actions returned no OIDC token", "GitHub Actions 没有返回 OIDC 令牌")
	}
	return body.Value, nil
}

// MachineTokenInfo describes the caller's machine access token.
type MachineTokenInfo struct {
	Org      string `json:"org"`
	Identity struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"identity"`
	ExpiresAt time.Time `json:"expires_at"`
}

// MachineToken describes the machine access token requests are signed with.
func (c *Client) MachineToken(ctx context.Context) (*MachineTokenInfo, error) {
	var out MachineTokenInfo
	if err := c.call(ctx, http.MethodGet, "/auth/machine/token", nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}
