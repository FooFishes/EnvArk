// Package githubapp lets sync targets push to GitHub without an access token
// of a member. An instance administrator creates a GitHub App that belongs to
// this instance; members install it and connect repositories they administer;
// each run of a target then gets a token of one hour for its repository.
package githubapp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Pages of the Web console that GitHub sends the browser back to, below the
// public address.
const (
	RegisteredPath = "/github/registered"
	AuthorizedPath = "/github/authorized"
	InstalledPath  = "/github/installed"
)

// Error codes.
const (
	CodePublicURLMissing = "public_url_missing"
	CodeAppExists        = "github_app_exists"
	CodeAppMissing       = "github_app_missing"
	CodeAppInUse         = "github_app_in_use"
	CodeState            = "github_state_invalid"
	CodeInvalidAccount   = "invalid_github_account"
	CodeRepositoryInUse  = "github_repository_in_use"
	CodeNotConnected     = "github_repository_not_connected"
)

// settingsItem guards connecting repositories, as it does sync targets.
const settingsItem = "sync.targets"

const (
	// GitHub keeps the code of a new app for an hour.
	registrationTTL = time.Hour
	authorizeTTL    = 15 * time.Minute
	// choiceTTL is how long a member may take to pick repositories.
	choiceTTL = 15 * time.Minute
)

// Service implements the endpoints and hands out tokens to the sync engine.
type Service struct {
	DB     *db.DB
	Keys   *seal.Keyring
	Redis  *redis.Client
	Access *policy.Loader
	Log    *slog.Logger
	// PublicURL is the external address of the Web console. Without it
	// GitHub cannot send the browser back, and no app can be created.
	PublicURL string
	Endpoints Endpoints
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(tag string, op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{tag}
		return op
	}
	const inst = "/instance/github-app"
	huma.Register(api.V1, reg("instance", huma.Operation{OperationID: "getGitHubApp", Method: http.MethodGet, Path: inst, Summary: "The GitHub App that sync targets may push with"}), s.get)
	huma.Register(api.V1, reg("instance", huma.Operation{OperationID: "startGitHubAppRegistration", Method: http.MethodPost, Path: inst + "/registration", Summary: "Prepare creating the GitHub App",
		Description: "The browser posts the manifest to the returned address, where the administrator creates the app."}), s.start)
	huma.Register(api.V1, reg("instance", huma.Operation{OperationID: "finishGitHubAppRegistration", Method: http.MethodPost, Path: inst, Summary: "Store the GitHub App that GitHub just created", DefaultStatus: http.StatusCreated}), s.finish)
	huma.Register(api.V1, reg("instance", huma.Operation{OperationID: "deleteGitHubApp", Method: http.MethodDelete, Path: inst, Summary: "Forget the GitHub App and every connected repository",
		Description: "Refused with github_app_in_use while sync targets push with it. The app itself stays at GitHub until its owner deletes it there.", DefaultStatus: http.StatusNoContent}), s.remove)

	const org = "/orgs/{org}/sync/github"
	huma.Register(api.V1, reg("sync", huma.Operation{OperationID: "listGitHubRepositories", Method: http.MethodGet, Path: org, Summary: "Repositories connected through the GitHub App"}), s.list)
	huma.Register(api.V1, reg("sync", huma.Operation{OperationID: "startGitHubAuthorization", Method: http.MethodPost, Path: org + "/authorization", Summary: "Start proving at GitHub which repositories the caller administers"}), s.authorize)
	huma.Register(api.V1, reg("sync", huma.Operation{OperationID: "connectGitHubRepositories", Method: http.MethodPost, Path: org + "/repositories", Summary: "Connect repositories chosen from a finished authorization", DefaultStatus: http.StatusNoContent}), s.connect)
	huma.Register(api.V1, reg("sync", huma.Operation{OperationID: "disconnectGitHubRepository", Method: http.MethodDelete, Path: org + "/repositories/{repository}", Summary: "Disconnect a repository",
		Description: "Refused with github_repository_in_use while sync targets push to it through the app.", DefaultStatus: http.StatusNoContent}), s.disconnect)
	huma.Register(api.V1, reg("sync", huma.Operation{OperationID: "finishGitHubAuthorization", Method: http.MethodPost, Path: "/sync/github/authorization", Summary: "List the repositories the caller may connect after authorizing at GitHub"}), s.authorized)
}

