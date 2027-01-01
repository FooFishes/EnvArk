package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// The page where the user confirms what an agent prepared. The page shows
// every parameter, with names in place of ids, and takes the secrets the call
// needs. The server then runs exactly the prepared call with the login of the
// user, so their own permissions and identity checks apply. The agent learns
// the result without the fields that hold a secret.

// pendingAction is a prepared call, kept with its request in Redis. It never
// holds a secret.
type pendingAction struct {
	Op     string             `json:"op"`
	Path   string             `json:"path"`
	Body   map[string]any     `json:"body"`
	Fields []AgentActionField `json:"fields"`
}

// AgentActionField is one parameter as the page shows it.
type AgentActionField struct {
	Name   string   `json:"name" doc:"Parameter or path into the body, e.g. settings.github.repository; delete_keys names keys to delete"`
	Values []string `json:"values" doc:"None for an empty list"`
}

// maxKeptResult caps what is kept of a result for the agent, in bytes.
const maxKeptResult = 64 << 10

// newConfirmation keeps a prepared call for the user. fields replaces what
// the page shows of it.
func (c *caller) newConfirmation(ctx context.Context, p prepared, fields []AgentActionField) (inputRequest, error) {
	if fields == nil {
		names, err := c.names(ctx, p)
		if err != nil {
			return inputRequest{}, err
		}
		fields = fieldsOf(p, names)
	}
	r := inputRequest{
		ID: newSecret("")[:22], GrantID: c.grant.ID, UserID: c.p.UserID, Agent: c.grant.ClientName, OrgName: c.grant.OrgName,
		Action: &pendingAction{Op: p.id, Path: p.path, Body: p.body, Fields: fields}, ExpiresAt: expiresIn(),
	}
	return r, c.s.putJSON(ctx, inputKeyOf(r.ID), r, inputTTL+inputKeep)
}

// fieldsOf lists what a call does: parameters in the order of the address,
// then the body by name.
func fieldsOf(p prepared, names map[string]string) []AgentActionField {
	var out []AgentActionField
	add := func(at, template string, v any) {
		f := AgentActionField{Name: at, Values: []string{}}
		items, list := v.([]any)
		if !list {
			items = []any{v}
			if v == nil {
				items = nil
			}
		}
		for _, x := range items {
			s := plainValue(x)
			if p.use.IDs[template] != "" {
				s = names[s]
			}
			f.Values = append(f.Values, s)
		}
		out = append(out, f)
	}
	var walk func(at, template string, v any)
	walk = func(at, template string, v any) {
		switch v := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			slices.SortFunc(keys, func(a, b string) int {
				if (a == "name") != (b == "name") {
					if a == "name" {
						return -1
					}
					return 1
				}
				return strings.Compare(a, b)
			})
			for _, k := range keys {
				// Which state the agent last saw says nothing to the user.
				if s, text := v[k].(string); k == "expected_version" || (k == "version" && text && s != "") {
					continue
				}
				next, tmpl := k, k
				if at != "" {
					next, tmpl = at+"."+k, template+"."+k
				}
				walk(next, tmpl, v[k])
			}
		case []any:
			if len(v) > 0 {
				if _, objects := v[0].(map[string]any); objects {
					for i, x := range v {
						walk(fmt.Sprintf("%s[%d]", at, i), template+"[]", x)
					}
					return
				}
			}
			add(at, template+"[]", v)
		default:
			add(at, template, v)
		}
	}
	for _, param := range p.parameters() {
		if v, ok := p.params[param.Name]; ok {
			add(param.Name, param.Name, v)
		}
	}
	if p.body != nil {
		walk("", "", p.body)
	}
	return out
}

