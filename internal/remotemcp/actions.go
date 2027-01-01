package remotemcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

// Everything EnvArk can do, as actions: the operations of the REST API that
// httpapi.AgentOperations opens to agents. There are too many for a tool
// each, so an agent finds one (find_actions), reads how to call it
// (describe_action) and runs it (read_data, run_action). What the user has to
// confirm becomes a page of the console (confirm.go).

// action is one operation with how agents use it.
type action struct {
	id  string
	op  *huma.Operation
	use httpapi.AgentOperation
}

// catalog returns the actions by operation id.
func (s *Service) catalog() map[string]action {
	s.actionsOnce.Do(func() {
		s.actions = map[string]action{}
		if s.Spec == nil {
			return
		}
		for path, item := range s.Spec().Paths {
			for method, op := range map[string]*huma.Operation{
				http.MethodGet: item.Get, http.MethodPost: item.Post, http.MethodPut: item.Put, http.MethodPatch: item.Patch, http.MethodDelete: item.Delete,
			} {
				if op == nil {
					continue
				}
				use := httpapi.AgentOperations[op.OperationID]
				if use.Mode == httpapi.AgentNone {
					continue
				}
				o := *op
				o.Method, o.Path = method, strings.TrimPrefix(path, httpapi.Prefix)
				s.actions[op.OperationID] = action{id: op.OperationID, op: &o, use: use}
			}
		}
	})
	return s.actions
}

// How an action is used, as agents are told.
const (
	useRead     = "read_data"
	useRun      = "run_action"
	useConfirm  = "run_action, then the user confirms"
	useConsole  = "only the user, in the EnvArk console"
	unavailable = "not part of this authorization"
)

func (a action) how(c *caller) string {
	switch {
	case a.use.Mode == httpapi.AgentConsole:
		return useConsole
	case httpapi.AgentCovers(a.use, c.p.Agent) != nil:
		return unavailable
	case a.use.Mode == httpapi.AgentRead:
		return useRead
	case a.use.Mode == httpapi.AgentConfirm:
		return useConfirm
	}
	return useRun
}

func (a action) area() string {
	if len(a.op.Tags) == 0 {
		return ""
	}
	return a.op.Tags[0]
}

func (c *caller) addActionTools(srv *mcp.Server) {
	add(srv, reading("find_actions", "Find what EnvArk can do",
		"Searches every action of EnvArk beyond the other tools: projects, rollback, sharing, certificates, private CAs, KMS, databases, sync, members, roles, policies, machine identities, approvals, audit, backups, instance settings. Says for each how to use it. Without a query, lists all."), c.findActions)
	add(srv, reading("describe_action", "Show how to call an action",
		"Parameters and body of an action from find_actions, which fields the user enters themselves, and which results only the user sees."), c.describeAction)
	add(srv, reading("read_data", "Run a reading action",
		"Runs an action that find_actions marks read_data and returns its result."), c.readData)
}

func (c *caller) addRunTool(srv *mcp.Server) {
	mcp.AddTool(srv, writing("run_action", "Run a changing action",
		"Runs an action that find_actions marks run_action. Where the user has to confirm, nothing happens yet: you get a link to a page that shows them exactly what you prepared. Give it to the user, then call get_input_status.", true), c.runAction)
}

type findIn struct {
	Query string `json:"query,omitempty" jsonschema:"words such as: rollback, delete project, audit"`
	Area  string `json:"area,omitempty" jsonschema:"only this area, as listed in results"`
}

type foundAction struct {
	Action  string `json:"action"`
	Area    string `json:"area"`
	Summary string `json:"summary"`
	Use     string `json:"use"`
}

type findOut struct {
	Actions []foundAction `json:"actions"`
}

