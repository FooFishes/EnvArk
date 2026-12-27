// Package api is the HTTP client envark and envarkd use to talk to the
// EnvArk server: device login, values, machine logins and the change stream.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Version is reported in the User-Agent; set by the commands.
var Version = "dev"

// TokenSource hands out the bearer token for a request. Forget drops a
// cached token after the server refused it, so the next call gets a fresh one.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	Forget()
}

// StaticToken is a token that never changes, e.g. ENVARK_TOKEN.
type StaticToken string

func (t StaticToken) Token(context.Context) (string, error) { return string(t), nil }
func (StaticToken) Forget()                                 {}

// Client calls one server.
type Client struct {
	// Server is the address of the server, e.g. https://envark.example.com;
	// the API is under /api/v1.
	Server string
	// Auth signs requests; nil for the endpoints that need no login.
	Auth TokenSource
	HTTP *http.Client
}

// New returns a client with sensible timeouts.
func New(server string, auth TokenSource) *Client {
	return &Client{
		Server: strings.TrimRight(server, "/"),
		Auth:   auth,
		HTTP:   &http.Client{Timeout: 30 * time.Second},
	}
}

// Error is a problem response of the server.
type Error struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	// Errors names the fields a validation failure is about.
	Errors []FieldError `json:"errors,omitempty"`
}

// FieldError is one field of a validation failure.
type FieldError struct {
	Location string `json:"location"`
	Code     string `json:"code"`
}

func (e *Error) Error() string {
	msg := e.Detail
	if msg == "" {
		msg = e.Title
	}
	if e.Code != "" {
		return fmt.Sprintf("%s (%d %s)", msg, e.Status, e.Code)
	}
	return fmt.Sprintf("%s (%d)", msg, e.Status)
}

// Code returns the problem code of err, or "".
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Codes returns the problem code of err followed by the codes of its
// field errors, so a caller can match either.
func Codes(err error) []string {
	var e *Error
	if !errors.As(err, &e) {
		return nil
	}
	out := []string{e.Code}
	for _, f := range e.Errors {
		out = append(out, f.Code)
	}
	return out
}

// Status returns the HTTP status of err, or 0.
func Status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// URL resolves a path, absolute or relative to the server, such as the
// verification address of a device login.
func (c *Client) URL(p string) string {
	if u, err := url.Parse(p); err == nil && u.IsAbs() {
		return p
	}
	return c.Server + "/" + strings.TrimLeft(p, "/")
}

func (c *Client) userAgent() string {
	return fmt.Sprintf("envark/%s (%s/%s)", Version, runtime.GOOS, runtime.GOARCH)
}

// newRequest builds a request to /api/v1 + path, signed when auth is set.
func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader, auth bool) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Server+"/api/v1"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		if c.Auth == nil {
			return nil, i18n.NewError("not logged in", "没有登录")
		}
		tok, err := c.Auth.Token(ctx)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return req, nil
}

// call sends a JSON request and decodes a JSON answer into out (when non-nil).
func (c *Client) call(ctx context.Context, method, path string, in, out any, auth bool) error {
	for attempt := 0; ; attempt++ {
		var body io.Reader
		if in != nil {
			data, err := json.Marshal(in)
			if err != nil {
				return err
			}
			body = bytes.NewReader(data)
		}
		req, err := c.newRequest(ctx, method, path, body, auth)
		if err != nil {
			return err
		}
		res, err := c.HTTP.Do(req)
		if err != nil {
			return err
		}
		err = decode(res, out)
		// A refused token may have expired since it was cached: get a fresh one once.
		if auth && attempt == 0 && Status(err) == http.StatusUnauthorized {
			c.Auth.Forget()
			continue
		}
		return err
	}
}

// decode reads a response: JSON into out on success, a problem otherwise.
func decode(res *http.Response, out any) error {
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		p := &Error{Status: res.StatusCode}
		if json.Unmarshal(data, p) != nil || p.Title == "" {
			p.Title = http.StatusText(res.StatusCode)
		}
		p.Status = res.StatusCode
		return p
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func esc(s string) string { return url.PathEscape(s) }
