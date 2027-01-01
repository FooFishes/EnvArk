package remotemcp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/audit"
	envauth "github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// Metadata.

func (s *Service) protectedResource(w http.ResponseWriter, r *http.Request) {
	auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource: s.endpoint(), AuthorizationServers: []string{s.PublicURL}, ScopesSupported: []string{scopeRead, scopeWrite},
		BearerMethodsSupported: []string{"header"}, ResourceName: "EnvArk",
	}).ServeHTTP(w, r)
}

func (s *Service) authorizationServer(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// Not oauthex.AuthServerMeta: that always names a key set, and these
	// tokens are not signed.
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer": s.PublicURL, "authorization_endpoint": s.PublicURL + authorizePath, "token_endpoint": s.PublicURL + tokenPath,
		"registration_endpoint": s.PublicURL + registerPath, "revocation_endpoint": s.PublicURL + revokePath,
		"scopes_supported":         []string{scopeRead, scopeWrite},
		"response_types_supported": []string{"code"}, "response_modes_supported": []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func (s *Service) oauthFailed(w http.ResponseWriter, r *http.Request, err error) {
	s.failed(r.Context(), r.URL.Path, err)
	oauthError(w, http.StatusInternalServerError, "server_error", "internal error")
}

// Authorization requests.

// authRequest is an agent waiting for the user's answer, kept in Redis.
type authRequest struct {
	ClientID    string    `json:"client_id"`
	ClientName  string    `json:"client_name"`
	ClientHost  string    `json:"client_host,omitempty"`
	RedirectURI string    `json:"redirect_uri"`
	State       string    `json:"state,omitempty"`
	Challenge   string    `json:"challenge"`
	AskWrite    bool      `json:"ask_write"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// back is the address that returns the user to the agent with params.
func (s *Service) back(r authRequest, params url.Values) string {
	u, err := url.Parse(r.RedirectURI)
	if err != nil {
		return s.PublicURL
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	if r.State != "" {
		q.Set("state", r.State)
	}
	q.Set("iss", s.PublicURL)
	u.RawQuery = q.Encode()
	return u.String()
}

// authorize checks an agent's request and sends the browser to the consent
// page. Until the client and its redirect address are known to belong
// together, problems are shown by the console, never sent to that address.
func (s *Service) authorize(w http.ResponseWriter, r *http.Request) {
	ctx, ip := s.withRequest(r)
	show := func(code string) {
		http.Redirect(w, r, s.PublicURL+consentPage+"?error="+code, http.StatusFound)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	on, err := s.on(ctx)
	if err != nil {
		s.failed(ctx, "authorize", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !on {
		if s.PublicURL == "" {
			http.NotFound(w, r)
			return
		}
		show("agent_off")
		return
	}
	over, err := s.limited(ctx, "authorize:"+ip, 60, 10*time.Minute)
	if err != nil {
		s.failed(ctx, "authorize", err)
		show("internal")
		return
	}
	if over {
		show("rate_limited")
		return
	}
	q := r.URL.Query()
	c, err := s.findClient(ctx, q.Get("client_id"))
	if errors.Is(err, errUnknownClient) {
		show("agent_client_unknown")
		return
	}
	if err != nil {
		s.failed(ctx, "find client", err)
		show("internal")
		return
	}
	if !matchRedirect(c.RedirectURIs, q.Get("redirect_uri")) {
		show("agent_redirect_invalid")
		return
	}
	scopes := strings.Fields(q.Get("scope"))
	req := authRequest{
		ClientID: c.ID, ClientName: c.Name, ClientHost: c.Host, RedirectURI: q.Get("redirect_uri"), State: q.Get("state"),
		Challenge: q.Get("code_challenge"), ExpiresAt: time.Now().Add(requestTTL),
		AskWrite: len(scopes) == 0 || slices.Contains(scopes, scopeWrite),
	}
	refuse := func(code, desc string) {
		http.Redirect(w, r, s.back(req, url.Values{"error": {code}, "error_description": {desc}}), http.StatusFound)
	}
	switch {
	case q.Get("response_type") != "code":
		refuse("unsupported_response_type", "response_type must be code")
		return
	case q.Get("code_challenge_method") != "S256" || len(req.Challenge) != 43:
		refuse("invalid_request", "PKCE with code_challenge_method S256 is required")
		return
	case !s.ownResource(q["resource"]):
		refuse("invalid_target", "resource must be "+s.endpoint())
		return
	case len(req.State) > 4096:
		req.State = ""
		refuse("invalid_request", "state is too long")
		return
	}
	id := newSecret("")
	if err := s.putJSON(ctx, requestKey(id), req, requestTTL); err != nil {
		s.failed(ctx, "store authorization request", err)
		show("internal")
		return
	}
	http.Redirect(w, r, s.PublicURL+consentPage+"?request="+id, http.StatusFound)
}

// ownResource reports whether tokens are asked for this endpoint. Clients of
// older protocol versions name no resource.
func (s *Service) ownResource(resource []string) bool {
	return !slices.ContainsFunc(resource, func(r string) bool { return r != s.endpoint() })
}

// Tokens.

// grantedCode is what an authorization code stands for, kept in Redis.
type grantedCode struct {
	ClientID    string                 `json:"client_id"`
	ClientName  string                 `json:"client_name"`
	RedirectURI string                 `json:"redirect_uri"`
	Challenge   string                 `json:"challenge"`
	UserID      uuid.UUID              `json:"user_id"`
	OrgID       uuid.UUID              `json:"org_id"`
	Write       bool                   `json:"write"`
	AsksWrite   bool                   `json:"asks_write"`
	AllProjects bool                   `json:"all_projects"`
	Manage      bool                   `json:"manage"`
	Projects    map[uuid.UUID][]string `json:"projects"`
}

func (s *Service) token(w http.ResponseWriter, r *http.Request) {
	ctx, _ := s.withRequest(r)
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "send application/x-www-form-urlencoded parameters")
		return
	}
	f := r.PostForm
	if !s.ownResource(f["resource"]) {
		oauthError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.endpoint())
		return
	}
	var (
		t   *issued
		err error
	)
	switch f.Get("grant_type") {
	case "authorization_code":
		t, err = s.exchangeCode(ctx, f)
	case "refresh_token":
		t, err = s.refresh(ctx, f)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
		return
	}
	if errors.Is(err, errInvalidGrant) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "unknown, expired or used; authorize again")
		return
	}
	if err != nil {
		s.oauthFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": t.access, "token_type": "Bearer", "expires_in": int(time.Until(t.expires).Round(time.Second).Seconds()),
		"refresh_token": t.refresh, "scope": scopesOf(t.write),
	})
}

func scopesOf(write bool) string {
	if write {
		return scopeRead + " " + scopeWrite
	}
	return scopeRead
}

var errInvalidGrant = errors.New("invalid grant")

type issued struct {
	access, refresh string
	expires         time.Time
	write           bool
}

// issue stores a fresh pair of tokens for a grant.
func issue(ctx context.Context, q *gen.Queries, grant uuid.UUID, write bool, ends time.Time) (*issued, error) {
	t := &issued{access: newSecret(envauth.AgentAccessPrefix), refresh: newSecret(envauth.AgentRefreshPrefix), expires: time.Now().Add(accessTTL), write: write}
	if ends.Before(t.expires) {
		t.expires = ends
	}
	if err := q.DeleteExpiredAgentTokens(ctx, grant); err != nil {
		return nil, err
	}
	if err := q.CreateAgentToken(ctx, gen.CreateAgentTokenParams{TokenHash: hashOf(t.access), GrantID: grant, Kind: "access", ExpiresAt: t.expires}); err != nil {
		return nil, err
	}
	return t, q.CreateAgentToken(ctx, gen.CreateAgentTokenParams{TokenHash: hashOf(t.refresh), GrantID: grant, Kind: "refresh", ExpiresAt: ends})
}

func (s *Service) exchangeCode(ctx context.Context, f url.Values) (*issued, error) {
	// A code works once, whatever comes of it.
	raw, err := s.Redis.GetDel(ctx, codeKey(f.Get("code"))).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, errInvalidGrant
	}
	if err != nil {
		return nil, err
	}
	var c grantedCode
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if c.ClientID != f.Get("client_id") || subtle.ConstantTimeCompare([]byte(challenge), []byte(c.Challenge)) != 1 ||
		(f.Has("redirect_uri") && f.Get("redirect_uri") != c.RedirectURI) {
		return nil, errInvalidGrant
	}
	user, err := s.DB.GetUserByID(ctx, c.UserID)
	if db.IsNotFound(err) || (err == nil && user.DisabledAt != nil) {
		return nil, errInvalidGrant
	}
	if err != nil {
		return nil, err
	}
	var t *issued
	id, ends := uuid.NewV7(), time.Now().Add(grantTTL)
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeleteExpiredAgentGrants(ctx); err != nil {
			return err
		}
		if err := q.CreateAgentGrant(ctx, gen.CreateAgentGrantParams{
			ID: id, UserID: c.UserID, OrgID: c.OrgID, ClientID: c.ClientID, ClientName: c.ClientName, Write: c.Write, AsksWrite: c.AsksWrite,
			AllProjects: c.AllProjects, Manage: c.Manage, ExpiresAt: ends,
		}); err != nil {
			return err
		}
		for p, envs := range c.Projects {
			if err := q.AddAgentGrantProject(ctx, gen.AddAgentGrantProjectParams{GrantID: id, ProjectID: p, Environments: envs}); err != nil {
				return err
			}
		}
		var err error
		t, err = issue(ctx, q, id, c.Write, ends)
		return err
	})
	// The organization or a project was deleted meanwhile.
	if db.IsForeignKeyViolation(err) {
		return nil, errInvalidGrant
	}
	return t, err
}

// refresh exchanges a refresh token for a new pair. One that was exchanged
// before, beyond a short grace, was copied by someone: the grant ends, and
// with it the tokens of whoever exchanged it first.
func (s *Service) refresh(ctx context.Context, f url.Values) (*issued, error) {
	var (
		t      *issued
		stolen bool
		grant  gen.GetAgentGrantRow
	)
	hash := hashOf(f.Get("refresh_token"))
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		tok, err := q.GetAgentTokenForUpdate(ctx, hash)
		if db.IsNotFound(err) {
			return errInvalidGrant
		}
		if err != nil {
			return err
		}
		if grant, err = q.GetAgentGrant(ctx, tok.GrantID); err != nil {
			return err
		}
		now := time.Now()
		if grant.ClientID != f.Get("client_id") || grant.DisabledAt != nil || !now.Before(tok.ExpiresAt) {
			return errInvalidGrant
		}
		if tok.UsedAt != nil && now.Sub(*tok.UsedAt) > refreshGrace {
			stolen = true
			_, err := q.DeleteAgentGrant(ctx, gen.DeleteAgentGrantParams{ID: grant.ID, UserID: grant.UserID})
			return err
		}
		if tok.UsedAt == nil {
			if err := q.UseAgentToken(ctx, hash); err != nil {
				return err
			}
		}
		t, err = issue(ctx, q, grant.ID, grant.Write, grant.ExpiresAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	if stolen {
		actor := envauth.WithPrincipal(ctx, &envauth.Principal{UserID: grant.UserID, Username: grant.Username})
		audit.RecordBestEffort(actor, s.DB.Queries, s.Log, audit.Event{
			OrgID: &grant.OrgID, Action: audit.ActionAgentRevoke, ResourceType: "agent", Resource: grant.ClientName,
			Detail: map[string]any{"reason": "refresh_token_reused"},
		})
		return nil, errInvalidGrant
	}
	return t, nil
}

// revokeToken ends the authorization a token belongs to (RFC 7009), as when
// the user disconnects EnvArk in the agent. Unknown tokens succeed too.
func (s *Service) revokeToken(w http.ResponseWriter, r *http.Request) {
	ctx, _ := s.withRequest(r)
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "send application/x-www-form-urlencoded parameters")
		return
	}
	token := r.PostForm.Get("token")
	kind := "access"
	if strings.HasPrefix(token, envauth.AgentRefreshPrefix) {
		kind = "refresh"
	}
	tok, err := s.DB.GetAgentToken(ctx, gen.GetAgentTokenParams{TokenHash: hashOf(token), Kind: kind})
	if err == nil {
		var g gen.GetAgentGrantRow
		if g, err = s.DB.GetAgentGrant(ctx, tok.GrantID); err == nil {
			actor := envauth.WithPrincipal(ctx, &envauth.Principal{UserID: g.UserID, Username: g.Username})
			err = s.endGrant(actor, g.ID, g.UserID)
		}
	}
	if err != nil && !db.IsNotFound(err) {
		s.oauthFailed(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}