func (c *caller) findActions(_ context.Context, in findIn) (findOut, error) {
	words := strings.Fields(strings.ToLower(in.Query))
	type hit struct {
		foundAction
		score int
	}
	var hits []hit
	for id, a := range c.s.catalog() {
		if a.use.Tool || (in.Area != "" && !strings.EqualFold(in.Area, a.area())) {
			continue
		}
		name, text := strings.ToLower(id+" "+a.op.Summary), strings.ToLower(a.area()+" "+a.op.Description)
		score := 0
		for _, w := range words {
			switch {
			case strings.Contains(name, w):
				score += 3
			case strings.Contains(text, w):
				score++
			}
		}
		if len(words) > 0 && score == 0 {
			continue
		}
		hits = append(hits, hit{foundAction{Action: id, Area: a.area(), Summary: a.op.Summary, Use: a.how(c)}, score})
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return strings.Compare(a.Area+"\x00"+a.Action, b.Area+"\x00"+b.Action)
	})
	if len(words) > 0 && len(hits) > 25 {
		hits = hits[:25]
	}
	out := findOut{Actions: make([]foundAction, len(hits))}
	for i, h := range hits {
		out.Actions[i] = h.foundAction
	}
	return out, nil
}

func (c *caller) action(id string) (action, error) {
	a, ok := c.s.catalog()[id]
	if !ok || a.use.Tool {
		return a, refuse("unknown_action", "find_actions lists the actions")
	}
	return a, nil
}

type describeIn struct {
	Action string `json:"action"`
}

type parameterInfo struct {
	Name        string `json:"name"`
	Required    bool   `json:"required"`
	Description string `json:"description,omitempty"`
	Schema      any    `json:"schema"`
}

type describeOut struct {
	foundAction
	Description string          `json:"description,omitempty"`
	Why         string          `json:"why,omitempty" jsonschema:"why only the user can do it"`
	Parameters  []parameterInfo `json:"parameters"`
	Body        any             `json:"body,omitempty" jsonschema:"JSON schema of body"`
	UserEnters  []string        `json:"user_enters,omitempty" jsonschema:"fields of the body the user fills in on the page; leave them out"`
	UserSees    []string        `json:"user_sees,omitempty" jsonschema:"fields of the result shown only to the user"`
}

func (c *caller) describeAction(_ context.Context, in describeIn) (describeOut, error) {
	a, err := c.action(in.Action)
	if err != nil {
		return describeOut{}, err
	}
	out := describeOut{
		foundAction: foundAction{Action: a.id, Area: a.area(), Summary: a.op.Summary, Use: a.how(c)},
		Description: a.op.Description, Why: a.use.Why, Parameters: []parameterInfo{},
	}
	if a.use.Mode == httpapi.AgentConsole {
		return out, nil
	}
	out.UserEnters, out.UserSees = a.use.Secrets, a.use.Hides
	for _, p := range a.parameters() {
		out.Parameters = append(out.Parameters, parameterInfo{Name: p.Name, Required: p.Required, Description: p.Description, Schema: c.s.plainSchema(p.Schema)})
	}
	if s := a.body(); s != nil {
		plain := c.s.plainSchema(s)
		for _, f := range a.use.Secrets {
			dropProperty(plain, strings.Split(f, "."))
		}
		out.Body = plain
	}
	return out, nil
}

// parameters are those the agent gives: the organization is the grant's.
func (a action) parameters() []*huma.Param {
	var out []*huma.Param
	for _, p := range a.op.Parameters {
		if (p.In == "path" && p.Name != "org") || p.In == "query" {
			out = append(out, p)
		}
	}
	return out
}

func (a action) body() *huma.Schema {
	if a.op.RequestBody == nil || a.op.RequestBody.Content["application/json"] == nil {
		return nil
	}
	return a.op.RequestBody.Content["application/json"].Schema
}

// plainSchema is a schema as JSON, with references written out.
func (s *Service) plainSchema(schema *huma.Schema) any {
	b, err := json.Marshal(schema)
	if err != nil {
		panic(err) // our own schemas
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		panic(err)
	}
	return s.inline(v, 0)
}

