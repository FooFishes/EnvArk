// Package envark reads secrets from an EnvArk server.
//
// A program signs in as a machine identity, with AppRole credentials or with
// an OIDC token from its CI platform, then reads every value of an
// environment or folder, or one value by key:
//
//	c, err := envark.New("https://envark.example.com", envark.AppRole(clientID, secret))
//	if err != nil { ... }
//	defer c.Close(context.Background())
//	ref := envark.Ref{Project: "payment-api", Environment: "prod"}
//	url, err := c.Get(ctx, ref, "DATABASE_URL")
//
// The client renews its access token before it expires and signs in again
// when the token can no longer be renewed. Every value read is recorded in
// the organization's audit log, as reads in the Web console are.
//
// The package follows the server's REST API (api/openapi.json in the EnvArk
// repository) and is released with the server under the same version.
// Programs in other languages call the REST API directly.
package envark

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// modulePath is this module, for the version in the User-Agent.
const modulePath = "github.com/FooFishes/EnvArk/sdk/go"

// Client reads secrets as one machine identity. It is safe for concurrent use.
type Client struct {
	server string
	http   *http.Client
	agent  string
	creds  Credentials

	mu  sync.Mutex
	tok *token
}

// Option changes how New builds a client.
type Option func(*Client)

// WithHTTPClient sends requests through hc, for proxies, timeouts or custom TLS.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.http = hc } }

// WithUserAgent puts the program's name in front of the client's User-Agent.
func WithUserAgent(name string) Option { return func(c *Client) { c.agent = name + " " + c.agent } }

// New returns a client of the server at base, e.g. https://envark.example.com.
// It signs in on the first request.
func New(base string, creds Credentials, opts ...Option) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("envark: server %q is not an http or https address", base)
	}
	if creds == nil {
		return nil, errors.New("envark: credentials are required")
	}
	c := &Client{server: u.String(), http: &http.Client{Timeout: time.Minute}, agent: "envark-go/" + version(), creds: creds}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, m := range bi.Deps {
			if m.Path == modulePath {
				return m.Version
			}
		}
	}
	return "devel"
}

// Ref names an environment, or a folder of it.
type Ref struct {
	// Org is the organization slug; empty for the organization of the
	// machine identity.
	Org         string
	Project     string
	Environment string
	// Folder limits the read to a folder and its subfolders, e.g. /payments;
	// empty for the whole environment.
	Folder string
}

// Value types.
const (
	TypeText      = "text"
	TypeMultiline = "multiline"
	TypeFile      = "file"
)

// Value is the value of one key.
type Value struct {
	Folder  string
	Key     string
	Version int
	// Type is TypeText, TypeMultiline or TypeFile.
	Type string
	// Text is the value of a text or multiline key.
	Text string
	// File and FileName are the content and name of a file value.
	File     []byte
	FileName string
	// Ref is set when the value was read through a reference to another key.
	Ref string
}

// Unreadable is a key the identity can list but whose value did not come back.
type Unreadable struct {
	Folder string
	Key    string
	// Reason is "forbidden" without the read permission, otherwise the
	// problem with a reference, e.g. "ref_invalid".
	Reason string
}

// Values are the values of an environment or folder.
type Values struct {
	Project     string
	Environment string
	Folder      string
	Values      []Value
	Unreadable  []Unreadable
}

// Lookup returns the value of key. A key in several folders resolves to the
// shallowest folder, as envark run does.
func (vs *Values) Lookup(key string) (Value, bool) {
	var best Value
	found := false
	for _, v := range vs.Values {
		if v.Key == key && (!found || depth(v.Folder) < depth(best.Folder)) {
			best, found = v, true
		}
	}
	return best, found
}

// Map returns the text values by key, resolved as Lookup does; file values
// are left out.
func (vs *Values) Map() map[string]string {
	out := map[string]string{}
	for _, v := range vs.Values {
		if v.Type == TypeFile {
			continue
		}
		if best, _ := vs.Lookup(v.Key); best.Folder == v.Folder {
			out[v.Key] = v.Text
		}
	}
	return out
}

// depth is the number of segments of a folder path, 0 for the root.
func depth(folder string) int {
	f := strings.Trim(folder, "/")
	if f == "" {
		return 0
	}
	return strings.Count(f, "/") + 1
}

// ErrNotFound means the key is not in the environment or folder, or the
// identity cannot see it.
var ErrNotFound = errors.New("envark: key not found")

// Values reads every value the identity may read in an environment or folder.
func (c *Client) Values(ctx context.Context, ref Ref) (*Values, error) {
	return c.read(ctx, ref, nil)
}