// names finds what the ids of a call stand for, by asking as the agent: what
// it cannot see, it cannot prepare anything for.
func (c *caller) names(ctx context.Context, p prepared) (map[string]string, error) {
	out := map[string]string{}
	for field, source := range p.use.IDs {
		var ids []string
		if v, ok := p.params[field]; ok {
			ids = []string{plainValue(v)}
		} else if list, each := strings.CutSuffix(field, "[]"); each {
			items, _ := p.body[list].([]any)
			for _, x := range items {
				ids = append(ids, plainValue(x))
			}
		} else if v, ok := p.body[field].(string); ok && v != "" {
			ids = []string{v}
		}
		if len(ids) == 0 {
			continue
		}
		known := map[string]string{}
		sources := []string{source}
		if source == httpapi.AgentSubjects {
			of := map[string]string{"user": "listMembers", "group": "listGroups", "machine": "listMachineIdentities"}
			kind, _ := p.body["subject_type"].(string)
			sources = []string{of[kind]}
		}
		for _, id := range sources {
			a := c.s.catalog()[id]
			in := actionIn{}
			if id == "getSecret" {
				in.Parameters = map[string]any{"secret": ids[0]}
			}
			q, err := c.prepare(a, in)
			if err != nil {
				return nil, err
			}
			v, err := c.call(ctx, q)
			if err != nil {
				return nil, err
			}
			label(v, known)
		}
		for _, id := range ids {
			if known[id] == "" {
				return nil, refuse(apierr.CodeNotFound, fmt.Sprintf("%s: nothing with the id %q; %s lists them", field, id, sources[0]))
			}
			out[id] = known[id]
		}
	}
	return out, nil
}

// label collects a readable name for every id in a result.
func label(v any, out map[string]string) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			label(x, out)
		}
	case map[string]any:
		if id, ok := v["id"].(string); ok && out[id] == "" {
			if s := nameOf(v); s != "" {
				out[id] = s
			}
		}
		// A key comes with its place around it.
		if k, ok := v["secret"].(map[string]any); ok {
			if id, ok := k["id"].(string); ok {
				out[id] = joined("/", v["project"], v["environment"]) + " " + keyPath(k["folder"], k["key"])
			}
		}
		// Role grants stand below the role they belong to.
		if grantees, ok := v["grantees"].([]any); ok {
			for _, g := range grantees {
				g, _ := g.(map[string]any)
				subject, _ := g["subject"].(map[string]any)
				if id, ok := g["binding_id"].(string); ok {
					out[id] = joined(" ", nameOf(subject), inParens(nameOf(v)))
				}
			}
		}
		for _, x := range v {
			label(x, out)
		}
	}
}

