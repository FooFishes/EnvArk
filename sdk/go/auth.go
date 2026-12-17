package envark

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Credentials sign a client in as a machine identity: AppRole or OIDC.
type Credentials interface {
	login(ctx context.Context, c *Client) (*token, error)
}

// AppRole signs in with the Client ID and secret of an AppRole.
func AppRole(clientID, secret string) Credentials {
	return appRole{clientID: clientID, secret: secret}
}

// OIDC signs in with an OIDC token from a CI platform, such as GitHub
// Actions or GitLab CI, trusted by an OIDC rule of the organization. token is
// called at each sign-in for a fresh OIDC token; rule names the rule, empty
// when only one rule of the organization matches.
func OIDC(org string, token func(ctx context.Context) (string, error), rule string) Credentials {
	return oidc{org: org, token: token, rule: rule}
}

type appRole struct{ clientID, secret string }

type oidc struct {
	org   string
	token func(ctx context.Context) (string, error)
	rule  string
}

// token is an access token of the machine identity.
type token struct {
	access    string
	org       string
	expires   time.Time
	lifetime  time.Duration
	renewable bool
}

type tokenBody struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	ExpiresIn   int64     `json:"expires_in"`
	Org         string    `json:"org"`
	Renewable   bool      `json:"renewable"`
}

func (b tokenBody) token() *token {
	return &token{
		access: b.AccessToken, org: b.Org, expires: b.ExpiresAt,
		lifetime: time.Duration(b.ExpiresIn) * time.Second, renewable: b.Renewable,
	}
}

func (a appRole) login(ctx context.Context, c *Client) (*token, error) {
	var out tokenBody
	in := map[string]string{"client_id": a.clientID, "secret": a.secret}
	if err := c.send(ctx, http.MethodPost, "/auth/machine/approle", "", in, &out); err != nil {
		return nil, err
	}
	return out.token(), nil
}

func (o oidc) login(ctx context.Context, c *Client) (*token, error) {
	if o.token == nil {
		return nil, errors.New("envark: OIDC needs a function that returns the OIDC token")
	}
	jwt, err := o.token(ctx)
	if err != nil {
		return nil, err
	}
	in := map[string]string{"org": o.org, "token": jwt}
	if o.rule != "" {
		in["rule"] = o.rule
	}
	var out tokenBody
	if err := c.send(ctx, http.MethodPost, "/auth/machine/oidc", "", in, &out); err != nil {
		return nil, err
	}
	return out.token(), nil
}

// renewAhead is how long before expiry a token is renewed or replaced: a
// tenth of its lifetime, at most a minute.
func (t *token) renewAhead() time.Duration {
	return min(t.lifetime/10, time.Minute)
}

func (t *token) due(now time.Time) bool { return now.After(t.expires.Add(-t.renewAhead())) }

// token returns an access token that does not expire soon: the current one,
// renewed, or a new sign-in.
func (c *Client) token(ctx context.Context) (*token, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.tok != nil && !c.tok.due(now) {
		return c.tok, nil
	}
	if c.tok != nil && c.tok.renewable && now.Before(c.tok.expires) {
		var out struct {
			ExpiresAt time.Time `json:"expires_at"`
		}
		// A token at its renewal limit is replaced by a new sign-in.
		err := c.send(ctx, http.MethodPost, "/auth/machine/renew", c.tok.access, nil, &out)
		if err == nil && out.ExpiresAt.After(c.tok.expires) {
			c.tok.expires = out.ExpiresAt
			return c.tok, nil
		}
	}
	t, err := c.creds.login(ctx, c)
	if err != nil {
		return nil, err
	}
	c.tok = t
	return t, nil
}

// drop forgets t when the server no longer accepts it.
func (c *Client) drop(t *token) {
	c.mu.Lock()
	if c.tok == t {
		c.tok = nil
	}
	c.mu.Unlock()
}
