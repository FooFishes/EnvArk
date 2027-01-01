package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/FooFishes/EnvArk/internal/providers"
)

// Endpoints are the addresses of GitHub; empty fields mean github.com.
// Tests point them at a fake.
type Endpoints struct {
	Web string
	API string
}

func (e Endpoints) web() string {
	if e.Web != "" {
		return e.Web
	}
	return "https://github.com"
}

func (e Endpoints) api() string {
	if e.API != "" {
		return e.API
	}
	return "https://api.github.com"
}

// call sends a request to GitHub and decodes the JSON answer into out.
// Failures carry a reason of the providers package.
func call(ctx context.Context, method, u, token string, body, out any) error {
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
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return send(req, out)
}

func send(req *http.Request, out any) error {
	resp, err := providers.HTTPClient.Do(req)
	if err != nil {
		return providers.Fail(providers.ReasonUnreachable, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return providers.Fail(providers.ReasonUnreachable, err)
	}
	if resp.StatusCode >= 300 {
		return providers.StatusError(resp.StatusCode, string(b))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return providers.Fail(providers.ReasonFailed, fmt.Errorf("unexpected answer from GitHub: %w", err))
	}
	return nil
}

// manifest describes the app GitHub creates.
type manifest struct {
	Name          string            `json:"name"`
	URL           string            `json:"url"`
	RedirectURL   string            `json:"redirect_url"`
	CallbackURLs  []string          `json:"callback_urls"`
	SetupURL      string            `json:"setup_url"`
	SetupOnUpdate bool              `json:"setup_on_update"`
	Public        bool              `json:"public"`
	Permissions   map[string]string `json:"default_permissions"`
	Events        []string          `json:"default_events"`
}

// newManifest asks for no more than pushing secrets takes. The app has no
// webhook: EnvArk may not be reachable from the internet.
func newManifest(publicURL string, public bool) manifest {
	name := "EnvArk"
	if u, err := url.Parse(publicURL); err == nil && u.Hostname() != "" {
		name += " " + u.Hostname()
	}
	// GitHub allows 34 characters. The administrator can change the name there.
	if len(name) > 34 {
		name = strings.TrimRight(name[:34], " .-")
	}
	return manifest{
		Name: name, URL: publicURL, RedirectURL: publicURL + RegisteredPath, CallbackURLs: []string{publicURL + AuthorizedPath},
		SetupURL: publicURL + InstalledPath, SetupOnUpdate: true, Public: public,
		Permissions: map[string]string{"metadata": "read", "secrets": "write", "environments": "write"}, Events: []string{},
	}
}

// converted is what GitHub answers once, after the app was created.
type converted struct {
	ID    int64  `json:"id"`
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	Owner struct {
		Login string `json:"login"`
	} `json:"owner"`
	HTMLURL      string `json:"html_url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	PEM          string `json:"pem"`
}

func (e Endpoints) convert(ctx context.Context, code string) (converted, error) {
	var out converted
	if err := call(ctx, http.MethodPost, e.api()+"/app-manifests/"+url.PathEscape(code)+"/conversions", "", nil, &out); err != nil {
		return out, err
	}
	if out.ID == 0 || out.Slug == "" || out.ClientID == "" || out.ClientSecret == "" {
		return out, providers.Fail(providers.ReasonFailed, errors.New("GitHub left out details of the app"))
	}
	if _, err := parseKey(out.PEM); err != nil {
		return out, providers.Fail(providers.ReasonFailed, err)
	}
	return out, nil
}

func parseKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("the private key of the GitHub App is not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("the private key of the GitHub App cannot be read")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the private key of the GitHub App is not an RSA key")
	}
	return rk, nil
}

// appJWT proves to GitHub that the caller holds the app's private key. GitHub
// accepts at most 10 minutes; the start lies back in case clocks differ.
func appJWT(key *rsa.PrivateKey, appID int64, now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{
		"iss": strconv.FormatInt(appID, 10), "iat": now.Add(-time.Minute).Unix(), "exp": now.Add(8 * time.Minute).Unix(),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	text := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return text + "." + enc.EncodeToString(sig), nil
}

// installationToken returns a token of one hour that reaches one repository
// with one permission.
func (e Endpoints) installationToken(ctx context.Context, jwt string, installation, repository int64, permission string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	err := call(ctx, http.MethodPost, fmt.Sprintf("%s/app/installations/%d/access_tokens", e.api(), installation), jwt, map[string]any{
		"repository_ids": []int64{repository}, "permissions": map[string]string{permission: "write"},
	}, &out)
	switch providers.ReasonOf(err) {
	case providers.ReasonNotFound, providers.ReasonRejected:
		// Uninstalled, or the repository was taken out of the installation.
		return "", providers.Fail(providers.ReasonDenied, errors.New(providers.DetailOf(err)))
	}
	if err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", providers.Fail(providers.ReasonFailed, errors.New("GitHub answered without a token"))
	}
	return out.Token, nil
}

// exchange turns the code of a user's authorization into their token.
func (e Endpoints) exchange(ctx context.Context, clientID, secret, code, verifier, redirect string) (string, error) {
	form := url.Values{"client_id": {clientID}, "client_secret": {secret}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.web()+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var out struct {
		Token string `json:"access_token"`
		Error string `json:"error"`
	}
	if err := send(req, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		// GitHub reports a wrong or used code with status 200.
		return "", providers.Fail(providers.ReasonDenied, fmt.Errorf("GitHub refused the authorization: %s", out.Error))
	}
	return out.Token, nil
}

// revoke ends a user's token that is no longer needed.
func (e Endpoints) revoke(ctx context.Context, clientID, secret, token string) error {
	b, err := json.Marshal(map[string]string{"access_token": token})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, e.api()+"/applications/"+url.PathEscape(clientID)+"/token", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.SetBasicAuth(clientID, secret)
	req.Header.Set("Accept", "application/vnd.github+json")
	return send(req, nil)
}

// pages of 100 that are read at most.
const maxPages = 50

// administered lists the repositories the app reaches and the user
// administers. Less than that would let someone who may only read a
// repository replace its secrets through EnvArk.
func (e Endpoints) administered(ctx context.Context, token string) ([]choice, error) {
	var installs []int64
	for page := 1; page <= maxPages; page++ {
		var out struct {
			Installations []struct {
				ID        int64   `json:"id"`
				Suspended *string `json:"suspended_at"`
			} `json:"installations"`
		}
		if err := call(ctx, http.MethodGet, fmt.Sprintf("%s/user/installations?per_page=100&page=%d", e.api(), page), token, nil, &out); err != nil {
			return nil, err
		}
		for _, i := range out.Installations {
			if i.Suspended == nil {
				installs = append(installs, i.ID)
			}
		}
		if len(out.Installations) < 100 {
			break
		}
	}
	repos := []choice{}
	for _, id := range installs {
		for page := 1; page <= maxPages; page++ {
			var out struct {
				Repositories []struct {
					ID          int64  `json:"id"`
					FullName    string `json:"full_name"`
					Private     bool   `json:"private"`
					Archived    bool   `json:"archived"`
					Permissions struct {
						Admin bool `json:"admin"`
					} `json:"permissions"`
				} `json:"repositories"`
			}
			if err := call(ctx, http.MethodGet, fmt.Sprintf("%s/user/installations/%d/repositories?per_page=100&page=%d", e.api(), id, page), token, nil, &out); err != nil {
				return nil, err
			}
			for _, r := range out.Repositories {
				if r.Permissions.Admin && !r.Archived {
					repos = append(repos, choice{ID: r.ID, Installation: id, FullName: r.FullName, Private: r.Private})
				}
			}
			if len(out.Repositories) < 100 {
				break
			}
		}
	}
	return repos, nil
}
