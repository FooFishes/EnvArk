package remotemcp

import (
	"context"
	"fmt"
	"github.com/FooFishes/EnvArk/internal/apierr"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxListed caps how many entries one call returns; agents narrow the
// question instead of reading thousands of names.
const maxListed = 500

func reading(name, title, desc string) *mcp.Tool {
	return &mcp.Tool{
		Name: name, Title: title, Description: desc,
		Annotations: &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}
}

type nothing struct{}

type inProject struct {
	Project string `json:"project" jsonschema:"project name, as list_projects gives it"`
}

type inEnvironment struct {
	inProject
	Environment string `json:"environment" jsonschema:"environment name"`
}

func (c *caller) addReadTools(srv *mcp.Server) {
	add(srv, reading("get_authorization", "Show what this authorization includes",
		"The user you act for, the organization, the projects and environments the user chose, whether you may write, and when the authorization ends."), c.getAuthorization)
	add(srv, reading("list_projects", "List projects",
		"Projects with their environments and how many keys each holds. Changes in a protected environment wait for approval by a person."), c.listProjects)
	add(srv, reading("list_keys", "List keys",
		"Folders and key names of an environment, with who changed each key last. Values are never included."), c.listKeys)
	add(srv, reading("search", "Search by name",
		"Projects, environments, folders, keys and certificates whose name contains the text. At most 8 of each kind."), c.search)
	add(srv, reading("compare_environments", "Compare environments",
		"Key names that some environments of a project have and others lack. Compares names, not values."), c.compare)
	add(srv, reading("list_changes", "Show change history",
		"Changes made to an environment, newest first: when, by whom and which keys. Values are never included."), c.history)
	add(srv, reading("list_certificates", "List certificates",
		"Hosted certificates, nearest expiry first. Certificate files and private keys are never included."), c.certificates)
	add(srv, reading("list_approval_requests", "List approval requests",
		"Changes the user submitted to protected environments and whether they were approved. Only a person can approve, in the EnvArk console."), c.approvalRequests)
	add(srv, reading("get_approval_request", "Show an approval request",
		"Status of one approval request and the names of the keys it changes."), c.approvalRequest)
}

type grantedProject struct {
	Project         string   `json:"project"`
	AllEnvironments bool     `json:"all_environments"`
	Environments    []string `json:"environments,omitempty" jsonschema:"set unless all_environments"`
}

type authorizationOut struct {
	User         string           `json:"user"`
	Organization string           `json:"organization"`
	CanWrite     bool             `json:"can_write"`
	CanManage    bool             `json:"can_manage" jsonschema:"includes members, permissions, audit and settings of the organization"`
	AllProjects  bool             `json:"all_projects" jsonschema:"every project the user can see, later ones included; list_projects shows them"`
	Projects     []grantedProject `json:"projects" jsonschema:"empty when all_projects"`
	ExpiresAt    time.Time        `json:"expires_at"`
}

func (c *caller) getAuthorization(context.Context, nothing) (authorizationOut, error) {
	out := authorizationOut{User: c.p.Username, Organization: c.grant.OrgName, CanWrite: c.grant.Write, CanManage: c.grant.Manage, AllProjects: c.grant.AllProjects, Projects: []grantedProject{}, ExpiresAt: c.grant.ExpiresAt}
	if out.AllProjects {
		return out, nil
	}
	for name, id := range c.projects {
		envs := c.p.Agent.Projects[id]
		out.Projects = append(out.Projects, grantedProject{Project: name, AllEnvironments: envs == nil, Environments: envs})
	}
	slices.SortFunc(out.Projects, func(a, b grantedProject) int {
		if a.Project < b.Project {
			return -1
		}
		return 1
	})
	return out, nil
}

type environmentInfo struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
	KeyCount  int    `json:"key_count"`
}

type projectInfo struct {
	Name         string            `json:"name"`
	DisplayName  string            `json:"display_name,omitempty"`
	Description  string            `json:"description,omitempty"`
	Environments []environmentInfo `json:"environments"`
}

type projectsOut struct {
	Projects []projectInfo `json:"projects"`
}

