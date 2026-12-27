package api

import (
	"context"
	"net/http"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Problem codes of the device login poll (RFC 8628).
const (
	CodePending      = "authorization_pending"
	CodeSlowDown     = "slow_down"
	CodeAccessDenied = "access_denied"
	CodeExpiredToken = "expired_token"
	CodeInvalidGrant = "invalid_grant"
)

// pollUnit is the unit of the server's interval and expires_in; tests shrink it.
var pollUnit = time.Second

var (
	// ErrLoginDenied means the developer chose 拒绝 on the confirmation page.
	ErrLoginDenied = i18n.NewError("the login was denied", "登录已被拒绝")
	// ErrLoginExpired means nobody confirmed the code in time.
	ErrLoginExpired = i18n.NewError("the code has expired", "短码已过期")
)

// DeviceLogin is a started login waiting for confirmation in a browser.
type DeviceLogin struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// User is the account of a command-line login.
type User struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

// Org names an organization.
type Org struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Device is one command-line login.
type Device struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// Login is a finished command-line login.
type Login struct {
	AccessToken string `json:"access_token"`
	User        User   `json:"user"`
	Orgs        []Org  `json:"orgs"`
	Device      Device `json:"device"`
}

// Whoami describes the caller of a command-line token.
type Whoami struct {
	User   User   `json:"user"`
	Orgs   []Org  `json:"orgs"`
	Device Device `json:"device"`
}

// StartDeviceLogin asks for a short code for this device.
func (c *Client) StartDeviceLogin(ctx context.Context, deviceName string) (*DeviceLogin, error) {
	var out DeviceLogin
	err := c.call(ctx, http.MethodPost, "/auth/cli/device", map[string]string{"device_name": deviceName}, &out, false)
	if err != nil {
		return nil, err
	}
	if out.Interval <= 0 {
		out.Interval = 5
	}
	return &out, nil
}

// PollDeviceLogin asks once whether the login was confirmed.
func (c *Client) PollDeviceLogin(ctx context.Context, deviceCode string) (*Login, error) {
	var out Login
	err := c.call(ctx, http.MethodPost, "/auth/cli/token", map[string]string{"device_code": deviceCode}, &out, false)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// WaitDeviceLogin polls until the login is allowed, denied or expired.
// It returns ErrLoginDenied or ErrLoginExpired for those outcomes.
func (c *Client) WaitDeviceLogin(ctx context.Context, d *DeviceLogin) (*Login, error) {
	interval := time.Duration(d.Interval) * pollUnit
	deadline := time.Now().Add(time.Duration(d.ExpiresIn)*pollUnit + interval)
	for {
		t := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
		login, err := c.PollDeviceLogin(ctx, d.DeviceCode)
		switch Code(err) {
		case "":
			if err != nil && time.Now().Before(deadline) && ctx.Err() == nil {
				continue // a network hiccup: keep polling until the code runs out
			}
			if err != nil {
				return nil, err
			}
			return login, nil
		case CodePending:
		case CodeSlowDown:
			interval += 5 * pollUnit
		case CodeAccessDenied:
			return nil, ErrLoginDenied
		case CodeExpiredToken, CodeInvalidGrant:
			return nil, ErrLoginExpired
		default:
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, ErrLoginExpired
		}
	}
}

// Whoami describes the logged-in account.
func (c *Client) Whoami(ctx context.Context) (*Whoami, error) {
	var out Whoami
	if err := c.call(ctx, http.MethodGet, "/auth/cli/whoami", nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// Logout ends this device's command-line login on the server.
func (c *Client) Logout(ctx context.Context) error {
	return c.call(ctx, http.MethodDelete, "/auth/cli/token", nil, nil, true)
}