func (s *Service) inline(v any, depth int) any {
	switch v := v.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok && depth < 12 {
			if target := s.Spec().Components.Schemas.SchemaFromRef(ref); target != nil {
				b, _ := json.Marshal(target)
				var t any
				_ = json.Unmarshal(b, &t)
				return s.inline(t, depth+1)
			}
		}
		if props, ok := v["properties"].(map[string]any); ok {
			delete(props, "$schema")
		}
		for k, x := range v {
			v[k] = s.inline(x, depth)
		}
	case []any:
		for i, x := range v {
			v[i] = s.inline(x, depth)
		}
	}
	return v
}

// dropProperty removes the field at path, as in "hooks[].secret", from a
// plain schema.
func dropProperty(schema any, path []string) {
	m, _ := schema.(map[string]any)
	props, _ := m["properties"].(map[string]any)
	name, each := strings.CutSuffix(path[0], "[]")
	if len(path) > 1 {
		next := props[name]
		if each {
			next, _ = next.(map[string]any)["items"]
		}
		dropProperty(next, path[1:])
		return
	}
	delete(props, name)
	if req, ok := m["required"].([]any); ok {
		m["required"] = slices.DeleteFunc(req, func(x any) bool { return x == name })
	}
}

type actionIn struct {
	Action     string         `json:"action" jsonschema:"name from find_actions"`
	Parameters map[string]any `json:"parameters,omitempty" jsonschema:"as describe_action lists them"`
	Body       map[string]any `json:"body,omitempty" jsonschema:"as describe_action describes it, without the fields the user enters"`
}

type readOut struct {
	Result any `json:"result"`
}

func (c *caller) readData(ctx context.Context, in actionIn) (readOut, error) {
	a, err := c.action(in.Action)
	if err != nil {
		return readOut{}, err
	}
	if a.use.Mode != httpapi.AgentRead {
		return readOut{}, c.misuse(a, "this action is not for read_data")
	}
	p, err := c.prepare(a, in)
	if err != nil {
		return readOut{}, err
	}
	v, err := c.call(ctx, p)
	return readOut{Result: v}, err
}

// misuse explains why an action cannot be run the way it was called.
func (c *caller) misuse(a action, otherwise string) error {
	if a.use.Mode == httpapi.AgentConsole {
		return refuse("console_only", a.use.Why)
	}
	return refuse("wrong_tool", otherwise+"; use "+a.how(c))
}

func (c *caller) runAction(ctx context.Context, req *mcp.CallToolRequest, in actionIn) (*mcp.CallToolResult, inputOut, error) {
	if id := req.Params.RequestState; id != "" {
		return c.afterPage(ctx, id, req.Params.InputResponses)
	}
	a, err := c.action(in.Action)
	if err != nil {
		return nil, inputOut{}, err
	}
	if a.use.Mode != httpapi.AgentChange && a.use.Mode != httpapi.AgentConfirm {
		return nil, inputOut{}, c.misuse(a, "this action is not for run_action")
	}
	p, err := c.prepare(a, in)
	if err != nil {
		return nil, inputOut{}, err
	}
	if a.use.Mode == httpapi.AgentConfirm {
		// A link to the page would tell that a project exists which the
		// user does not see.
		if project, ok := p.params["project"].(string); ok {
			if err := c.api(ctx, http.MethodGet, c.at("projects", project), nil, nil); err != nil {
				return nil, inputOut{}, err
			}
		}
		r, err := c.newConfirmation(ctx, p, nil)
		if err != nil {
			return nil, inputOut{}, err
		}
		return c.sendPage(req, r, "Look at what "+c.grant.ClientName+" prepared in EnvArk, and confirm or refuse it: "+a.op.Summary+".")
	}
	v, err := c.call(ctx, p)
	if err != nil {
		return nil, inputOut{}, err
	}
	out := inputOut{Status: statusDone, Result: v}
	if n := approvalOf(v); n != nil {
		out = c.viewInput(inputRequest{}, inputResult{Status: statusApproval, Approval: n})
		out.Result = v
	}
	return nil, out, nil
}