func (c *caller) listProjects(ctx context.Context, _ nothing) (projectsOut, error) {
	var out projectsOut
	err := c.api(ctx, http.MethodGet, c.at("projects"), nil, &out)
	return out, err
}

type listKeysIn struct {
	inEnvironment
	Folder string `json:"folder,omitempty" jsonschema:"only this folder, e.g. /backend; omit for every folder"`
}

type keyInfo struct {
	Folder    string    `json:"folder"`
	Key       string    `json:"key"`
	Type      string    `json:"type" jsonschema:"text, multiline or file"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by"`
	Reference string    `json:"reference,omitempty" jsonschema:"project.environment.KEY whose value this key takes"`
	Rotated   bool      `json:"rotated,omitempty" jsonschema:"automatic rotation sets the value; it cannot be changed"`
	// PendingRequest is the approval request holding a change to this key.
	PendingRequest *int `json:"pending_request,omitempty"`
}

type keysOut struct {
	Protected bool      `json:"protected"`
	Folders   []string  `json:"folders"`
	Keys      []keyInfo `json:"keys"`
	Truncated bool      `json:"truncated,omitempty" jsonschema:"more keys exist; ask for one folder"`
}

// environmentView is the part of an environment the tools use. It names the
// fields it takes, so a field added to the API does not reach agents.
type environmentView struct {
	Environment environmentInfo `json:"environment"`
	Folders     []struct {
		Path string `json:"path"`
	} `json:"folders"`
	Secrets []keyEntry `json:"secrets"`
}

type keyEntry struct {
	ID        string `json:"id"`
	Folder    string `json:"folder"`
	Key       string `json:"key"`
	Version   int    `json:"version"`
	ValueType string `json:"value_type"`
	Updated   struct {
		At time.Time `json:"at"`
		By string    `json:"by"`
	} `json:"updated"`
	Ref *struct {
		Label       string `json:"label"`
		Project     string `json:"project"`
		Environment string `json:"environment"`
	} `json:"ref"`
	PendingRequest *int `json:"pending_request"`
	Rotated        bool `json:"rotated"`
}

func (k keyEntry) name() string { return keyPath(k.Folder, k.Key) }

// find returns a key by name; an empty folder is the top level.
func (v environmentView) find(folder, key string) (keyEntry, error) {
	if folder == "" {
		folder = "/"
	}
	for _, k := range v.Secrets {
		if k.Folder == folder && k.Key == key {
			return k, nil
		}
	}
	return keyEntry{}, refuse(apierr.CodeNotFound, fmt.Sprintf("no key %s in folder %s", key, folder))
}

func (c *caller) environment(ctx context.Context, project, env string) (environmentView, error) {
	var v environmentView
	err := c.api(ctx, http.MethodGet, c.at("projects", project, "environments", env), nil, &v)
	return v, err
}

// includes reports whether the grant covers a project and environment by name.
func (c *caller) includes(project, env string) bool {
	id, ok := c.projects[project]
	return ok && c.p.Agent.AllowsEnv(id, env)
}

func (c *caller) listKeys(ctx context.Context, in listKeysIn) (keysOut, error) {
	v, err := c.environment(ctx, in.Project, in.Environment)
	if err != nil {
		return keysOut{}, err
	}
	out := keysOut{Protected: v.Environment.Protected, Folders: []string{}, Keys: []keyInfo{}}
	for _, f := range v.Folders {
		out.Folders = append(out.Folders, f.Path)
	}
	for _, k := range v.Secrets {
		if in.Folder != "" && k.Folder != in.Folder {
			continue
		}
		if len(out.Keys) == maxListed {
			out.Truncated = true
			break
		}
		info := keyInfo{Folder: k.Folder, Key: k.Key, Type: k.ValueType, UpdatedAt: k.Updated.At, UpdatedBy: k.Updated.By, Rotated: k.Rotated, PendingRequest: k.PendingRequest}
		if k.Ref != nil {
			info.Reference = "outside this authorization"
			if c.includes(k.Ref.Project, k.Ref.Environment) {
				info.Reference = k.Ref.Label
			}
		}
		out.Keys = append(out.Keys, info)
	}
	return out, nil
}

type searchIn struct {
	Text string `json:"text" jsonschema:"part of a name, in any case"`
}