func requireAdmin(ctx context.Context) (*auth.Principal, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	if !p.IsInstanceAdmin {
		return nil, apierr.Forbidden()
	}
	return p, nil
}

func (s *Service) access(ctx context.Context, org string, want policy.Level) (*policy.Access, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	return acc, acc.Require(settingsItem, want)
}

// credentials of the app, as they are sealed.
type credentials struct {
	PrivateKey   string `json:"private_key"`
	ClientSecret string `json:"client_secret"`
}

var (
	credentialsAAD = []byte("envark/github-app/v1")
	dataKeyAAD     = []byte("envark/github-app-data-key/v1")
)

func (s *Service) systemKey(ctx context.Context) (crypto.Key, error) {
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return crypto.Key{}, err
	}
	return s.Keys.UnwrapSystemKey(inst.SystemKey)
}

func (s *Service) seal(ctx context.Context, c credentials) (sealed, wrapped []byte, err error) {
	sys, err := s.systemKey(ctx)
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil, nil, err
	}
	dk := crypto.NewKey()
	return crypto.Seal(dk, b, credentialsAAD), crypto.Wrap(sys, dk, dataKeyAAD), nil
}

func (s *Service) open(ctx context.Context, app gen.GithubApp) (credentials, error) {
	var c credentials
	sys, err := s.systemKey(ctx)
	if err != nil {
		return c, err
	}
	dk, err := crypto.Unwrap(sys, app.CredentialsKey, dataKeyAAD)
	if err != nil {
		return c, err
	}
	b, err := crypto.Open(dk, app.Credentials, credentialsAAD)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// app returns the app, or a conflict when there is none.
func (s *Service) app(ctx context.Context) (gen.GithubApp, error) {
	a, err := s.DB.GetGitHubApp(ctx)
	if db.IsNotFound(err) {
		return a, apierr.Conflict(CodeAppMissing, "this instance has no GitHub App")
	}
	if err != nil {
		return a, apierr.Internal(err)
	}
	return a, nil
}

// pending is what EnvArk remembers while the browser is at GitHub. Only the
// user who started may finish.
type pending struct {
	User     uuid.UUID `json:"u"`
	Org      string    `json:"o,omitempty"`
	Public   bool      `json:"p,omitempty"`
	Verifier string    `json:"v,omitempty"`
}

// choice is a repository the user may connect.
type choice struct {
	ID           int64  `json:"id"`
	Installation int64  `json:"i"`
	FullName     string `json:"n"`
	Private      bool   `json:"p"`
}

type choices struct {
	User  uuid.UUID `json:"u"`
	Org   uuid.UUID `json:"o"`
	Repos []choice  `json:"r"`
}

// Kinds of stored entries; each has keys of its own, so that the state of one
// step is of no use in another.
const (
	kindRegistration = "registration"
	kindAuthorize    = "authorize"
	kindChoices      = "choices"
)

func redisKey(kind, token string) string {
	sum := sha256.Sum256([]byte(token))
	return "envark:github-" + kind + ":" + hex.EncodeToString(sum[:])
}

func (s *Service) remember(ctx context.Context, kind string, v any, ttl time.Duration) (string, error) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return token, s.Redis.Set(ctx, redisKey(kind, token), b, ttl).Err()
}

func stateInvalid() error {
	return apierr.Conflict(CodeState, "the request expired, was used or belongs to another user")
}

// takePending returns what the user started, once.
func (s *Service) takePending(ctx context.Context, kind, state string, user uuid.UUID) (pending, error) {
	var p pending
	b, err := s.Redis.GetDel(ctx, redisKey(kind, state)).Bytes()
	if errors.Is(err, redis.Nil) {
		return p, stateInvalid()
	}
	if err != nil {
		return p, apierr.Internal(err)
	}
	if json.Unmarshal(b, &p) != nil || p.User != user {
		return p, stateInvalid()
	}
	return p, nil
}