// prepared is a call of an action that was checked against the schema and
// the authorization.
type prepared struct {
	action
	path   string
	params map[string]any
	body   map[string]any
}

// prepare checks a call. The operation itself checks again what it is given
// and what the user may do.
func (c *caller) prepare(a action, in actionIn) (prepared, error) {
	p := prepared{action: a, path: strings.Replace(a.op.Path, "{org}", url.PathEscape(c.grant.OrgSlug), 1), params: map[string]any{}}
	if prob := httpapi.AgentCovers(a.use, c.p.Agent); prob != nil {
		return p, refuse(prob.Code, prob.Detail)
	}
	given := maps.Clone(in.Parameters)
	query := url.Values{}
	for _, param := range a.parameters() {
		v, ok := given[param.Name]
		delete(given, param.Name)
		if !ok || v == nil {
			if param.Required {
				return p, refuse(apierr.CodeValidation, "parameter "+param.Name+" is required")
			}
			continue
		}
		if err := c.s.check("parameters."+param.Name, param.Schema, v); err != nil {
			return p, err
		}
		p.params[param.Name] = v
		if param.In == "query" {
			query.Set(param.Name, plainValue(v))
			continue
		}
		s := plainValue(v)
		if s == "" || s == "." || s == ".." {
			return p, refuse(apierr.CodeValidation, "parameter "+param.Name+" is empty or not a name")
		}
		p.path = strings.Replace(p.path, "{"+param.Name+"}", url.PathEscape(s), 1)
	}
	for name := range given {
		return p, refuse(apierr.CodeValidation, fmt.Sprintf("no parameter %q; see describe_action", name))
	}
	if len(query) > 0 {
		p.path += "?" + query.Encode()
	}
	schema := a.body()
	if schema == nil {
		if len(in.Body) > 0 {
			return p, refuse(apierr.CodeValidation, "this action takes no body")
		}
		return p, c.within(p)
	}
	p.body = map[string]any{}
	if in.Body != nil {
		p.body = cloneJSON(in.Body).(map[string]any)
	}
	for _, f := range a.use.Secrets {
		if len(places(p.body, f, true)) > 0 {
			return p, refuse("user_enters_this", f+" is a secret: leave it out, the user enters it on the page. If you know it, it was exposed in this conversation; tell the user")
		}
	}
	// Secrets that are missing must not fail the check.
	probe := cloneJSON(p.body).(map[string]any)
	for _, f := range a.use.Secrets {
		for _, at := range places(probe, f, false) {
			put(probe, at, "xxxxxxxxxxxx")
		}
	}
	if err := c.s.check("body", schema, probe); err != nil {
		return p, err
	}
	if c.s.has(schema, "note") {
		note, _ := p.body["note"].(string)
		p.body["note"] = c.noteOf(note)
	}
	return p, c.within(p)
}

// check validates v against a schema of the REST API.
func (s *Service) check(at string, schema *huma.Schema, v any) error {
	res := &huma.ValidateResult{}
	huma.Validate(s.Spec().Components.Schemas, schema, huma.NewPathBuffer([]byte(at), len(at)), huma.ModeWriteToServer, v, res)
	if len(res.Errors) == 0 {
		return nil
	}
	var all []string
	for _, err := range res.Errors {
		text := err.Error()
		if d, ok := err.(*huma.ErrorDetail); ok {
			text = d.Location + ": " + d.Message
		}
		all = append(all, text)
	}
	return refuse(apierr.CodeValidation, strings.Join(all, "; "))
}

// has reports whether a body has a field of its own called name.
func (s *Service) has(schema *huma.Schema, name string) bool {
	if schema.Ref != "" {
		schema = s.Spec().Components.Schemas.SchemaFromRef(schema.Ref)
	}
	return schema != nil && schema.Properties[name] != nil
}

