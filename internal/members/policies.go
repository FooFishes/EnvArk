package members

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// MaxScopeMatches is how many matching keys a scope preview lists.
const MaxScopeMatches = 200

func registerPolicies(api *httpapi.API, reg func(huma.Operation) huma.Operation, s *Service) {
	const p = "/orgs/{org}/policies"
	tags := []string{"policies"}
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listPolicies", Method: http.MethodGet, Path: p, Summary: "List path policies", Tags: tags}), s.listPolicies)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createPolicy", Method: http.MethodPost, Path: p, Summary: "Grant a path policy", Tags: tags, DefaultStatus: http.StatusCreated}), s.createPolicy)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deletePolicy", Method: http.MethodDelete, Path: p + "/{policy}", Summary: "Revoke a path policy", Tags: tags, DefaultStatus: http.StatusNoContent}), s.deletePolicy)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "previewScope", Method: http.MethodGet, Path: "/orgs/{org}/scope-preview", Summary: "List the keys a scope matches in a project", Tags: tags}), s.previewScope)
}

// PoliciesOutput lists path policies.
type PoliciesOutput struct {
	Body struct {
		Policies []Policy `json:"policies"`
	}
}

// JITItem is the settings item of temporary grants (临时授权). Its viewers
// see only temporary grants; its editors take them back early.
const JITItem = "members.jit"

// PoliciesInput lists path policies, or only temporary ones.
type PoliciesInput struct {
	Org       string `path:"org" doc:"Organization slug"`
	Temporary bool   `query:"temporary" doc:"Only grants with an expiry or used once"`
}

