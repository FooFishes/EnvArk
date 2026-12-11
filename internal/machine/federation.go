package machine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// GitHubIssuer issues the OIDC tokens of GitHub Actions workflows.
const GitHubIssuer = "https://token.actions.githubusercontent.com"

// DefaultAudience is the audience a pipeline requests its OIDC token for
// unless a trust rule says otherwise.
const DefaultAudience = "envark"

var (
	errTokenInvalid      = errors.New("oidc token invalid")
	errIssuerUnreachable = errors.New("oidc issuer unreachable")
)

// Federation verifies OIDC tokens issued to CI pipelines: the signature
// against the issuer's published keys (JWKS), the issuer and the expiry.
// Issuers are discovered once and cached; their key sets refresh themselves
// when a token names a key they have not seen.
type Federation struct {
	// Client fetches discovery documents and key sets.
	Client *http.Client
	// TTL is how long a discovered issuer is kept before discovery runs again.
	TTL time.Duration
	// Now is the clock for token expiry; nil means time.Now.
	Now func() time.Time

	mu    sync.Mutex
	cache map[string]cachedIssuer
}

type cachedIssuer struct {
	verifier *oidc.IDTokenVerifier
	at       time.Time
}

// NewFederation returns a verifier with sensible network limits.
func NewFederation() *Federation {
	return &Federation{Client: &http.Client{Timeout: 10 * time.Second}, TTL: time.Hour}
}

func (f *Federation) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *Federation) verifier(issuer string) (*oidc.IDTokenVerifier, error) {
	f.mu.Lock()
	c, ok := f.cache[issuer]
	f.mu.Unlock()
	if ok && f.now().Sub(c.at) < f.TTL {
		return c.verifier, nil
	}
	// The key set keeps this context for its own requests; only the client matters.
	base := oidc.ClientContext(context.Background(), f.Client)
	discover, cancel := context.WithTimeout(base, 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(discover, issuer)
	if err != nil {
		return nil, err
	}
	v := p.VerifierContext(base, &oidc.Config{
		// Audiences differ per trust rule and are matched afterwards.
		SkipClientIDCheck: true,
		Now:               f.now,
	})
	f.mu.Lock()
	if f.cache == nil {
		f.cache = map[string]cachedIssuer{}
	}
	f.cache[issuer] = cachedIssuer{verifier: v, at: f.now()}
	f.mu.Unlock()
	return v, nil
}

// ciClaims are the claims of a pipeline's token that trust rules check.
type ciClaims struct {
	Issuer     string
	Audience   []string
	Subject    string
	Repository string
	Ref        string
	// Branch is empty when the token is not for a branch, e.g. for a tag or a pull request.
	Branch      string
	Environment string
}

// Verify checks a token of issuer and returns its claims. Errors wrap
// errTokenInvalid or errIssuerUnreachable.
func (f *Federation) Verify(ctx context.Context, issuer, raw string) (ciClaims, error) {
	v, err := f.verifier(issuer)
	if err != nil {
		return ciClaims{}, fmt.Errorf("%w: %v", errIssuerUnreachable, err)
	}
	tok, err := v.Verify(ctx, raw)
	if err != nil {
		return ciClaims{}, fmt.Errorf("%w: %v", errTokenInvalid, err)
	}
	var c struct {
		Repository  string `json:"repository"`
		ProjectPath string `json:"project_path"`
		Ref         string `json:"ref"`
		RefType     string `json:"ref_type"`
		Environment string `json:"environment"`
	}
	if err := tok.Claims(&c); err != nil {
		return ciClaims{}, fmt.Errorf("%w: %v", errTokenInvalid, err)
	}
	out := ciClaims{
		Issuer: tok.Issuer, Audience: tok.Audience, Subject: tok.Subject,
		// GitHub, Gitea and Forgejo name the repository "repository"; GitLab says "project_path".
		Repository: cmpOr(c.Repository, c.ProjectPath), Ref: c.Ref, Environment: c.Environment,
	}
	out.Branch = branchOf(c.Ref, c.RefType)
	return out, nil
}

// branchOf reads the branch from a ref claim: refs/heads/main on GitHub,
// main with ref_type branch on GitLab.
func branchOf(ref, refType string) string {
	if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return b
	}
	if refType == "branch" && !strings.HasPrefix(ref, "refs/") {
		return ref
	}
	return ""
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// unverifiedIssuer reads the iss claim of a JWT without checking anything, to
// find the trust rules that may accept it. Nothing is fetched for issuers no
// rule names.
func unverifiedIssuer(raw string) (string, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return "", errTokenInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errTokenInvalid
	}
	var c struct {
		Issuer string `json:"iss"`
	}
	if json.Unmarshal(payload, &c) != nil || c.Issuer == "" {
		return "", errTokenInvalid
	}
	return c.Issuer, nil
}

