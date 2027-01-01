package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// States of a request for values.
const (
	statusWaiting  = "waiting"
	statusFilled   = "filled"
	statusApproval = "waiting_approval"
	statusRejected = "rejected"
	// statusDone: what the user confirmed, or the agent ran itself, is done.
	statusDone     = "done"
	statusDeclined = "declined"
	statusExpired  = "expired"
)

// Error codes of the page for entering values.
const (
	CodeInputNotFound = "agent_input_not_found"
	// CodeInputOtherUser: another user authorized the agent.
	CodeInputOtherUser = "agent_input_other_user"
	CodeInputExpired   = "agent_input_expired"
	CodeInputAnswered  = "agent_input_answered"
	// CodeInputBusy: the values are being saved already.
	CodeInputBusy = "agent_input_busy"
)

// maxInputKeys caps the keys of one request.
const maxInputKeys = 30

// inputRequest is a request for values, kept in Redis. It never holds one.
type inputRequest struct {
	ID      string     `json:"id"`
	GrantID uuid.UUID  `json:"grant_id"`
	UserID  uuid.UUID  `json:"user_id"`
	Agent   string     `json:"agent"`
	OrgName string     `json:"org_name"`
	Project string     `json:"project"`
	Env     string     `json:"env"`
	Keys    []inputKey `json:"keys"`
	Note    string     `json:"note,omitempty"`
	// Action is set when the user is to confirm a call instead (confirm.go).
	Action    *pendingAction `json:"action,omitempty"`
	ExpiresAt time.Time      `json:"expires_at"`
}

type inputKey struct {
	Folder string `json:"folder,omitempty" jsonschema:"folder of the key; the top level / when omitted"`
	Key    string `json:"key" jsonschema:"letters, digits and underscores, e.g. STRIPE_SECRET_KEY"`
}

// inputResult is how the user answered.
type inputResult struct {
	Status   string `json:"status"`
	Approval *int   `json:"approval,omitempty"`
	// Result is what the agent learns of a confirmed call.
	Result any `json:"result,omitempty"`
}

// The id is no credential: whoever opens the page must log in as the user
// who authorized the agent.
func inputKeyOf(id string) string    { return "envark:agent-input:" + id }
func inputResultOf(id string) string { return "envark:agent-input-result:" + id }
func inputLockOf(id string) string   { return "envark:agent-input-lock:" + id }

func (s *Service) loadInput(ctx context.Context, id string) (inputRequest, inputResult, error) {
	var (
		r   inputRequest
		res inputResult
	)
	vals, err := s.Redis.MGet(ctx, inputKeyOf(id), inputResultOf(id)).Result()
	if err != nil {
		return r, res, err
	}
	raw, ok := vals[0].(string)
	if !ok {
		return r, res, redis.Nil
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return r, res, err
	}
	if raw, ok := vals[1].(string); ok {
		return r, res, json.Unmarshal([]byte(raw), &res)
	}
	res.Status = statusWaiting
	if !time.Now().Before(r.ExpiresAt) {
		res.Status = statusExpired
	}
	return r, res, nil
}

// The agent's side.

type requestValuesIn struct {
	inEnvironment
	Keys []inputKey `json:"keys" jsonschema:"1 to 30 keys; existing ones get a new value, others are created"`
	Note string     `json:"note,omitempty" jsonschema:"what the values are for and where the user finds them; shown on the page"`
}

