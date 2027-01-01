package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

// Error codes of the consent page.
const (
	// CodeRequestExpired: the request is unknown or older than requestTTL.
	CodeRequestExpired = "agent_request_expired"
	// CodeRequestAnswered: the request was allowed or denied already.
	CodeRequestAnswered = "agent_request_answered"
	// CodeMCPOff: the MCP endpoint is turned off.
	CodeMCPOff = "agent_off"
)

// AgentRequestPath selects an authorization request.
type AgentRequestPath struct {
	Request string `path:"request" maxLength:"128" doc:"Id of the request, from the address of the consent page"`
}

// AgentAuthorizationOutput is what the consent page shows.
type AgentAuthorizationOutput struct {
	Body struct {
		Name string `json:"name" doc:"What the agent calls itself"`
		Host string `json:"host,omitempty" doc:"Set when the agent proved that it belongs to this host; otherwise its name is only a claim"`
		// RedirectHost is where the user is sent afterwards.
		RedirectHost string    `json:"redirect_host" doc:"Where the browser goes afterwards: a host, or the scheme of an app"`
		Local        bool      `json:"local" doc:"The answer goes to a program on the computer the browser runs on"`
		AsksWrite    bool      `json:"asks_write" doc:"The agent asked for writing as well; without it only reading can be allowed"`
		ExpiresAt    time.Time `json:"expires_at"`
		GrantDays    int       `json:"grant_days" doc:"How many days an authorization lasts"`
	}
}