// normalizeIssuer accepts an https URL without query or fragment and drops a
// trailing slash. ok is false for anything else.
func normalizeIssuer(s string) (string, bool) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	return s, len(s) <= 255
}

// trustRule is what a token is checked against.
type trustRule struct {
	ID          uuid.UUID
	Name        string
	Issuer      string
	Audience    string
	Repository  string
	Branches    []string
	Environment string
}

func ruleOf(m gen.MachineIdentity) trustRule {
	r := trustRule{ID: m.ID, Name: m.Name, Branches: m.Branches, Environment: m.Environment}
	if m.Issuer != nil {
		r.Issuer = *m.Issuer
	}
	if m.Audience != nil {
		r.Audience = *m.Audience
	}
	if m.Repository != nil {
		r.Repository = *m.Repository
	}
	return r
}

// matches reports whether the token satisfies every condition of the rule.
// Repository and environment names compare without case, as GitHub treats them.
func (r trustRule) matches(c ciClaims) bool {
	if strings.TrimSuffix(r.Issuer, "/") != strings.TrimSuffix(c.Issuer, "/") {
		return false
	}
	if !slices.Contains(c.Audience, r.Audience) {
		return false
	}
	if r.Repository == "" || !strings.EqualFold(r.Repository, c.Repository) {
		return false
	}
	if len(r.Branches) > 0 && !slices.ContainsFunc(r.Branches, func(p string) bool { return branchMatches(p, c.Branch) }) {
		return false
	}
	if r.Environment != "" && !strings.EqualFold(r.Environment, c.Environment) {
		return false
	}
	return true
}

// branchMatches compares a branch with a pattern; a trailing * matches every
// branch with the same prefix.
func branchMatches(pattern, branch string) bool {
	if branch == "" {
		return false
	}
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(branch, prefix)
	}
	return pattern == branch
}

var (
	errNoRuleMatches  = errors.New("no trust rule matches the token")
	errAmbiguousRules = errors.New("several trust rules match the token")
)

// matchRules picks the one rule the token satisfies.
func matchRules(rules []trustRule, c ciClaims) (trustRule, error) {
	var found []trustRule
	for _, r := range rules {
		if r.matches(c) {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return trustRule{}, errNoRuleMatches
	case 1:
		return found[0], nil
	default:
		return trustRule{}, errAmbiguousRules
	}
}

// validBranchPattern accepts a branch name, optionally ending in *.
func validBranchPattern(p string) bool {
	if p == "" || len(p) > 255 || strings.ContainsAny(p, " \t\r\n~^:?[\\") {
		return false
	}
	// Only a trailing * is a wildcard.
	return !strings.Contains(strings.TrimSuffix(p, "*"), "*")
}

// validRepository accepts owner/repo, and group/subgroup/project for GitLab.
func validRepository(r string) bool {
	if len(r) > 255 {
		return false
	}
	parts := strings.Split(r, "/")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return false
		}
		for _, c := range p {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
				return false
			}
		}
	}
	return true
}