// Value reads one key of an environment or folder.
func (c *Client) Value(ctx context.Context, ref Ref, key string) (Value, error) {
	vs, err := c.read(ctx, ref, []string{key})
	if err != nil {
		return Value{}, err
	}
	if v, ok := vs.Lookup(key); ok {
		return v, nil
	}
	for _, u := range vs.Unreadable {
		if u.Key == key {
			return Value{}, &Error{Status: http.StatusForbidden, Code: u.Reason, Title: "the value of " + key + " cannot be read"}
		}
	}
	return Value{}, ErrNotFound
}

// Get reads the text of one key; Value reads a file value.
func (c *Client) Get(ctx context.Context, ref Ref, key string) (string, error) {
	v, err := c.Value(ctx, ref, key)
	if err != nil {
		return "", err
	}
	if v.Type == TypeFile {
		return "", fmt.Errorf("envark: %s is a file value: use Value", key)
	}
	return v.Text, nil
}

func (c *Client) read(ctx context.Context, ref Ref, keys []string) (*Values, error) {
	if ref.Project == "" || ref.Environment == "" {
		return nil, errors.New("envark: Ref needs Project and Environment")
	}
	org := ref.Org
	if org == "" {
		t, err := c.token(ctx)
		if err != nil {
			return nil, err
		}
		org = t.org
	}
	in := struct {
		Folder string   `json:"folder,omitempty"`
		Keys   []string `json:"keys,omitempty"`
	}{Keys: keys}
	if ref.Folder != "" && ref.Folder != "/" {
		in.Folder = ref.Folder
	}
	var out struct {
		Project     string `json:"project"`
		Environment string `json:"environment"`
		Folder      string `json:"folder"`
		Values      []struct {
			Folder    string  `json:"folder"`
			Key       string  `json:"key"`
			Version   int     `json:"version"`
			ValueType string  `json:"value_type"`
			Value     *string `json:"value"`
			File      []byte  `json:"file"`
			FileName  *string `json:"file_name"`
			RefLabel  *string `json:"ref_label"`
		} `json:"values"`
		Unreadable []struct {
			Folder string `json:"folder"`
			Key    string `json:"key"`
			Reason string `json:"reason"`
		} `json:"unreadable"`
	}
	path := "/orgs/" + url.PathEscape(org) + "/projects/" + url.PathEscape(ref.Project) +
		"/environments/" + url.PathEscape(ref.Environment) + "/values"
	if err := c.call(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	vs := &Values{Project: out.Project, Environment: out.Environment, Folder: out.Folder}
	for _, v := range out.Values {
		x := Value{Folder: v.Folder, Key: v.Key, Version: v.Version, Type: v.ValueType, File: v.File}
		if v.Value != nil {
			x.Text = *v.Value
		}
		if v.FileName != nil {
			x.FileName = *v.FileName
		}
		if v.RefLabel != nil {
			x.Ref = *v.RefLabel
		}
		vs.Values = append(vs.Values, x)
	}
	for _, u := range out.Unreadable {
		vs.Unreadable = append(vs.Unreadable, Unreadable(u))
	}
	return vs, nil
}

// Close revokes the access token. The client signs in again if used after.
func (c *Client) Close(ctx context.Context) error {
	c.mu.Lock()
	t := c.tok
	c.tok = nil
	c.mu.Unlock()
	if t == nil {
		return nil
	}
	return c.send(ctx, http.MethodDelete, "/auth/machine/token", t.access, nil, nil)
}

// Error is a problem the server reported.
type Error struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

func (e *Error) Error() string {
	msg := e.Detail
	if msg == "" {
		msg = e.Title
	}
	return fmt.Sprintf("envark: %s (%d %s)", msg, e.Status, e.Code)
}

// call sends a request with the access token, signing in again once when the
// server no longer accepts it.
func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	for attempt := 0; ; attempt++ {
		t, err := c.token(ctx)
		if err != nil {
			return err
		}
		err = c.send(ctx, method, path, t.access, in, out)
		var e *Error
		if attempt == 0 && errors.As(err, &e) && e.Status == http.StatusUnauthorized {
			c.drop(t)
			continue
		}
		return err
	}
}

func (c *Client) send(ctx context.Context, method, path, bearer string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.server+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.agent)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		e := &Error{Status: res.StatusCode}
		if json.Unmarshal(data, e) != nil || e.Code == "" {
			e.Title = strings.TrimSpace(string(data))
		}
		e.Status = res.StatusCode
		return e
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}
