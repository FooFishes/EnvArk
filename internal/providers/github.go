package providers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/crypto/nacl/box"
)

// GitHub pushes to the Actions secrets of a repository, or of one deployment
// environment of the repository. The credential is a fine-grained personal
// access token with read and write access to the repository's secrets, and to
// environments when one is set; or, with Auth set to GitHubAuthApp, a token
// that the sync engine gets from the instance's GitHub App for each run.
type GitHub struct{}

// GitHubConfig is the non-secret setting of a GitHub target.
type GitHubConfig struct {
	// Repository is owner/name.
	Repository string `json:"repository"`
	// Environment, when set, is a GitHub deployment environment of the
	// repository; secrets go there instead of to the repository.
	Environment string `json:"environment,omitempty"`
	// APIURL is the REST endpoint of GitHub Enterprise Server; empty means github.com.
	APIURL string `json:"api_url,omitempty"`
	// Auth says what pushes: the stored access token, or the GitHub App.
	Auth string `json:"auth,omitempty" enum:"token,app" doc:"app pushes with the GitHub App of the instance and needs repository_id; token, the default, with the credential"`
	// RepositoryID is the connected repository at GitHub, which keeps its id
	// when it is renamed. Only with GitHubAuthApp.
	RepositoryID int64 `json:"repository_id,omitempty" doc:"With auth app: a repository from listGitHubRepositories; its name is filled in"`
}

// Ways a GitHub target authenticates.
const (
	GitHubAuthToken = "token"
	GitHubAuthApp   = "app"
)

const githubAPI = "https://api.github.com"

// GitHub allows 48 KB per secret, measured before encryption.
const githubMaxValue = 48 * 1024

var (
	githubRepo    = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)
	githubEnvName = regexp.MustCompile(`^[^\x00-\x1f'"` + "`" + `,;\\/]{1,255}$`)
	githubName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func (GitHub) Kind() string { return "github" }

func (GitHub) Validate(raw json.RawMessage) (json.RawMessage, map[string]string) {
	var c GitHubConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, map[string]string{"repository": "invalid"}
	}
	c.Repository = strings.TrimSpace(c.Repository)
	c.Environment = strings.TrimSpace(c.Environment)
	c.APIURL = strings.TrimRight(strings.TrimSpace(c.APIURL), "/")
	bad := map[string]string{}
	if !githubRepo.MatchString(c.Repository) {
		bad["repository"] = "invalid"
	}
	if c.Environment != "" && !githubEnvName.MatchString(c.Environment) {
		bad["environment"] = "invalid"
	}
	if c.APIURL != "" {
		if u, err := url.Parse(c.APIURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad["api_url"] = "invalid"
		}
	}
	switch c.Auth {
	case "", GitHubAuthToken:
		c.Auth, c.RepositoryID = "", 0
	case GitHubAuthApp:
		if c.RepositoryID <= 0 {
			bad["repository"] = "invalid"
		}
		// The app lives at github.com.
		if c.APIURL != "" {
			bad["api_url"] = "invalid"
		}
	default:
		bad["auth"] = "invalid"
	}
	if len(bad) > 0 {
		return nil, bad
	}
	out, _ := json.Marshal(c)
	return out, nil
}

// CheckName follows GitHub's rules for secret names. GitHub compares names
// without case and stores them in upper case.
func (GitHub) CheckName(name string) string {
	switch {
	case !githubName.MatchString(name):
		return "name_invalid"
	case strings.HasPrefix(strings.ToUpper(name), "GITHUB_"):
		return "name_reserved"
	}
	return ""
}

func (GitHub) CheckValue(v Value) string {
	if len(encodeText(v)) > githubMaxValue {
		return "value_too_large"
	}
	return ""
}

func (GitHub) Describe(raw json.RawMessage) string {
	var c GitHubConfig
	_ = json.Unmarshal(raw, &c)
	if c.Environment != "" {
		return c.Repository + " (" + c.Environment + ")"
	}
	return c.Repository
}

func (GitHub) Open(raw json.RawMessage, token string) (Pusher, error) {
	var c GitHubConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	base := c.APIURL
	if base == "" {
		base = githubAPI
	}
	p := base + "/repos/" + c.Repository + "/actions/secrets"
	if c.Environment != "" {
		p = base + "/repos/" + c.Repository + "/environments/" + url.PathEscape(c.Environment) + "/secrets"
	}
	return &githubPusher{secrets: p, token: token}, nil
}

// encodeText is how a value travels to a platform that only stores text:
// text as is, files in standard Base64.
func encodeText(v Value) []byte {
	if !v.File {
		return v.Data
	}
	out := make([]byte, base64.StdEncoding.EncodedLen(len(v.Data)))
	base64.StdEncoding.Encode(out, v.Data)
	return out
}

type githubPusher struct {
	secrets string
	token   string

	mu    sync.Mutex
	keyID string
	key   *[32]byte
}

func (g *githubPusher) do(ctx context.Context, method, u string, body any, out any) error {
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
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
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
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// publicKey fetches the key secrets are sealed to, once per pusher.
func (g *githubPusher) publicKey(ctx context.Context) (string, *[32]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.key != nil {
		return g.keyID, g.key, nil
	}
	var pk struct {
		KeyID string `json:"key_id"`
		Key   string `json:"key"`
	}
	if err := g.do(ctx, http.MethodGet, g.secrets+"/public-key", nil, &pk); err != nil {
		return "", nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(pk.Key)
	if err != nil || len(raw) != 32 {
		return "", nil, Fail(ReasonFailed, errors.New("GitHub returned an invalid public key"))
	}
	g.keyID, g.key = pk.KeyID, (*[32]byte)(raw)
	return g.keyID, g.key, nil
}

func (g *githubPusher) Put(ctx context.Context, v Value) error {
	id, key, err := g.publicKey(ctx)
	if err != nil {
		return err
	}
	sealed, err := box.SealAnonymous(nil, encodeText(v), key, rand.Reader)
	if err != nil {
		return err
	}
	body := map[string]string{"encrypted_value": base64.StdEncoding.EncodeToString(sealed), "key_id": id}
	return g.do(ctx, http.MethodPut, g.secrets+"/"+url.PathEscape(v.Name), body, nil)
}

func (g *githubPusher) Delete(ctx context.Context, name string) error {
	return g.do(ctx, http.MethodDelete, g.secrets+"/"+url.PathEscape(name), nil, nil)
}

// Test reads the public key: it needs the same access as writing secrets.
func (g *githubPusher) Test(ctx context.Context) error {
	if _, _, err := g.publicKey(ctx); err != nil {
		return fmt.Errorf("read the secrets public key: %w", err)
	}
	return nil
}