func nameOf(v map[string]any) string {
	sub := func(k string) any { m, _ := v[k].(map[string]any); return m["name"] }
	switch {
	case v["subject"] != nil && v["scope"] != nil: // path policy
		return joined(" ", sub("subject"), sub("project"), v["scope"], inParens(joinAny(v["actions"])))
	case v["database"] != nil && v["key"] != nil: // rotation
		return joined("/", v["project"], v["environment"]) + " " + keyPath(v["folder"], v["key"])
	case v["database"] != nil && v["requester"] != nil: // temporary account
		return joined(" ", joined("/", v["project"], v["database"]), v["username"])
	}
	for _, k := range []string{"name", "username", "email", "url", "id"} {
		if s, ok := v[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func joinAny(v any) string {
	items, _ := v.([]any)
	return joined(", ", items...)
}

func inParens(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

func joined(sep string, parts ...any) string {
	var out []string
	for _, p := range parts {
		if s, ok := p.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, sep)
}

func keyPath(folder, key any) string {
	f, _ := folder.(string)
	k, _ := key.(string)
	return strings.TrimSuffix(f, "/") + "/" + k
}

// sendPage shows the user the link where the client can, or returns it.
func (c *caller) sendPage(req *mcp.CallToolRequest, r inputRequest, message string) (*mcp.CallToolResult, inputOut, error) {
	if opensLinks(req) {
		return &mcp.CallToolResult{
			RequestState: r.ID,
			InputRequests: mcp.InputRequestMap{openPage: &mcp.ElicitParams{
				Mode: "url", URL: c.s.pageOf(r), ElicitationID: r.ID, Message: message,
			}},
		}, inputOut{}, nil
	}
	return nil, c.viewInput(r, inputResult{Status: statusWaiting}), nil
}

func (s *Service) pageOf(r inputRequest) string {
	if r.Action != nil {
		return s.PublicURL + confirmPage + r.ID
	}
	return s.PublicURL + inputPage + r.ID
}

// The user's side.

// ActionID is an operation the user confirms. Its schema lists them all, so
// the console fails to build when one has no words.
type ActionID string

// Schema implements huma.SchemaProvider.
func (ActionID) Schema(huma.Registry) *huma.Schema {
	s := &huma.Schema{Type: huma.TypeString}
	for id, use := range httpapi.AgentOperations {
		if use.Mode == httpapi.AgentConfirm || id == "applyChanges" {
			s.Enum = append(s.Enum, id)
		}
	}
	slices.SortFunc(s.Enum, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
	return s
}

// AgentActionPath selects a prepared action.
type AgentActionPath struct {
	Action string `path:"action" maxLength:"64" doc:"Id of the request, from the address of the page"`
}

// AgentActionSecret is a secret the user enters to confirm.
type AgentActionSecret struct {
	Name     string `json:"name" doc:"Path into the body, e.g. password"`
	For      string `json:"for,omitempty" doc:"What it belongs to, when there are several"`
	Kind     string `json:"kind" enum:"text,file" doc:"file: base64 of a file the user picks"`
	Required bool   `json:"required"`
}

// AgentActionResult is a part of the result that only the user sees.
type AgentActionResult struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Secret   bool   `json:"secret" doc:"The agent does not get it"`
	FileName string `json:"file_name,omitempty" doc:"Set when value is base64 of a file to download"`
}

// AgentActionOutput is what the page shows.
type AgentActionOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Agent     string              `json:"agent" doc:"Name of the agent that asks"`
		Org       string              `json:"org" doc:"Organization slug"`
		OrgName   string              `json:"org_name"`
		Operation ActionID            `json:"operation"`
		Fields    []AgentActionField  `json:"fields"`
		Secrets   []AgentActionSecret `json:"secrets"`
		Hides     bool                `json:"hides" doc:"The result holds a secret that the page will show once"`
		Status    string              `json:"status" enum:"waiting,done,waiting_approval,declined,expired"`
		Approval  *int                `json:"approval,omitempty" doc:"Number of the approval request that holds the change"`
		ExpiresAt time.Time           `json:"expires_at"`
		Results   []AgentActionResult `json:"results,omitempty" doc:"Only in the answer to confirmAgentAction, once"`
	}
}

func (s *Service) pending(ctx context.Context, id string) (inputRequest, inputResult, *caller, action, error) {
	r, res, c, err := s.forUser(ctx, id)
	if err != nil {
		return r, res, nil, action{}, err
	}
	if r.Action == nil {
		return r, res, nil, action{}, apierr.New(http.StatusNotFound, CodeInputNotFound, "no such request")
	}
	a := s.catalog()[r.Action.Op]
	if prob := httpapi.AgentCovers(a.use, c.p.Agent); a.op == nil || prob != nil {
		return r, res, nil, a, gone(CodeInputExpired)
	}
	return r, res, c, a, nil
}

func (s *Service) actionView(ctx context.Context, in *AgentActionPath) (*AgentActionOutput, error) {
	r, res, c, a, err := s.pending(ctx, in.Action)
	if err != nil {
		return nil, err
	}
	return s.showAction(r, res, c, a), nil
}

func (s *Service) showAction(r inputRequest, res inputResult, c *caller, a action) *AgentActionOutput {
	out := &AgentActionOutput{CacheControl: "no-store"}
	b := &out.Body
	b.Agent, b.Org, b.OrgName, b.Operation, b.Fields = r.Agent, c.grant.OrgSlug, r.OrgName, ActionID(a.id), r.Action.Fields
	b.Secrets, b.Hides = s.secretsOf(r, a), len(a.use.Hides) > 0
	b.Status, b.Approval, b.ExpiresAt = res.Status, res.Approval, r.ExpiresAt
	if b.Status == statusRejected {
		b.Status = statusDeclined
	}
	return out
}

// secretsOf lists the secrets a prepared call can take.
func (s *Service) secretsOf(r inputRequest, a action) []AgentActionSecret {
	out := []AgentActionSecret{}
	for _, f := range a.use.Secrets {
		schema, required := s.fieldOf(a.body(), strings.Split(f, "."))
		for _, at := range places(r.Action.Body, f, false) {
			x := AgentActionSecret{Name: at, Kind: "text", Required: required}
			if schema != nil && schema.ContentEncoding == "base64" {
				x.Kind = "file"
			}
			if parent, _ := walk(r.Action.Body, at); strings.Contains(at, "[") {
				x.For, _ = parent["url"].(string)
			}
			out = append(out, x)
		}
	}
	return out
}

// fieldOf is the schema of a field of a body, and whether it must be given.
func (s *Service) fieldOf(schema *huma.Schema, path []string) (*huma.Schema, bool) {
	for i, step := range path {
		if schema != nil && schema.Ref != "" {
			schema = s.Spec().Components.Schemas.SchemaFromRef(schema.Ref)
		}
		if schema == nil {
			return nil, false
		}
		name, each := strings.CutSuffix(step, "[]")
		next := schema.Properties[name]
		if i == len(path)-1 {
			return next, slices.Contains(schema.Required, name)
		}
		if each && next != nil {
			next = next.Items
		}
		schema = next
	}
	return nil, false
}

// ConfirmAgentActionInput carries the secrets of a call.
type ConfirmAgentActionInput struct {
	AgentActionPath
	Session  string `cookie:"envark_session" doc:"The call runs with the login of the user"`
	Language string `header:"Accept-Language"`
	Body     struct {
		Secrets map[string]string `json:"secrets,omitempty" doc:"By name, as getAgentAction lists them; leave out the ones not given"`
	}
}

func (s *Service) confirmAction(ctx context.Context, in *ConfirmAgentActionInput) (*AgentActionOutput, error) {
	r, res, c, a, err := s.pending(ctx, in.Action)
	if err != nil {
		return nil, err
	}
	if err := open(res); err != nil {
		return nil, err
	}
	body := r.Action.Body
	for i, x := range s.secretsOf(r, a) {
		v := in.Body.Secrets[x.Name]
		delete(in.Body.Secrets, x.Name)
		if v == "" {
			if x.Required {
				return nil, apierr.Invalid(apierr.Field(fmt.Sprintf("body.secrets[%d]", i), "required", "a value is required"))
			}
			continue
		}
		put(body, x.Name, v)
	}
	if len(in.Body.Secrets) > 0 {
		return nil, apierr.Invalid(apierr.Field("body.secrets", "unknown", "the call takes no such secret"))
	}
	unlock, err := s.lockInput(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	// Someone may have answered between reading and locking.
	if _, res, err = s.loadInput(ctx, r.ID); err != nil {
		return nil, apierr.Internal(err)
	}
	if err := open(res); err != nil {
		return nil, err
	}
	// Once started, the call finishes and the agent learns of it, even if
	// the browser goes away.
	ctx = context.WithoutCancel(ctx)
	v, err := s.runAsUser(ctx, in, c, a, r.Action.Path, body)
	if err != nil {
		return nil, err
	}
	res = inputResult{Status: statusDone, Result: c.narrow(withhold(v, a.use.Hides))}
	if b := mustJSON(res.Result); len(b) > maxKeptResult {
		res.Result = map[string]any{"omitted": "the result is too long; read what changed with the reading tools"}
	}
	if n := approvalOf(v); n != nil {
		res.Status, res.Approval = statusApproval, n
	}
	if err := s.keepResult(ctx, r, res); err != nil {
		return nil, err
	}
	out := s.showAction(r, res, c, a)
	if len(a.use.Hides) > 0 {
		out.Body.Results = s.resultsOf(a, v)
	}
	return out, nil
}

// runAsUser runs a prepared call as the user would from the console. Its
// refusals are for them, such as being asked to prove who they are; the
// request stays open then.
func (s *Service) runAsUser(ctx context.Context, in *ConfirmAgentActionInput, c *caller, a action, path string, body map[string]any) (any, error) {
	var content io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		content = bytes.NewReader(b)
	}
	ctx = context.WithValue(ctx, chi.RouteCtxKey, (*chi.Context)(nil))
	req, err := http.NewRequestWithContext(httpapi.WithVia(ctx, c.grant.ClientName), a.op.Method, httpapi.Prefix+path, content)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	req.RemoteAddr = net.JoinHostPort(c.ip, "0")
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: in.Session})
	req.Header.Set("Accept-Language", in.Language)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp := &response{header: http.Header{}}
	s.API.ServeHTTP(resp, req)
	if resp.status >= 400 {
		var p apierr.Problem
		if err := json.Unmarshal(resp.body.Bytes(), &p); err != nil || p.Code == "" {
			p = apierr.Problem{Code: apierr.DefaultCode(resp.status)}
		}
		p.Status = resp.status
		return nil, &p
	}
	if resp.body.Len() == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(resp.body.Bytes(), &v); err != nil {
		return nil, apierr.Internal(err)
	}
	return v, nil
}