type inputOut struct {
	RequestID string `json:"request_id,omitempty" jsonschema:"for get_input_status"`
	Status    string `json:"status" jsonschema:"done, waiting, filled, waiting_approval, rejected, declined or expired"`
	// Result is set once an action ran.
	Result any `json:"result,omitempty" jsonschema:"what the action returned, without secrets"`
	// URL is set while the user has to answer.
	URL             string     `json:"url,omitempty" jsonschema:"page where the user enters the values or confirms; only the user you act for can open it"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	ApprovalRequest *int       `json:"approval_request,omitempty"`
	Next            string     `json:"next,omitempty" jsonschema:"what to do now"`
}

// opensLinks reports whether the client can show the user a link and call
// again afterwards (elicitation in URL mode). It takes the protocol of
// 2026-07-28: with older ones the server would have to call the client.
func opensLinks(req *mcp.CallToolRequest) bool {
	caps := req.ClientCapabilities()
	return req.ProtocolVersion() >= "2026-07-28" && caps != nil && caps.Elicitation != nil && caps.Elicitation.URL != nil
}

// openPage names the elicitation in a result and the client's answer to it.
const openPage = "open_page"

func (c *caller) requestValues(ctx context.Context, req *mcp.CallToolRequest, in requestValuesIn) (*mcp.CallToolResult, inputOut, error) {
	// The client calls again with the state once the user was shown the link.
	if id := req.Params.RequestState; id != "" {
		return c.afterPage(ctx, id, req.Params.InputResponses)
	}
	r, err := c.newInput(ctx, in)
	if err != nil {
		return nil, inputOut{}, err
	}
	return c.sendPage(req, r, fmt.Sprintf("Enter the values of %s for %s/%s in EnvArk.", keyNames(r.Keys), r.Project, r.Env))
}

func keyNames(keys []inputKey) string {
	if len(keys) > 3 {
		return fmt.Sprintf("%d keys", len(keys))
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.Key
	}
	return strings.Join(names, ", ")
}

// afterPage answers the call made after the user was shown the link. They
// agreed to open it and may still be typing, so this waits a while.
func (c *caller) afterPage(ctx context.Context, id string, answers mcp.InputResponseMap) (*mcp.CallToolResult, inputOut, error) {
	if a, ok := answers[openPage].(*mcp.ElicitResult); ok && a.Action != "accept" {
		return nil, inputOut{}, refuse("declined", "the user did not open the page; ask them how to go on")
	}
	deadline := time.Now().Add(c.s.inputWait)
	for {
		r, res, err := c.ownInput(ctx, id)
		if err != nil {
			return nil, inputOut{}, err
		}
		if res.Status != statusWaiting {
			return nil, c.viewInput(r, res), nil
		}
		if !time.Now().Before(deadline) {
			return nil, inputOut{}, refuse("not_filled_yet", fmt.Sprintf(
				"the user has not answered on the page yet. Wait for them to say they are done, then call get_input_status with request_id %s. The page stays open until %s", id, r.ExpiresAt.UTC().Format(time.RFC3339)))
		}
		select {
		case <-ctx.Done():
			return nil, inputOut{}, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// newInput checks what is asked for now, so that the user is not sent to a
// page that cannot be saved.
func (c *caller) newInput(ctx context.Context, in requestValuesIn) (inputRequest, error) {
	var r inputRequest
	if len(in.Keys) == 0 || len(in.Keys) > maxInputKeys {
		return r, refuse(apierr.CodeValidation, fmt.Sprintf("name 1 to %d keys", maxInputKeys))
	}
	v, err := c.environment(ctx, in.Project, in.Environment)
	if err != nil {
		return r, err
	}
	org, err := c.s.DB.GetOrgBySlug(ctx, c.grant.OrgSlug)
	if err != nil {
		return r, err
	}
	acc, err := c.s.Access.ForPrincipal(ctx, org, c.p)
	if err != nil {
		var p *apierr.Problem
		if errors.As(err, &p) {
			return r, describe(p)
		}
		return r, err
	}
	folders := map[string]bool{"/": true}
	for _, f := range v.Folders {
		folders[f.Path] = true
	}
	seen := map[inputKey]bool{}
	for i := range in.Keys {
		k := &in.Keys[i]
		if k.Folder == "" {
			k.Folder = "/"
		}
		name := strings.TrimSuffix(k.Folder, "/") + "/" + k.Key
		switch {
		case !policy.ValidKey(k.Key):
			return r, refuse("invalid_key", fmt.Sprintf("%q: letters, digits and underscores, not starting with a digit", k.Key))
		case seen[*k]:
			return r, refuse("duplicate", name+" is named twice")
		case !folders[k.Folder]:
			return r, refuse(apierr.CodeFolderNotFound, fmt.Sprintf("no folder %q; create_folder adds one", k.Folder))
		case !acc.Paths.Can(c.projects[in.Project], in.Environment, k.Folder, k.Key, policy.ActionWrite):
			return r, refuse(apierr.CodeForbidden, "the user may not write "+name)
		}
		seen[*k] = true
		for _, e := range v.Secrets {
			if e.Folder != k.Folder || e.Key != k.Key {
				continue
			}
			if e.Rotated {
				return r, refuse(apierr.CodeSecretRotated, "automatic rotation sets the value of "+name)
			}
			if e.ValueType == "file" {
				return r, refuse("file_value", name+" holds a file; the user uploads a new one in the EnvArk console")
			}
		}
	}
	r = inputRequest{
		ID: newSecret("")[:22], GrantID: c.grant.ID, UserID: c.p.UserID, Agent: c.grant.ClientName, OrgName: c.grant.OrgName,
		Project: in.Project, Env: in.Environment, Keys: in.Keys, Note: cleanText(in.Note, 300), ExpiresAt: expiresIn(),
	}
	return r, c.s.putJSON(ctx, inputKeyOf(r.ID), r, inputTTL+inputKeep)
}

// ownInput finds a request this authorization made.
func (c *caller) ownInput(ctx context.Context, id string) (inputRequest, inputResult, error) {
	r, res, err := c.s.loadInput(ctx, id)
	if errors.Is(err, redis.Nil) || (err == nil && r.GrantID != c.grant.ID) {
		return r, res, refuse(apierr.CodeNotFound, "no such request; start again")
	}
	c.void(r, &res)
	return r, res, err
}

type inputStatusIn struct {
	RequestID string `json:"request_id"`
}

func (c *caller) inputStatus(ctx context.Context, in inputStatusIn) (inputOut, error) {
	r, res, err := c.ownInput(ctx, in.RequestID)
	if err != nil {
		return inputOut{}, err
	}
	// What became of the approval request decides from here on.
	if res.Status == statusApproval && res.Approval != nil {
		v, err := c.approval(ctx, *res.Approval)
		if err != nil {
			return inputOut{}, err
		}
		switch v.Status {
		case "approved":
			res.Status = statusFilled
			if r.Action != nil {
				res.Status = statusDone
			}
		case "rejected", "withdrawn", "expired", "failed":
			res.Status = statusRejected
		}
	}
	return c.viewInput(r, res), nil
}

func (c *caller) viewInput(r inputRequest, res inputResult) inputOut {
	out := inputOut{RequestID: r.ID, Status: res.Status, ApprovalRequest: res.Approval, Result: res.Result}
	switch res.Status {
	case statusWaiting:
		out.URL, out.ExpiresAt = c.s.pageOf(r), &r.ExpiresAt
		out.Next = "Give the user this link and wait for them to say they are done, then call get_input_status."
	case statusApproval:
		out.Next = "A person has to approve this in EnvArk before it takes effect."
	case statusExpired:
		out.Next = "Nothing was done. Start again if it is still needed."
	case statusDeclined:
		out.Next = "The user refused. Nothing was done; ask them how to go on."
	}
	return out
}

// The user's side.

// AgentInputPath selects a request for values.
type AgentInputPath struct {
	Input string `path:"input" maxLength:"64" doc:"Id of the request, from the address of the page"`
}

// AgentInputKey is one key to fill in.
type AgentInputKey struct {
	Folder    string `json:"folder"`
	Key       string `json:"key"`
	Exists    bool   `json:"exists" doc:"The key has a value, which saving replaces"`
	Multiline bool   `json:"multiline" doc:"The current value has several lines"`
}

// AgentInputOutput is what the page shows.
type AgentInputOutput struct {
	Body struct {
		Agent       string          `json:"agent" doc:"Name of the agent that asks"`
		Org         string          `json:"org" doc:"Organization slug"`
		OrgName     string          `json:"org_name"`
		Project     string          `json:"project"`
		Environment string          `json:"environment"`
		Color       string          `json:"color,omitempty" doc:"Color of the environment"`
		Protected   bool            `json:"protected" doc:"Saving hands the change in for approval"`
		Note        string          `json:"note,omitempty" doc:"What the agent says the values are for"`
		Keys        []AgentInputKey `json:"keys"`
		Status      string          `json:"status" enum:"waiting,filled,waiting_approval,declined,expired"`
		Approval    *int            `json:"approval,omitempty" doc:"Number of the approval request that holds the change"`
		ExpiresAt   time.Time       `json:"expires_at"`
	}
}

// forUser finds a request for the logged-in user, with the authorization it
// was made under.
func (s *Service) forUser(ctx context.Context, id string) (inputRequest, inputResult, *caller, error) {
	on, err := s.on(ctx)
	if err != nil {
		return inputRequest{}, inputResult{}, nil, apierr.Internal(err)
	}
	if !on {
		return inputRequest{}, inputResult{}, nil, apierr.Conflict(CodeMCPOff, "the MCP endpoint is turned off")
	}
	r, res, err := s.loadInput(ctx, id)
	if errors.Is(err, redis.Nil) {
		return r, res, nil, apierr.New(http.StatusNotFound, CodeInputNotFound, "no such request")
	}
	if err != nil {
		return r, res, nil, apierr.Internal(err)
	}
	if r.UserID != auth.FromContext(ctx).UserID {
		return r, res, nil, apierr.New(http.StatusForbidden, CodeInputOtherUser, "log in as the user who authorized the agent")
	}
	c, err := s.callerOf(ctx, r.GrantID, audit.ClientIP(ctx))
	if errors.Is(err, errBadToken) {
		return r, res, nil, gone(CodeInputExpired)
	}
	if err != nil {
		return r, res, nil, apierr.Internal(err)
	}
	c.void(r, &res)
	return r, res, c, nil
}

// void ends a request made before the user took something away from the
// authorization: it may be about just that.
func (c *caller) void(r inputRequest, res *inputResult) {
	if at := c.grant.NarrowedAt; res.Status == statusWaiting && at != nil && r.ExpiresAt.Add(-inputTTL).Before(*at) {
		res.Status = statusExpired
	}
}

// forValues is forUser for a request for values.
func (s *Service) forValues(ctx context.Context, id string) (inputRequest, inputResult, *caller, error) {
	r, res, c, err := s.forUser(ctx, id)
	if err == nil && r.Action != nil {
		err = apierr.New(http.StatusNotFound, CodeInputNotFound, "no such request")
	}
	return r, res, c, err
}

func (s *Service) inputView(ctx context.Context, in *AgentInputPath) (*AgentInputOutput, error) {
	r, res, c, err := s.forValues(ctx, in.Input)
	if err != nil {
		return nil, err
	}
	return s.showInput(ctx, r, res, c)
}

func (s *Service) showInput(ctx context.Context, r inputRequest, res inputResult, c *caller) (*AgentInputOutput, error) {
	out := &AgentInputOutput{}
	b := &out.Body
	b.Agent, b.Org, b.OrgName, b.Project, b.Environment, b.Note = r.Agent, c.grant.OrgSlug, r.OrgName, r.Project, r.Env, r.Note
	b.Status, b.Approval, b.ExpiresAt = res.Status, res.Approval, r.ExpiresAt
	b.Keys = make([]AgentInputKey, len(r.Keys))
	for i, k := range r.Keys {
		b.Keys[i] = AgentInputKey{Folder: k.Folder, Key: k.Key}
	}
	if res.Status != statusWaiting {
		return out, nil
	}
	var v struct {
		environmentView
		Environment struct {
			Color     string `json:"color"`
			Protected bool   `json:"protected"`
		} `json:"environment"`
	}
	if err := c.api(ctx, http.MethodGet, c.at("projects", r.Project, "environments", r.Env), nil, &v); err != nil {
		return nil, problemOf(err)
	}
	b.Color, b.Protected = v.Environment.Color, v.Environment.Protected
	for i, k := range r.Keys {
		for _, e := range v.Secrets {
			if e.Folder == k.Folder && e.Key == k.Key {
				b.Keys[i].Exists, b.Keys[i].Multiline = true, e.ValueType == "multiline"
			}
		}
	}
	return out, nil
}

// problemOf turns what an agent would be told into the answer to the page.
func problemOf(err error) error {
	var e *toolError
	if !errors.As(err, &e) {
		return apierr.Internal(err)
	}
	status := http.StatusConflict
	switch e.code {
	case apierr.CodeInternal:
		status = http.StatusInternalServerError
	case apierr.CodeForbidden:
		status = http.StatusForbidden
	case apierr.CodeNotFound:
		status = http.StatusNotFound
	}
	return apierr.New(status, e.code, e.detail)
}

// FillAgentInput carries the values, in the order of the keys.
type FillAgentInput struct {
	AgentInputPath
	Body struct {
		Values []string `json:"values" minItems:"1" maxItems:"30" doc:"One value per key, in the order getAgentInput lists them; none may be empty"`
	}
}

func (s *Service) fillInput(ctx context.Context, in *FillAgentInput) (*AgentInputOutput, error) {
	r, res, c, err := s.forValues(ctx, in.Input)
	if err != nil {
		return nil, err
	}
	if err := open(res); err != nil {
		return nil, err
	}
	if len(in.Body.Values) != len(r.Keys) {
		return nil, apierr.Invalid(apierr.Field("body.values", "required", "give one value per key"))
	}
	for i, v := range in.Body.Values {
		if v == "" {
			return nil, apierr.Invalid(apierr.Field("body.values["+strconv.Itoa(i)+"]", "required", "a value is required"))
		}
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
	v, err := c.environment(ctx, r.Project, r.Env)
	if err != nil {
		return nil, problemOf(err)
	}
	changes := make([]map[string]any, len(r.Keys))
	for i, k := range r.Keys {
		value := in.Body.Values[i]
		kind := "text"
		if strings.ContainsAny(value, "\r\n") {
			kind = "multiline"
		}
		changes[i] = map[string]any{"op": "create", "folder": k.Folder, "key": k.Key, "value_type": kind, "value": value}
		for _, e := range v.Secrets {
			if e.Folder == k.Folder && e.Key == k.Key {
				if e.ValueType == "multiline" {
					kind = "multiline"
				}
				changes[i] = map[string]any{"op": "update", "secret_id": e.ID, "expected_version": e.Version, "value_type": kind, "value": value}
			}
		}
	}
	done, err := c.apply(ctx, inEnvironment{inProject{r.Project}, r.Env}, r.Note, changes)
	if err != nil {
		return nil, problemOf(err)
	}
	res = inputResult{Status: statusFilled}
	if done.ApprovalRequest != nil {
		res = inputResult{Status: statusApproval, Approval: done.ApprovalRequest}
	}
	return s.answerInput(ctx, r, res, c)
}

func (s *Service) declineInput(ctx context.Context, in *AgentInputPath) (*AgentInputOutput, error) {
	r, res, c, err := s.forValues(ctx, in.Input)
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
	return s.answerInput(ctx, r, inputResult{Status: statusDeclined}, c)
}

// open refuses answering a request twice or too late.
func open(res inputResult) error {
	switch res.Status {
	case statusWaiting:
		return nil
	case statusExpired:
		return gone(CodeInputExpired)
	}
	return apierr.Conflict(CodeInputAnswered, "the request was answered already")
}

// lockInput keeps two answers from being saved at the same time.
func (s *Service) lockInput(ctx context.Context, id string) (func(), error) {
	ok, err := s.Redis.SetNX(ctx, inputLockOf(id), 1, 5*time.Minute).Result()
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if !ok {
		return nil, apierr.Conflict(CodeInputBusy, "the values are being saved")
	}
	return func() { s.Redis.Del(context.WithoutCancel(ctx), inputLockOf(id)) }, nil
}

func (s *Service) answerInput(ctx context.Context, r inputRequest, res inputResult, c *caller) (*AgentInputOutput, error) {
	// The values are saved by now: the agent must learn it even if the
	// browser went away.
	ctx = context.WithoutCancel(ctx)
	if err := s.keepResult(ctx, r, res); err != nil {
		return nil, err
	}
	keys := make([]string, len(r.Keys))
	for i, k := range r.Keys {
		keys[i] = strings.TrimSuffix(k.Folder, "/") + "/" + k.Key
	}
	result := audit.ResultSuccess
	if res.Status == statusDeclined {
		result = audit.ResultDenied
	}
	c.record(ctx, audit.Event{
		Action: audit.ActionAgentInput, ResourceType: "environment", Resource: r.Project + "/" + r.Env, Result: result,
		Detail: map[string]any{"keys": keys},
	})
	return s.showInput(ctx, r, res, c)
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
