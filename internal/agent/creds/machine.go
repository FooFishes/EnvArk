package creds

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/FooFishes/EnvArk/internal/agent/api"
)

// Variables of machine mode. Every variable EnvArk reads starts with ENVARK_.
const (
	EnvServer       = "ENVARK_SERVER"
	EnvToken        = "ENVARK_TOKEN"
	EnvClientID     = "ENVARK_CLIENT_ID"
	EnvClientSecret = "ENVARK_CLIENT_SECRET"
	EnvOIDCAudience = "ENVARK_OIDC_AUDIENCE"
	EnvOIDCRule     = "ENVARK_OIDC_RULE"
	// The OIDC token of a pipeline other than GitHub Actions, for example
	// Jenkins: the token itself, or a file holding it that is read again at
	// each login, so the pipeline may replace it.
	EnvOIDCToken     = "ENVARK_OIDC_TOKEN"
	EnvOIDCTokenFile = "ENVARK_OIDC_TOKEN_FILE"
	EnvOrg           = "ENVARK_ORG"

	// Set by GitHub Actions when the job has `permissions: id-token: write`.
	envGitHubRequestURL   = "ACTIONS_ID_TOKEN_REQUEST_URL"
	envGitHubRequestToken = "ACTIONS_ID_TOKEN_REQUEST_TOKEN"

	// DefaultAudience is the audience the server's trust rules expect by default.
	DefaultAudience = "envark"
)

// Secret variables that must not reach the programs envark starts.
var SecretVariables = []string{EnvToken, EnvClientSecret, EnvOIDCToken}

// Kind names where credentials came from, for `envark status`.
type Kind string

const (
	KindToken   Kind = "ENVARK_TOKEN"
	KindAppRole Kind = "AppRole"
	KindGitHub  Kind = "GitHub Actions OIDC"
	KindOIDC    Kind = "OIDC"
	KindLogin   Kind = "login"
)

// String names the kind for the terminal.
func (k Kind) String() string { return k.In(i18n.Current()) }

// In names the kind in the language l.
func (k Kind) In(l i18n.Lang) string {
	if k == KindLogin {
		return i18n.In(l, "command-line login", "命令行登录")
	}
	return string(k)
}

// errNoOrg: an OIDC login names its organization.
func errNoOrg(token i18n.Text) error {
	return i18n.Errorf("%s need an organization: use --org, set %s, or commit .envark.yaml",
		"使用 %s 需要组织：用 --org 指定，或设置 %s，或提交 .envark.yaml", token, EnvOrg)
}

// Machine picks machine-mode credentials from the environment, in this
// order: ENVARK_TOKEN, then ENVARK_CLIENT_ID with ENVARK_CLIENT_SECRET,
// then ENVARK_OIDC_TOKEN or ENVARK_OIDC_TOKEN_FILE, then the GitHub Actions
// OIDC request variables. ok is false when none is set, and the caller
// falls back to the keychain login. An OIDC login signs in to org, or to
// ENVARK_ORG when org is empty.
func Machine(getenv func(string) string, client *api.Client, org string) (src api.TokenSource, kind Kind, ok bool, err error) {
	if t := getenv(EnvToken); t != "" {
		return api.StaticToken(t), KindToken, true, nil
	}
	id, secret := getenv(EnvClientID), getenv(EnvClientSecret)
	if id != "" || secret != "" {
		if id == "" || secret == "" {
			return nil, "", false, i18n.Errorf("%s and %s must be set together", "%s 与 %s 要同时设置", EnvClientID, EnvClientSecret)
		}
		return &expiring{login: func(ctx context.Context) (*api.MachineToken, error) {
			return client.LoginAppRole(ctx, id, secret)
		}}, KindAppRole, true, nil
	}
	// The organization given by the caller (--org, then .envark.yaml) comes
	// before ENVARK_ORG, the order every envark command uses.
	if org == "" {
		org = getenv(EnvOrg)
	}
	rule := getenv(EnvOIDCRule)
	jwt, jwtFile := getenv(EnvOIDCToken), getenv(EnvOIDCTokenFile)
	if jwt != "" || jwtFile != "" {
		if jwt != "" && jwtFile != "" {
			return nil, "", false, i18n.Errorf("set only one of %s and %s", "%s 与 %s 只能设置一个", EnvOIDCToken, EnvOIDCTokenFile)
		}
		if org == "" {
			return nil, "", false, errNoOrg(i18n.Textf("OIDC tokens", "OIDC 令牌"))
		}
		return &expiring{login: func(ctx context.Context) (*api.MachineToken, error) {
			t := jwt
			if jwtFile != "" {
				data, err := os.ReadFile(jwtFile)
				if err != nil {
					return nil, i18n.Errorf("reading %s failed: %w", "读取 %s 失败：%w", EnvOIDCTokenFile, err)
				}
				t = strings.TrimSpace(string(data))
			}
			return client.LoginOIDC(ctx, org, t, rule)
		}}, KindOIDC, true, nil
	}
	reqURL, reqToken := getenv(envGitHubRequestURL), getenv(envGitHubRequestToken)
	if reqURL != "" && reqToken != "" {
		if org == "" {
			return nil, "", false, errNoOrg(i18n.Textf("GitHub Actions OIDC tokens", "GitHub Actions 的 OIDC 令牌"))
		}
		audience := getenv(EnvOIDCAudience)
		if audience == "" {
			audience = DefaultAudience
		}
		hc := client.HTTP
		if hc == nil {
			hc = http.DefaultClient
		}
		return &expiring{login: func(ctx context.Context) (*api.MachineToken, error) {
			jwt, err := api.GitHubOIDCToken(ctx, hc, reqURL, reqToken, audience)
			if err != nil {
				return nil, err
			}
			return client.LoginOIDC(ctx, org, jwt, rule)
		}}, KindGitHub, true, nil
	}
	return nil, "", false, nil
}

// expiring caches a machine access token and logs in again shortly before
// it expires or after the server refused it.
type expiring struct {
	login func(context.Context) (*api.MachineToken, error)

	mu  sync.Mutex
	tok *api.MachineToken
}

// renewBefore is how long before expiry a token is replaced.
const renewBefore = time.Minute

func (e *expiring) Token(ctx context.Context) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tok == nil || time.Until(e.tok.ExpiresAt) < renewBefore {
		tok, err := e.login(ctx)
		if err != nil {
			return "", err
		}
		e.tok = tok
	}
	return e.tok.AccessToken, nil
}

func (e *expiring) Forget() {
	e.mu.Lock()
	e.tok = nil
	e.mu.Unlock()
}