type match struct {
	Kind        string `json:"kind" jsonschema:"project, environment, folder, secret or certificate"`
	Name        string `json:"name"`
	Project     string `json:"project,omitempty"`
	Environment string `json:"environment,omitempty"`
	Folder      string `json:"folder,omitempty"`
}

type searchOut struct {
	Results []match `json:"results"`
}

func (c *caller) search(ctx context.Context, in searchIn) (searchOut, error) {
	var out searchOut
	err := c.api(ctx, http.MethodGet, c.at("search")+"?q="+url.QueryEscape(in.Text), nil, &out)
	return out, err
}

type difference struct {
	Folder    string   `json:"folder"`
	Key       string   `json:"key"`
	PresentIn []string `json:"present_in"`
	MissingIn []string `json:"missing_in"`
}

type compareOut struct {
	Environments []string     `json:"environments"`
	Differences  []difference `json:"differences" jsonschema:"keys that not every environment has"`
	InAll        int          `json:"in_all" jsonschema:"how many keys every environment has"`
	Truncated    bool         `json:"truncated,omitempty"`
}

func (c *caller) compare(ctx context.Context, in inProject) (compareOut, error) {
	var v struct {
		Environments []environmentInfo `json:"environments"`
		Rows         []struct {
			Folder  string   `json:"folder"`
			Key     string   `json:"key"`
			Present []string `json:"present"`
		} `json:"rows"`
	}
	if err := c.api(ctx, http.MethodGet, c.at("projects", in.Project, "compare"), nil, &v); err != nil {
		return compareOut{}, err
	}
	out := compareOut{Environments: []string{}, Differences: []difference{}}
	for _, e := range v.Environments {
		out.Environments = append(out.Environments, e.Name)
	}
	for _, r := range v.Rows {
		missing := slices.DeleteFunc(slices.Clone(out.Environments), func(e string) bool { return slices.Contains(r.Present, e) })
		if len(missing) == 0 {
			out.InAll++
			continue
		}
		if len(out.Differences) == maxListed {
			out.Truncated = true
			continue
		}
		out.Differences = append(out.Differences, difference{Folder: r.Folder, Key: r.Key, PresentIn: r.Present, MissingIn: missing})
	}
	return out, nil
}

type historyIn struct {
	inEnvironment
	Limit  int        `json:"limit,omitempty" jsonschema:"how many changes, 1 to 100; 20 when omitted"`
	Before *time.Time `json:"before,omitempty" jsonschema:"only changes made before this time, for the next page"`
}

type changedKey struct {
	Folder string `json:"folder"`
	Key    string `json:"key"`
	Op     string `json:"op" jsonschema:"create, update, delete or rollback"`
}

type change struct {
	At    time.Time    `json:"at"`
	By    string       `json:"by"`
	Kind  string       `json:"kind"`
	Items []changedKey `json:"items"`
	// Hidden counts keys the user may not see.
	Hidden int `json:"hidden,omitempty"`
}

type historyOut struct {
	Entries []change `json:"entries"`
	More    bool     `json:"more"`
}

func (c *caller) history(ctx context.Context, in historyIn) (historyOut, error) {
	limit := in.Limit
	if limit == 0 {
		limit = 20
	}
	q := url.Values{"limit": {strconv.Itoa(min(max(limit, 1), 100))}}
	if in.Before != nil {
		q.Set("before", in.Before.UTC().Format(time.RFC3339Nano))
	}
	var out historyOut
	err := c.api(ctx, http.MethodGet, c.at("projects", in.Project, "environments", in.Environment, "history")+"?"+q.Encode(), nil, &out)
	return out, err
}

type certificatesIn struct {
	Project string `json:"project,omitempty" jsonschema:"only this project"`
}

type certificateInfo struct {
	Project  string     `json:"project"`
	Name     string     `json:"name"`
	Subject  string     `json:"subject"`
	NotAfter *time.Time `json:"not_after,omitempty"`
	Status   string     `json:"status" jsonschema:"expired, expiring, valid or none"`
	DaysLeft int        `json:"days_left"`
}

type certificatesOut struct {
	Certificates []certificateInfo `json:"certificates"`
}