// request finds an unanswered request.
func (s *Service) request(ctx context.Context, id string) (authRequest, error) {
	var r authRequest
	on, err := s.on(ctx)
	if err != nil {
		return r, apierr.Internal(err)
	}
	if !on {
		return r, apierr.Conflict(CodeMCPOff, "the MCP endpoint is turned off")
	}
	raw, err := s.Redis.Get(ctx, requestKey(id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return r, gone(CodeRequestExpired)
	}
	if err != nil {
		return r, apierr.Internal(err)
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, apierr.Internal(err)
	}
	n, err := s.Redis.Exists(ctx, answeredKey(id)).Result()
	if err != nil {
		return r, apierr.Internal(err)
	}
	if n > 0 {
		return r, apierr.Conflict(CodeRequestAnswered, "the request was answered already")
	}
	return r, nil
}

func (s *Service) consentView(ctx context.Context, in *AgentRequestPath) (*AgentAuthorizationOutput, error) {
	r, err := s.request(ctx, in.Request)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(r.RedirectURI)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &AgentAuthorizationOutput{}
	b := &out.Body
	b.Name, b.Host, b.AsksWrite, b.ExpiresAt, b.GrantDays = r.ClientName, r.ClientHost, r.AskWrite, r.ExpiresAt, int(grantTTL/(24*time.Hour))
	b.RedirectHost, b.Local = u.Host, u.Scheme != "https"
	if u.Scheme != "https" && u.Scheme != "http" {
		b.RedirectHost = u.Scheme + ":"
	}
	return out, nil
}

// answer claims the request, so that it is answered once.
func (s *Service) answer(ctx context.Context, id string) error {
	first, err := s.Redis.SetNX(ctx, answeredKey(id), 1, 2*requestTTL).Result()
	if err != nil {
		return apierr.Internal(err)
	}
	if !first {
		return apierr.Conflict(CodeRequestAnswered, "the request was answered already")
	}
	return nil
}

// AgentProject is one project an agent may work in.
type AgentProject struct {
	Project      string   `json:"project" doc:"Project name"`
	Environments []string `json:"environments" nullable:"true" required:"false" doc:"Environment names; null for every environment, later ones included"`
}

// AllowAgentInput is the user's choice.
type AllowAgentInput struct {
	AgentRequestPath
	Body struct {
		Org      string         `json:"org" doc:"Organization slug"`
		Projects []AgentProject `json:"projects" nullable:"true" required:"false" minItems:"1" maxItems:"500" doc:"null for every project the user can see, with all environments, later ones included"`
		Write    bool           `json:"write" doc:"Let the agent make changes; the user still confirms each one that cannot be undone, or that concerns permissions or secrets"`
		Manage   bool           `json:"manage,omitempty" doc:"Include the organization itself: members, permissions, audit and settings, and the instance for its administrators. Only with every project"`
	}
}

// AgentRedirectOutput sends the browser back to the agent.
type AgentRedirectOutput struct {
	Body struct {
		RedirectTo string `json:"redirect_to" doc:"Open this address in the browser"`
	}
}

func (s *Service) allow(ctx context.Context, in *AllowAgentInput) (*AgentRedirectOutput, error) {
	r, err := s.request(ctx, in.Request)
	if err != nil {
		return nil, err
	}
	if in.Body.Write && !r.AskWrite {
		return nil, apierr.Invalid(apierr.Field("body.write", "not_asked", "the agent asked for reading only"))
	}
	if in.Body.Manage && in.Body.Projects != nil {
		return nil, apierr.Invalid(apierr.Field("body.manage", "needs_all_projects", "managing the organization needs every project"))
	}
	acc, err := s.Access.ForOrg(ctx, in.Body.Org)
	if err != nil {
		return nil, err
	}
	chosen := map[uuid.UUID][]string{}
	detail := make([]string, 0, len(in.Body.Projects))
	for _, p := range in.Body.Projects {
		proj, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: p.Project})
		if db.IsNotFound(err) || (err == nil && !secrets.CanSeeProject(acc, proj.ID)) {
			return nil, apierr.NotFound("project")
		}
		if err != nil {
			return nil, apierr.Internal(err)
		}
		if p.Environments == nil {
			chosen[proj.ID] = nil
			detail = append(detail, proj.Name)
			continue
		}
		if len(p.Environments) == 0 {
			return nil, apierr.Invalid(apierr.Field("body.projects", "required", "choose environments, or null for all"))
		}
		for _, env := range p.Environments {
			_, err := s.DB.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: proj.ID, Name: env})
			if db.IsNotFound(err) || (err == nil && !secrets.CanSeeEnv(acc, proj.ID, env)) {
				return nil, apierr.NotFound("environment")
			}
			if err != nil {
				return nil, apierr.Internal(err)
			}
		}
		chosen[proj.ID] = p.Environments
		detail = append(detail, proj.Name+"/"+strings.Join(p.Environments, ","))
	}
	all := in.Body.Projects == nil
	recorded := map[string]any{"write": in.Body.Write, "manage": in.Body.Manage, "client_id": r.ClientID}
	if all {
		recorded["all_projects"] = true
	} else {
		recorded["projects"] = detail
	}
	if err := s.answer(ctx, in.Request); err != nil {
		return nil, err
	}
	code := newSecret("")
	p := auth.FromContext(ctx)
	if err := s.putJSON(ctx, codeKey(code), grantedCode{
		ClientID: r.ClientID, ClientName: r.ClientName, RedirectURI: r.RedirectURI, Challenge: r.Challenge,
		UserID: p.UserID, OrgID: acc.Org.ID, Write: in.Body.Write, AllProjects: all, Manage: in.Body.Manage, Projects: chosen,
	}, codeTTL); err != nil {
		return nil, apierr.Internal(err)
	}
	if err := audit.Record(ctx, s.DB.Queries, audit.Event{
		OrgID: &acc.Org.ID, Action: audit.ActionAgentAuthorize, ResourceType: "agent", Resource: r.ClientName,
		Detail: recorded,
	}); err != nil {
		return nil, apierr.Internal(err)
	}
	out := &AgentRedirectOutput{}
	out.Body.RedirectTo = s.back(r, url.Values{"code": {code}})
	return out, nil
}