// withhold returns a result without the given fields.
func withhold(v any, fields []string) any {
	m, ok := cloneJSON(v).(map[string]any)
	if !ok {
		return v
	}
	for _, f := range fields {
		if parent, name := walk(m, f); parent != nil {
			delete(parent, name)
		}
	}
	return m
}

// resultsOf picks what only the page shows.
func (s *Service) resultsOf(a action, v any) []AgentActionResult {
	m, _ := v.(map[string]any)
	var out []AgentActionResult
	for i, f := range slices.Concat(a.use.Shows, a.use.Hides) {
		value, ok := get(m, f)
		if items, list := value.([]any); list {
			lines := make([]string, len(items))
			for i, x := range items {
				lines[i] = strings.TrimSpace(plainValue(x))
			}
			value = strings.Join(lines, "\n")
		}
		if !ok || value == nil || value == "" {
			continue
		}
		r := AgentActionResult{Name: f, Value: plainValue(value), Secret: i >= len(a.use.Shows)}
		if f == "content" {
			r.FileName, _ = m["file_name"].(string)
		}
		out = append(out, r)
	}
	return out
}

func (s *Service) declineAction(ctx context.Context, in *AgentActionPath) (*AgentActionOutput, error) {
	r, res, c, a, err := s.pending(ctx, in.Action)
	if err != nil {
		return nil, err
	}
	if err := open(res); err != nil {
		return nil, err
	}
	unlock, err := s.lockInput(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	res = inputResult{Status: statusDeclined}
	if err := s.keepResult(ctx, r, res); err != nil {
		return nil, err
	}
	c.record(ctx, audit.Event{
		Action: audit.ActionAgentDecline, ResourceType: "agent", Resource: r.Agent, Result: audit.ResultDenied,
		Detail: map[string]any{"operation": a.id},
	})
	return s.showAction(r, res, c, a), nil
}

// keepResult answers a request, once.
func (s *Service) keepResult(ctx context.Context, r inputRequest, res inputResult) error {
	first, err := s.Redis.SetNX(ctx, inputResultOf(r.ID), mustJSON(res), inputTTL+inputKeep).Result()
	if err != nil {
		return apierr.Internal(err)
	}
	if !first {
		return apierr.Conflict(CodeInputAnswered, "the request was answered already")
	}
	return nil
}