func (s *Service) listPolicies(ctx context.Context, in *PoliciesInput) (*PoliciesOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	temporary := in.Temporary
	if !acc.Settings.Can("members.policies", policy.View) {
		if !acc.Settings.Can(JITItem, policy.View) {
			return nil, apierr.Forbidden()
		}
		temporary = true
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &PoliciesOutput{}
	out.Body.Policies = make([]Policy, 0, len(v.policies))
	for _, p := range v.policies {
		if x := v.policy(p); !temporary || x.Temporary() {
			out.Body.Policies = append(out.Body.Policies, x)
		}
	}
	if err := s.addUses(ctx, out.Body.Policies); err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}

// addUses fills in which objects single-use grants were used on, and how
// many objects their scope covers now.
func (s *Service) addUses(ctx context.Context, list []Policy) error {
	var ids []uuid.UUID
	for _, p := range list {
		if p.SingleUse {
			ids = append(ids, uuid.MustParse(p.ID))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	uses, err := s.DB.ListPathPolicyUses(ctx, ids)
	if err != nil {
		return err
	}
	used := map[string][]string{}
	for _, u := range uses {
		used[u.PolicyID.String()] = append(used[u.PolicyID.String()], u.Object)
	}
	objects := map[string][]string{}
	for i := range list {
		p := &list[i]
		if !p.SingleUse {
			continue
		}
		all, ok := objects[p.Project.ID]
		if !ok {
			all, err = s.DB.ListProjectObjects(ctx, uuid.MustParse(p.Project.ID))
			if err != nil {
				return err
			}
			objects[p.Project.ID] = all
		}
		in := policy.ScopeObjects(p.Scope)
		done := map[string]bool{}
		p.Used = []string{}
		for _, o := range used[p.ID] {
			done[o] = true
			p.Used = append(p.Used, objectLabel(o))
		}
		slices.Sort(p.Used)
		total := 0
		for _, o := range all {
			if in(o) {
				total++
			}
		}
		for o := range done {
			if in(o) && !slices.Contains(all, o) {
				total++ // used, then deleted
			}
		}
		p.Objects = &total
	}
	return nil
}

// objectLabel shows an object as a scope names it: prod:/db/PASSWORD, kms:release.
func objectLabel(o string) string {
	if rest, ok := strings.CutPrefix(o, "secret:"); ok {
		return rest
	}
	return o
}

// CreatePolicyInput grants a path policy.
type CreatePolicyInput struct {
	Org  string `path:"org"`
	Body struct {
		SubjectType string   `json:"subject_type" enum:"user,group,machine" doc:"machine: an AppRole or an OIDC trust rule"`
		SubjectID   string   `json:"subject_id"`
		Project     string   `json:"project" doc:"Project name"`
		Scope       string   `json:"scope" doc:"environment:path, e.g. prod:/ai/* or *:/*; kms:* or kms:<key name> for the project's KMS keys; cert:* or cert:<name> for its certificates"`
		Actions     []string `json:"actions" minItems:"1" doc:"list, read, write, delete, rollback; for kms scopes sign, crypt, manage; for cert scopes view, private_key, manage"`
		// A temporary grant (临时授权) has an expiry, is used once, or both.
		ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"Take the grant back at this time; must be in the future"`
		SingleUse bool       `json:"single_use,omitempty" doc:"Take the grant back after its first use"`
	}
}

// PolicyOutput returns one path policy.
type PolicyOutput struct {
	Body Policy
}

func (s *Service) createPolicy(ctx context.Context, in *CreatePolicyInput) (*PolicyOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.policies", policy.Edit); err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var fields []apierr.FieldError
	subject, subjectName, ok := v.resolveSubject(in.Body.SubjectType, in.Body.SubjectID)
	if !ok {
		fields = append(fields, apierr.Field("body.subject_id", "subject_not_found", "no such user, user group or machine identity"))
	}
	project, envs, err := s.projectEnvs(ctx, acc.Org.ID, in.Body.Project)
	if err != nil {
		return nil, err
	}
	if project == nil {
		fields = append(fields, apierr.Field("body.project", apierr.CodeNotFound, "no such project"))
	}
	scopeText, kind, scopeFields, err := s.checkScope(ctx, project, envs, in.Body.Scope)
	if err != nil {
		return nil, err
	}
	fields = append(fields, scopeFields...)
	allowed, allowedText := policy.AllActions, "list, read, write, delete or rollback"
	switch kind {
	case policy.KindKMS:
		allowed, allowedText = policy.KMSActions, "sign, crypt or manage"
	case policy.KindCert:
		allowed, allowedText = policy.CertActions, "view, private_key or manage"
	case policy.KindTemplate:
		allowed, allowedText = policy.TemplateActions, "issue"
	case policy.KindDB:
		allowed, allowedText = policy.DBActions, "creds or manage"
	}
	var actions []string
	for i, a := range in.Body.Actions {
		switch {
		case !slices.Contains(allowed, policy.Action(a)):
			fields = append(fields, apierr.Field("body.actions["+strconv.Itoa(i)+"]", "invalid_action", allowedText))
		case kind == policy.KindKMS && a == string(policy.ActionManage) && in.Body.SubjectType == "machine":
			fields = append(fields, apierr.Field("body.actions["+strconv.Itoa(i)+"]", "machine_cannot_manage", "machine identities only use KMS keys"))
		case kind == policy.KindDB && a == string(policy.ActionManage) && in.Body.SubjectType == "machine":
			fields = append(fields, apierr.Field("body.actions["+strconv.Itoa(i)+"]", "machine_cannot_manage", "machine identities only request dynamic credentials"))
		}
	}
	for _, a := range allowed {
		if slices.Contains(in.Body.Actions, string(a)) {
			actions = append(actions, string(a))
		}
	}
	// Managing is no single use.
	if in.Body.SingleUse && slices.Contains(actions, string(policy.ActionManage)) {
		fields = append(fields, apierr.Field("body.single_use", "single_use_manage", "a single-use grant cannot manage"))
	}
	if e := in.Body.ExpiresAt; e != nil && !e.After(time.Now()) {
		fields = append(fields, apierr.Field("body.expires_at", "expiry_in_past", "must be in the future"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	id := uuid.NewV7()
	creator := acc.Principal.UserID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreatePathPolicy(ctx, gen.CreatePathPolicyParams{
			ID: id, OrgID: acc.Org.ID, ProjectID: project.ID, SubjectType: in.Body.SubjectType, SubjectID: subject,
			Scope: scopeText, Actions: actions, CreatedBy: &creator,
			ExpiresAt: in.Body.ExpiresAt, SingleUse: in.Body.SingleUse,
		}); err != nil {
			return err
		}
		detail := map[string]any{"subject_type": in.Body.SubjectType, "subject": subjectName, "scope": scopeText, "actions": actions}
		if in.Body.ExpiresAt != nil {
			detail["expires_at"] = *in.Body.ExpiresAt
		}
		if in.Body.SingleUse {
			detail["single_use"] = true
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionPolicyCreate, ResourceType: "project", Resource: project.Name,
			Detail: detail,
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	if v, err = loadView(ctx, s.DB.Queries, acc.Org.ID); err != nil {
		return nil, apierr.Internal(err)
	}
	for _, p := range v.policies {
		if p.ID == id {
			return &PolicyOutput{Body: v.policy(p)}, nil
		}
	}
	return nil, apierr.Internal(errors.New("created path policy not found"))
}

// checkScope parses a secret scope (环境:路径) or a scope on named resources
// (kms:* or kms:<key name>, cert:* or cert:<name>) and checks that what it
// names exists in the project. It returns the canonical scope and its kind,
// "" for a secret scope.
func (s *Service) checkScope(ctx context.Context, project *gen.Project, envs []string, raw string) (string, policy.Kind, []apierr.FieldError, error) {
	if k := policy.ResourceKind(raw); k != "" {
		kind, name, ok := policy.ParseResourceScope(raw)
		if !ok {
			return "", k, []apierr.FieldError{apierr.Field("body.scope", "invalid_scope", string(k)+":* or "+string(k)+":<name>")}, nil
		}
		if project != nil && name != "*" {
			var err error
			var code string
			switch kind {
			case policy.KindKMS:
				code = "kms_key_not_found"
				_, err = s.DB.GetKMSKey(ctx, gen.GetKMSKeyParams{ProjectID: project.ID, Name: name})
			case policy.KindTemplate:
				code = "template_not_found"
				_, err = s.DB.GetCertTemplate(ctx, gen.GetCertTemplateParams{ProjectID: project.ID, Name: name})
			case policy.KindDB:
				code = "database_not_found"
				_, err = s.DB.GetDatabase(ctx, gen.GetDatabaseParams{ProjectID: project.ID, Name: name})
			default:
				code = "certificate_not_found"
				_, err = s.DB.GetCertificateByName(ctx, gen.GetCertificateByNameParams{ProjectID: project.ID, Name: name})
			}
			if db.IsNotFound(err) {
				return "", kind, []apierr.FieldError{apierr.Field("body.scope", code, "nothing of this name in the project")}, nil
			}
			if err != nil {
				return "", kind, nil, apierr.Internal(err)
			}
		}
		return policy.ResourceScope(kind, name), kind, nil, nil
	}
	scope, err := policy.ParseScope(raw)
	switch {
	case err != nil:
		return "", "", []apierr.FieldError{apierr.Field("body.scope", "invalid_scope", "environment:path, e.g. prod:/ai/*")}, nil
	case project != nil && scope.Env != "*" && !slices.Contains(envs, scope.Env):
		return "", "", []apierr.FieldError{apierr.Field("body.scope", "environment_not_found", "no such environment in the project")}, nil
	}
	return scope.String(), "", nil, nil
}

// projectEnvs returns the project and its environment names, or a nil
// project when none has the name.
func (s *Service) projectEnvs(ctx context.Context, orgID uuid.UUID, name string) (*gen.Project, []string, error) {
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: orgID, Name: name})
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, apierr.Internal(err)
	}
	rows, err := s.DB.ListEnvironments(ctx, p.ID)
	if err != nil {
		return nil, nil, apierr.Internal(err)
	}
	envs := make([]string, len(rows))
	for i, e := range rows {
		envs[i] = e.Name
	}
	return &p, envs, nil
}

// PolicyPath selects a path policy.
type PolicyPath struct {
	Org    string `path:"org"`
	Policy string `path:"policy" doc:"Path policy id"`
}

func (s *Service) deletePolicy(ctx context.Context, in *PolicyPath) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	id, err := parseID(in.Policy, "path policy")
	if err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	idx := slices.IndexFunc(v.policies, func(p gen.ListOrgPathPoliciesRow) bool { return p.ID == id })
	if idx < 0 {
		return nil, apierr.NotFound("path policy")
	}
	p := v.policy(v.policies[idx])
	// 临时授权 editors take temporary grants back early.
	if !acc.Settings.Can("members.policies", policy.Edit) && !(p.Temporary() && acc.Settings.Can(JITItem, policy.Edit)) {
		return nil, apierr.Forbidden()
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeletePathPolicy(ctx, gen.DeletePathPolicyParams{OrgID: acc.Org.ID, ID: id}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionPolicyDelete, ResourceType: "project", Resource: p.Project.Name,
			Detail: map[string]any{"subject_type": p.Subject.Type, "subject": p.Subject.Name, "scope": p.Scope, "actions": p.Actions},
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

// ScopePreviewInput asks which keys a scope matches.
type ScopePreviewInput struct {
	Org     string `path:"org"`
	Project string `query:"project" required:"true" doc:"Project name"`
	Scope   string `query:"scope" required:"true" doc:"environment:path"`
}

// ScopeMatch is one key a scope matches.
type ScopeMatch struct {
	Environment string `json:"environment"`
	Folder      string `json:"folder"`
	Key         string `json:"key"`
}

// ScopePreviewOutput lists matching keys.
type ScopePreviewOutput struct {
	Body struct {
		Count        int          `json:"count"`
		Keys         []ScopeMatch `json:"keys" doc:"Up to 200 matching keys"`
		Environments []string     `json:"environments" doc:"Environments of the project"`
	}
}

func (s *Service) previewScope(ctx context.Context, in *ScopePreviewInput) (*ScopePreviewOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.policies", policy.Edit); err != nil {
		return nil, err
	}
	project, envs, err := s.projectEnvs(ctx, acc.Org.ID, in.Project)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, apierr.NotFound("project")
	}
	scope, err := policy.ParseScope(in.Scope)
	if err != nil {
		return nil, apierr.Invalid(apierr.Field("query.scope", "invalid_scope", "environment:path, e.g. prod:/ai/*"))
	}
	keys, err := s.DB.ListProjectLiveKeys(ctx, project.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ScopePreviewOutput{}
	out.Body.Keys = []ScopeMatch{}
	out.Body.Environments = envs
	for _, k := range keys {
		if !scope.Matches(k.Environment, k.Folder, k.Key) {
			continue
		}
		out.Body.Count++
		if len(out.Body.Keys) < MaxScopeMatches {
			out.Body.Keys = append(out.Body.Keys, ScopeMatch{Environment: k.Environment, Folder: k.Folder, Key: k.Key})
		}
	}
	return out, nil
}