// within refuses a call about projects or environments outside the grant.
// Operations narrow what an agent calls itself as well; what the user
// confirms runs with their own login, so this is where the grant holds.
func (c *caller) within(p prepared) error {
	text := func(from map[string]any, name string) string { s, _ := from[name].(string); return s }
	project, env := text(p.params, "project"), text(p.params, "env")
	if project == "" {
		project = text(p.body, "project")
	}
	if env == "" {
		env = text(p.params, "environment")
	}
	if env == "" {
		env = text(p.body, "environment")
	}
	missing := refuse(apierr.CodeNotFound, "no such project or environment, or not part of this authorization (see get_authorization)")
	if project == "" {
		return nil
	}
	id, ok := c.projects[project]
	if !ok || (env != "" && !c.p.Agent.AllowsEnv(id, env)) {
		return missing
	}
	if p.use.WholeProject && !c.p.Agent.AllowsAllEnvs(id) {
		return refuse(apierr.CodeForbidden, "the authorization includes only some environments of the project")
	}
	return nil
}

// call runs what the agent may run itself.
func (c *caller) call(ctx context.Context, p prepared) (any, error) {
	var body, v any
	if p.body != nil {
		body = p.body
	}
	if err := c.api(ctx, p.op.Method, p.path, body, &v); err != nil {
		return nil, err
	}
	return c.narrow(v), nil
}

// outside stands for an object of a project that is not in the grant.
var outside = map[string]any{"outside_authorization": true}

// narrow takes out of a result what is about projects or environments
// outside the grant, such as where a key's reference leads.
func (c *caller) narrow(v any) any {
	if c.p.Agent.AllProjects {
		return v
	}
	switch v := v.(type) {
	case map[string]any:
		project, _ := v["project"].(string)
		env, _ := v["environment"].(string)
		if project != "" {
			id, ok := c.projects[project]
			if !ok || (env != "" && !c.p.Agent.AllowsEnv(id, env)) {
				return outside
			}
		}
		for k, x := range v {
			if k == "ref_label" {
				delete(v, k)
				continue
			}
			v[k] = c.narrow(x)
		}
	case []any:
		out := v[:0]
		for _, x := range v {
			n := c.narrow(x)
			if m, ok := n.(map[string]any); ok && m["outside_authorization"] == true {
				continue
			}
			out = append(out, n)
		}
		return out
	}
	return v
}

// approvalOf is the number of the approval request a protected resource
// turned the change into.
func approvalOf(v any) *int {
	m, _ := v.(map[string]any)
	a, _ := m["approval"].(map[string]any)
	n, ok := a["number"].(float64)
	if !ok {
		return nil
	}
	return ptr(int(n))
}

// plainValue writes a parameter into an address.
func plainValue(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		parts := make([]string, len(v))
		for i, x := range v {
			parts[i] = plainValue(x)
		}
		return strings.Join(parts, ",")
	}
	return fmt.Sprint(v)
}

func cloneJSON(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = cloneJSON(x)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = cloneJSON(x)
		}
		return out
	}
	return v
}

// places finds where a field such as "hooks[].secret" is in body: written
// out for each element, as "hooks[0].secret". With set, only where it has a
// value.
func places(body any, field string, set bool) []string {
	name, rest, more := strings.Cut(field, ".")
	m, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	if !more {
		if v, has := m[name]; set && (!has || v == nil) {
			return nil
		}
		return []string{name}
	}
	var out []string
	if list, each := strings.CutSuffix(name, "[]"); each {
		items, _ := m[list].([]any)
		for i, x := range items {
			for _, p := range places(x, rest, set) {
				out = append(out, fmt.Sprintf("%s[%d].%s", list, i, p))
			}
		}
		return out
	}
	for _, p := range places(m[name], rest, set) {
		out = append(out, name+"."+p)
	}
	return out
}

// put sets the field at a place from places; get reads it.
func put(body map[string]any, at string, v any) {
	if parent, name := walk(body, at); parent != nil {
		parent[name] = v
	}
}