func (c *caller) certificates(ctx context.Context, in certificatesIn) (certificatesOut, error) {
	path := c.at("certs")
	if in.Project != "" {
		path += "?project=" + url.QueryEscape(in.Project)
	}
	var out certificatesOut
	err := c.api(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

type approvalInfo struct {
	Number      int       `json:"number"`
	Kind        string    `json:"kind"`
	Status      string    `json:"status" jsonschema:"pending, approved, rejected, withdrawn, expired or failed"`
	Project     string    `json:"project"`
	Environment string    `json:"environment"`
	SubmittedAt time.Time `json:"submitted_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	KeyCount    int       `json:"key_count"`
	DecidedBy   string    `json:"decided_by,omitempty"`
	Failure     string    `json:"failure,omitempty" jsonschema:"error code when an approved change could not be applied"`
}

// approvalView is the part of an approval request the tools use: its state
// and key names, not what people wrote to each other about it.
type approvalView struct {
	Number      int       `json:"number"`
	Kind        string    `json:"kind"`
	Status      string    `json:"status"`
	Project     string    `json:"project"`
	Environment string    `json:"environment"`
	SubmittedAt time.Time `json:"submitted_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	ItemCount   int       `json:"item_count"`
	Decision    *struct {
		By      string `json:"by"`
		Failure string `json:"failure"`
	} `json:"decision"`
	Items []approvalKey `json:"items"`
}

type approvalKey struct {
	Op     string `json:"op"`
	Folder string `json:"folder"`
	Key    string `json:"key"`
	NewKey string `json:"new_key,omitempty"`
}

func (v approvalView) info() approvalInfo {
	out := approvalInfo{
		Number: v.Number, Kind: v.Kind, Status: v.Status, Project: v.Project, Environment: v.Environment,
		SubmittedAt: v.SubmittedAt, ExpiresAt: v.ExpiresAt, KeyCount: v.ItemCount,
	}
	if d := v.Decision; d != nil {
		out.DecidedBy, out.Failure = d.By, d.Failure
	}
	return out
}

type approvalsIn struct {
	Before int `json:"before,omitempty" jsonschema:"only requests with a lower number, for the next page"`
}

type approvalsOut struct {
	Requests   []approvalInfo `json:"requests"`
	NextBefore *int           `json:"next_before,omitempty" jsonschema:"pass as before for more"`
}

// approvalRequests lists what the user submitted. Requests of projects outside
// the grant, and signing requests, which name no environment, are left out.
func (c *caller) approvalRequests(ctx context.Context, in approvalsIn) (approvalsOut, error) {
	path := c.at("approval-requests") + "?view=mine"
	if in.Before > 0 {
		path += "&before=" + strconv.Itoa(in.Before)
	}
	var v struct {
		Requests   []approvalView `json:"requests"`
		NextBefore *int           `json:"next_before"`
	}
	if err := c.api(ctx, http.MethodGet, path, nil, &v); err != nil {
		return approvalsOut{}, err
	}
	out := approvalsOut{Requests: []approvalInfo{}, NextBefore: v.NextBefore}
	for _, r := range v.Requests {
		if c.includes(r.Project, r.Environment) && r.Environment != "" {
			out.Requests = append(out.Requests, r.info())
		}
	}
	return out, nil
}

type approvalIn struct {
	Number int `json:"number" jsonschema:"number of the request"`
}

type approvalOut struct {
	approvalInfo
	Keys []approvalKey `json:"keys"`
}

func (c *caller) approvalRequest(ctx context.Context, in approvalIn) (approvalOut, error) {
	v, err := c.approval(ctx, in.Number)
	if err != nil {
		return approvalOut{}, err
	}
	if v.Items == nil {
		v.Items = []approvalKey{}
	}
	return approvalOut{approvalInfo: v.info(), Keys: v.Items}, nil
}

func (c *caller) approval(ctx context.Context, number int) (approvalView, error) {
	var v approvalView
	if err := c.api(ctx, http.MethodGet, c.at("approval-requests", strconv.Itoa(number)), nil, &v); err != nil {
		return v, err
	}
	if v.Environment == "" || !c.includes(v.Project, v.Environment) {
		return v, refuse("not_found", "approval request not found, or not part of this authorization (see get_authorization)")
	}
	return v, nil
}