// problem answers 422 with why GitHub failed as the code.
func problem(err error) error {
	return apierr.New(http.StatusUnprocessableEntity, providers.ReasonOf(err), providers.DetailOf(err))
}

// The instance's app ---------------------------------------------------------

// GitHubApp is the app as the settings page shows it.
type GitHubApp struct {
	Name        string    `json:"name"`
	Owner       string    `json:"owner" doc:"GitHub account the app belongs to"`
	URL         string    `json:"url" doc:"Page of the app at GitHub"`
	Public      bool      `json:"public" doc:"Accounts other than the owner may install it"`
	TargetCount int       `json:"target_count" doc:"Sync targets of every organization that push with it"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// GitHubAppOutput is the app, if there is one.
type GitHubAppOutput struct {
	Body struct {
		App     *GitHubApp `json:"app,omitempty" doc:"Absent while none was created"`
		Missing string     `json:"missing,omitempty" enum:"public_url" doc:"What must be set up before an app can be created"`
	}
}

func (s *Service) get(ctx context.Context, _ *struct{}) (*GitHubAppOutput, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	out := &GitHubAppOutput{}
	if s.PublicURL == "" {
		out.Body.Missing = "public_url"
	}
	a, err := s.DB.GetGitHubApp(ctx)
	if db.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	n, err := s.DB.CountGitHubAppTargets(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.App = &GitHubApp{
		Name: a.Name, Owner: a.Owner, URL: a.HtmlUrl,
		Public: a.Public, TargetCount: int(n), CreatedBy: a.CreatedByName, CreatedAt: a.CreatedAt,
	}
	return out, nil
}

// StartGitHubAppInput says where and how to create the app.
type StartGitHubAppInput struct {
	Body struct {
		Organization string `json:"organization,omitempty" maxLength:"39" doc:"GitHub organization that will own the app; the personal account when left out"`
		Public       bool   `json:"public" doc:"Let accounts other than the owner install the app"`
	}
}

// StartGitHubAppOutput is the form the browser posts to GitHub.
type StartGitHubAppOutput struct {
	Body struct {
		URL      string `json:"url" doc:"Where to post the form"`
		Manifest string `json:"manifest" doc:"Value of the form field manifest"`
	}
}

var accountName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)

func (s *Service) start(ctx context.Context, in *StartGitHubAppInput) (*StartGitHubAppOutput, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if s.PublicURL == "" {
		return nil, apierr.Conflict(CodePublicURLMissing, "set ENVARK_PUBLIC_URL to create a GitHub App")
	}
	if _, err := s.DB.GetGitHubApp(ctx); err == nil {
		return nil, appExists()
	} else if !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	org := strings.TrimSpace(in.Body.Organization)
	path := "/settings/apps/new"
	if org != "" {
		if !accountName.MatchString(org) {
			return nil, apierr.Invalid(apierr.Field("body.organization", CodeInvalidAccount, "name of a GitHub organization"))
		}
		path = "/organizations/" + org + path
	}
	state, err := s.remember(ctx, kindRegistration, pending{User: p.UserID, Public: in.Body.Public}, registrationTTL)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	m, err := json.Marshal(newManifest(s.PublicURL, in.Body.Public))
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &StartGitHubAppOutput{}
	out.Body.URL = s.Endpoints.web() + path + "?state=" + url.QueryEscape(state)
	out.Body.Manifest = string(m)
	return out, nil
}

func appExists() error {
	return apierr.Conflict(CodeAppExists, "this instance has a GitHub App already")
}

// GitHubReturnInput is what GitHub sent the browser back with.
type GitHubReturnInput struct {
	Body struct {
		State string `json:"state" minLength:"1" maxLength:"256"`
		Code  string `json:"code" minLength:"1" maxLength:"512"`
	}
}

func (s *Service) finish(ctx context.Context, in *GitHubReturnInput) (*GitHubAppOutput, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	pend, err := s.takePending(ctx, kindRegistration, in.Body.State, p.UserID)
	if err != nil {
		return nil, err
	}
	made, err := s.Endpoints.convert(ctx, in.Body.Code)
	if err != nil {
		s.Log.WarnContext(ctx, "create GitHub App", "err", err)
		return nil, problem(err)
	}
	sealed, wrapped, err := s.seal(ctx, credentials{PrivateKey: made.PEM, ClientSecret: made.ClientSecret})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateGitHubApp(ctx, gen.CreateGitHubAppParams{
			AppID: made.ID, Slug: made.Slug, Name: made.Name, Owner: made.Owner.Login, HtmlUrl: made.HTMLURL, ClientID: made.ClientID,
			Public: pend.Public, Credentials: sealed, CredentialsKey: wrapped, CreatedBy: &p.UserID, CreatedByName: p.Name(),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionGitHubAppCreate, ResourceType: "github_app", Resource: made.Name,
			Detail: map[string]any{"owner": made.Owner.Login, "public": pend.Public},
		})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, appExists()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.get(ctx, nil)
}

func (s *Service) remove(ctx context.Context, _ *struct{}) (*struct{}, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	a, err := s.DB.GetGitHubApp(ctx)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("GitHub App")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		n, err := q.CountGitHubAppTargets(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return apierr.Conflict(CodeAppInUse, "sync targets push with the GitHub App")
		}
		if err := q.DeleteAllGitHubRepositories(ctx); err != nil {
			return err
		}
		if _, err := q.DeleteGitHubApp(ctx); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionGitHubAppDelete, ResourceType: "github_app", Resource: a.Name})
	})
	return nil, answer(err)
}

// answer passes problems on and hides everything else.
func answer(err error) error {
	var prob *apierr.Problem
	if err == nil || errors.As(err, &prob) {
		return err
	}
	return apierr.Internal(err)
}

// Repositories of an organization --------------------------------------------

// GitHubOrgInput names an organization.
type GitHubOrgInput struct {
	Org string `path:"org" doc:"Organization slug"`
}

// GitHubRepository is a connected repository.
type GitHubRepository struct {
	ID          int64     `json:"id" doc:"Id of the repository at GitHub"`
	Name        string    `json:"name" doc:"owner/name"`
	Private     bool      `json:"private"`
	TargetCount int       `json:"target_count" doc:"Sync targets that push to it through the app"`
	ConnectedBy string    `json:"connected_by"`
	ConnectedAt time.Time `json:"connected_at"`
}

// GitHubRepositoriesOutput lists connected repositories.
type GitHubRepositoriesOutput struct {
	Body struct {
		Available    bool               `json:"available" doc:"The instance has a GitHub App; otherwise GitHub targets need an access token"`
		Repositories []GitHubRepository `json:"repositories"`
	}
}

func (s *Service) list(ctx context.Context, in *GitHubOrgInput) (*GitHubRepositoriesOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.View)
	if err != nil {
		return nil, err
	}
	out := &GitHubRepositoriesOutput{}
	out.Body.Repositories = []GitHubRepository{}
	_, err = s.DB.GetGitHubApp(ctx)
	if db.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.Available = true
	rows, err := s.DB.ListGitHubRepositories(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	for _, r := range rows {
		out.Body.Repositories = append(out.Body.Repositories, GitHubRepository{
			ID: r.RepositoryID, Name: r.FullName, Private: r.Private, TargetCount: int(r.TargetCount),
			ConnectedBy: r.ConnectedByName, ConnectedAt: r.ConnectedAt,
		})
	}
	return out, nil
}

// StartGitHubAuthorizationOutput is where to send the browser.
type StartGitHubAuthorizationOutput struct {
	Body struct {
		URL string `json:"url"`
	}
}

func (s *Service) authorize(ctx context.Context, in *GitHubOrgInput) (*StartGitHubAuthorizationOutput, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	a, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	if s.PublicURL == "" {
		return nil, apierr.Conflict(CodePublicURLMissing, "set ENVARK_PUBLIC_URL to connect repositories")
	}
	verifier := oauth2.GenerateVerifier()
	state, err := s.remember(ctx, kindAuthorize, pending{User: auth.FromContext(ctx).UserID, Org: acc.Org.Slug, Verifier: verifier}, authorizeTTL)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	q := url.Values{
		"client_id": {a.ClientID}, "redirect_uri": {s.PublicURL + AuthorizedPath}, "state": {state},
		"code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "code_challenge_method": {"S256"},
	}
	out := &StartGitHubAuthorizationOutput{}
	out.Body.URL = s.Endpoints.web() + "/login/oauth/authorize?" + q.Encode()
	return out, nil
}

// GitHubChoice is a repository the caller may connect.
type GitHubChoice struct {
	ID        int64  `json:"id"`
	Name      string `json:"name" doc:"owner/name"`
	Private   bool   `json:"private"`
	Connected bool   `json:"connected" doc:"Connected to the organization already"`
}

// GitHubAuthorizedOutput lists what the caller may connect.
type GitHubAuthorizedOutput struct {
	Body struct {
		Org           string         `json:"org" doc:"Organization the authorization was started for"`
		OrgName       string         `json:"org_name"`
		Authorization string         `json:"authorization" doc:"Hand it to connectGitHubRepositories; valid for 15 minutes"`
		Repositories  []GitHubChoice `json:"repositories" doc:"Repositories the app is installed on and the caller administers"`
		InstallURL    string         `json:"install_url" doc:"Where to install the app or let it reach more repositories"`
	}
}

func (s *Service) authorized(ctx context.Context, in *GitHubReturnInput) (*GitHubAuthorizedOutput, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	pend, err := s.takePending(ctx, kindAuthorize, in.Body.State, p.UserID)
	if err != nil {
		return nil, err
	}
	acc, err := s.access(ctx, pend.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	a, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	cred, err := s.open(ctx, a)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	token, err := s.Endpoints.exchange(ctx, a.ClientID, cred.ClientSecret, in.Body.Code, pend.Verifier, s.PublicURL+AuthorizedPath)
	if err != nil {
		return nil, problem(err)
	}
	repos, err := s.Endpoints.administered(ctx, token)
	// The token served its purpose; it would stay valid for hours.
	if rerr := s.Endpoints.revoke(context.WithoutCancel(ctx), a.ClientID, cred.ClientSecret, token); rerr != nil {
		s.Log.WarnContext(ctx, "revoke a GitHub user token", "err", rerr)
	}
	if err != nil {
		return nil, problem(err)
	}
	slices.SortFunc(repos, func(a, b choice) int {
		return strings.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName))
	})
	id, err := s.remember(ctx, kindChoices, choices{User: p.UserID, Org: acc.Org.ID, Repos: repos}, choiceTTL)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	rows, err := s.DB.ListGitHubRepositories(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	connected := map[int64]bool{}
	for _, r := range rows {
		connected[r.RepositoryID] = true
	}
	out := &GitHubAuthorizedOutput{}
	out.Body.Org, out.Body.OrgName, out.Body.Authorization = acc.Org.Slug, acc.Org.Name, id
	out.Body.InstallURL = s.Endpoints.web() + "/apps/" + url.PathEscape(a.Slug) + "/installations/new"
	out.Body.Repositories = make([]GitHubChoice, 0, len(repos))
	for _, r := range repos {
		out.Body.Repositories = append(out.Body.Repositories, GitHubChoice{ID: r.ID, Name: r.FullName, Private: r.Private, Connected: connected[r.ID]})
	}
	return out, nil
}

// ConnectGitHubInput picks repositories.
type ConnectGitHubInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body struct {
		Authorization string  `json:"authorization" minLength:"1" maxLength:"256"`
		Repositories  []int64 `json:"repositories" minItems:"1" maxItems:"1000" doc:"Ids from finishGitHubAuthorization"`
	}
}

func (s *Service) connect(ctx context.Context, in *ConnectGitHubInput) (*struct{}, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	if _, err := s.app(ctx); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	key := redisKey(kindChoices, in.Body.Authorization)
	b, err := s.Redis.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, stateInvalid()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var c choices
	if json.Unmarshal(b, &c) != nil || c.User != p.UserID || c.Org != acc.Org.ID {
		return nil, stateInvalid()
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		names := []string{}
		for _, r := range c.Repos {
			if !slices.Contains(in.Body.Repositories, r.ID) {
				continue
			}
			if err := q.UpsertGitHubRepository(ctx, gen.UpsertGitHubRepositoryParams{
				OrgID: acc.Org.ID, RepositoryID: r.ID, InstallationID: r.Installation, FullName: r.FullName, Private: r.Private,
				ConnectedBy: &p.UserID, ConnectedByName: p.Name(),
			}); err != nil {
				return err
			}
			names = append(names, r.FullName)
		}
		if len(names) == 0 {
			return apierr.Invalid(apierr.Field("body.repositories", CodeNotConnected, "not among the repositories of the authorization"))
		}
		for _, n := range names {
			if err := audit.Record(ctx, q, audit.Event{
				OrgID: &acc.Org.ID, Action: audit.ActionGitHubRepositoryConnect, ResourceType: "github_repository", Resource: n,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, answer(err)
	}
	s.Redis.Del(ctx, key)
	return nil, nil
}

// DisconnectGitHubInput names a repository.
type DisconnectGitHubInput struct {
	Org        string `path:"org" doc:"Organization slug"`
	Repository int64  `path:"repository" doc:"Id of the repository at GitHub"`
}

func (s *Service) disconnect(ctx context.Context, in *DisconnectGitHubInput) (*struct{}, error) {
	acc, err := s.access(ctx, in.Org, policy.Edit)
	if err != nil {
		return nil, err
	}
	r, err := s.DB.GetGitHubRepository(ctx, gen.GetGitHubRepositoryParams{OrgID: acc.Org.ID, RepositoryID: in.Repository})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("repository")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, answer(s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		n, err := q.DeleteGitHubRepository(ctx, gen.DeleteGitHubRepositoryParams{OrgID: acc.Org.ID, RepositoryID: in.Repository})
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.Conflict(CodeRepositoryInUse, "sync targets push to this repository")
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionGitHubRepositoryDisconnect, ResourceType: "github_repository", Resource: r.FullName,
		})
	}))
}

// For the sync engine --------------------------------------------------------

// Repository returns the name of a repository connected to an organization.
func (s *Service) Repository(ctx context.Context, org uuid.UUID, id int64) (name string, ok bool, err error) {
	r, err := s.DB.GetGitHubRepository(ctx, gen.GetGitHubRepositoryParams{OrgID: org, RepositoryID: id})
	if db.IsNotFound(err) {
		return "", false, nil
	}
	return r.FullName, err == nil, err
}

// APIURL is the REST endpoint the tokens are for.
func (s *Service) APIURL() string { return s.Endpoints.api() }

// Token returns a token for the secrets of one connected repository, or of
// its deployment environments. It works for an hour.
func (s *Service) Token(ctx context.Context, org uuid.UUID, repository int64, environment bool) (string, error) {
	a, err := s.DB.GetGitHubApp(ctx)
	if db.IsNotFound(err) {
		return "", providers.Fail(providers.ReasonDenied, errors.New("this instance has no GitHub App"))
	}
	if err != nil {
		return "", err
	}
	r, err := s.DB.GetGitHubRepository(ctx, gen.GetGitHubRepositoryParams{OrgID: org, RepositoryID: repository})
	if db.IsNotFound(err) {
		return "", providers.Fail(providers.ReasonDenied, errors.New("the repository is no longer connected"))
	}
	if err != nil {
		return "", err
	}
	cred, err := s.open(ctx, a)
	if err != nil {
		return "", err
	}
	key, err := parseKey(cred.PrivateKey)
	if err != nil {
		return "", err
	}
	jwt, err := appJWT(key, a.AppID, time.Now())
	if err != nil {
		return "", err
	}
	permission := "secrets"
	if environment {
		permission = "environments"
	}
	return s.Endpoints.installationToken(ctx, jwt, r.InstallationID, r.RepositoryID, permission)
}