func get(body map[string]any, at string) (any, bool) {
	parent, name := walk(body, at)
	v, ok := parent[name]
	return v, ok
}

// walk leads to the object that holds the field at a place.
func walk(body map[string]any, at string) (map[string]any, string) {
	for {
		step, rest, more := strings.Cut(at, ".")
		if !more {
			return body, step
		}
		name, index, indexed := strings.Cut(strings.TrimSuffix(step, "]"), "[")
		next := body[name]
		if indexed {
			i, err := strconv.Atoi(index)
			items, _ := next.([]any)
			if err != nil || i >= len(items) {
				return nil, ""
			}
			next = items[i]
		}
		body, _ = next.(map[string]any)
		if body == nil {
			return nil, ""
		}
		at = rest
	}
}

// Changing keys: their values never pass the agent, so this takes tools of
// its own.

type deleteKeysIn struct {
	inEnvironment
	Keys []inputKey `json:"keys" jsonschema:"1 to 100 keys"`
	Note string     `json:"note,omitempty" jsonschema:"why; shown to the user and to approvers"`
}

const maxDeleteKeys = 100

func (c *caller) deleteKeys(ctx context.Context, req *mcp.CallToolRequest, in deleteKeysIn) (*mcp.CallToolResult, inputOut, error) {
	if id := req.Params.RequestState; id != "" {
		return c.afterPage(ctx, id, req.Params.InputResponses)
	}
	if len(in.Keys) == 0 || len(in.Keys) > maxDeleteKeys {
		return nil, inputOut{}, refuse(apierr.CodeValidation, fmt.Sprintf("name 1 to %d keys", maxDeleteKeys))
	}
	v, err := c.environment(ctx, in.Project, in.Environment)
	if err != nil {
		return nil, inputOut{}, err
	}
	changes, names := []any{}, []string{}
	for _, k := range in.Keys {
		e, err := v.find(k.Folder, k.Key)
		if err != nil {
			return nil, inputOut{}, err
		}
		changes = append(changes, map[string]any{"op": "delete", "secret_id": e.ID, "expected_version": e.Version})
		names = append(names, e.name())
	}
	a := c.s.catalog()["applyChanges"]
	p := prepared{
		action: a, params: map[string]any{"project": in.Project, "env": in.Environment},
		path: c.at("projects", in.Project, "environments", in.Environment, "changes"),
		body: map[string]any{"changes": changes, "note": c.noteOf(in.Note)},
	}
	r, err := c.newConfirmation(ctx, p, []AgentActionField{
		{Name: "project", Values: []string{in.Project}}, {Name: "env", Values: []string{in.Environment}},
		{Name: "delete_keys", Values: names}, {Name: "note", Values: []string{c.noteOf(in.Note)}},
	})
	if err != nil {
		return nil, inputOut{}, err
	}
	return c.sendPage(req, r, fmt.Sprintf("Confirm in EnvArk that %s may delete %d keys of %s/%s.", c.grant.ClientName, len(names), in.Project, in.Environment))
}

type renameKeyIn struct {
	inEnvironment
	Folder string `json:"folder,omitempty" jsonschema:"folder of the key; the top level / when omitted"`
	Key    string `json:"key"`
	NewKey string `json:"new_key" jsonschema:"letters, digits and underscores"`
	Note   string `json:"note,omitempty" jsonschema:"why; shown to approvers"`
}

func (c *caller) renameKey(ctx context.Context, in renameKeyIn) (changeOut, error) {
	v, err := c.environment(ctx, in.Project, in.Environment)
	if err != nil {
		return changeOut{}, err
	}
	e, err := v.find(in.Folder, in.Key)
	if err != nil {
		return changeOut{}, err
	}
	return c.apply(ctx, in.inEnvironment, in.Note, []map[string]any{{"op": "update", "secret_id": e.ID, "expected_version": e.Version, "key": in.NewKey}})
}

// expiresIn is how long the page of a new request stays open.
func expiresIn() time.Time { return time.Now().Add(inputTTL) }