func (s *Service) deny(ctx context.Context, in *AgentRequestPath) (*AgentRedirectOutput, error) {
	r, err := s.request(ctx, in.Request)
	if err != nil {
		return nil, err
	}
	if err := s.answer(ctx, in.Request); err != nil {
		return nil, err
	}
	p := auth.FromContext(ctx)
	audit.RecordForUserBestEffort(ctx, s.DB.Queries, s.Log, &p.UserID, audit.Event{
		Action: audit.ActionAgentDeny, ResourceType: "agent", Resource: r.ClientName, Result: audit.ResultDenied,
		Detail: map[string]any{"client_id": r.ClientID},
	})
	out := &AgentRedirectOutput{}
	out.Body.RedirectTo = s.back(r, url.Values{"error": {"access_denied"}, "error_description": {"the user refused"}})
	return out, nil
}

// The user's list of agents.

// AuthorizedAgent is one authorization.
type AuthorizedAgent struct {
	ID         string         `json:"id" format:"uuid"`
	Name       string         `json:"name"`
	Host       string         `json:"host,omitempty" doc:"The host the agent proved to belong to"`
	Org        string         `json:"org" doc:"Organization slug"`
	OrgName    string         `json:"org_name"`
	Write      bool           `json:"write"`
	Manage     bool           `json:"manage" doc:"Includes managing the organization"`
	Projects   []AgentProject `json:"projects" nullable:"true" doc:"null for every project, later ones included"`
	CreatedAt  time.Time      `json:"created_at"`
	LastUsedAt time.Time      `json:"last_used_at" doc:"Last call, to the minute"`
	ExpiresAt  time.Time      `json:"expires_at"`
}

// AuthorizedAgentsOutput lists the caller's authorizations, newest first.
type AuthorizedAgentsOutput struct {
	Body struct {
		Agents []AuthorizedAgent `json:"agents"`
	}
}

func (s *Service) listGrants(ctx context.Context, _ *struct{}) (*AuthorizedAgentsOutput, error) {
	rows, err := s.DB.ListUserAgentGrants(ctx, auth.FromContext(ctx).UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, g := range rows {
		ids[i] = g.ID
	}
	projects, err := s.DB.ListAgentGrantProjects(ctx, ids)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	of := map[uuid.UUID][]AgentProject{}
	for _, p := range projects {
		of[p.GrantID] = append(of[p.GrantID], AgentProject{Project: p.Name, Environments: p.Environments})
	}
	out := &AuthorizedAgentsOutput{}
	out.Body.Agents = make([]AuthorizedAgent, 0, len(rows))
	for _, g := range rows {
		a := AuthorizedAgent{
			ID: g.ID.String(), Name: g.ClientName, Org: g.OrgSlug, OrgName: g.OrgName, Write: g.Write, Manage: g.Manage, Projects: of[g.ID],
			CreatedAt: g.CreatedAt, LastUsedAt: g.LastUsedAt, ExpiresAt: g.ExpiresAt,
		}
		if g.AllProjects {
			a.Projects = nil
		} else if a.Projects == nil {
			a.Projects = []AgentProject{}
		}
		if u, ok := validDocumentURL(g.ClientID); ok {
			a.Host = u.Host
		}
		out.Body.Agents = append(out.Body.Agents, a)
	}
	return out, nil
}

// endGrant deletes a grant with its tokens and records it; a grant that is
// gone already is no error but db.IsNotFound.
func (s *Service) endGrant(ctx context.Context, id, user uuid.UUID) error {
	g, err := s.DB.DeleteAgentGrant(ctx, gen.DeleteAgentGrantParams{ID: id, UserID: user})
	if err != nil {
		return err
	}
	return audit.Record(ctx, s.DB.Queries, audit.Event{OrgID: &g.OrgID, Action: audit.ActionAgentRevoke, ResourceType: "agent", Resource: g.ClientName})
}

// AgentPath selects one of the caller's authorizations.
type AgentPath struct {
	ID string `path:"id" maxLength:"64"`
}

func (s *Service) revokeGrant(ctx context.Context, in *AgentPath) (*struct{}, error) {
	id, err := uuid.Parse(strings.TrimSpace(in.ID))
	if err != nil {
		return nil, apierr.NotFound("agent")
	}
	err = s.endGrant(ctx, id, auth.FromContext(ctx).UserID)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("agent")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
