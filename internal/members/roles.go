package members

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

func registerRoles(api *httpapi.API, reg func(huma.Operation) huma.Operation, s *Service) {
	const r = "/orgs/{org}/roles"
	tags := []string{"roles"}
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listRoles", Method: http.MethodGet, Path: r, Summary: "List built-in and custom roles with their grantees", Tags: tags}), s.listRoles)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createRole", Method: http.MethodPost, Path: r, Summary: "Create a custom role", Tags: tags, DefaultStatus: http.StatusCreated}), s.createRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getRole", Method: http.MethodGet, Path: r + "/{role}", Summary: "Get a custom role", Tags: tags}), s.getRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateRole", Method: http.MethodPut, Path: r + "/{role}", Summary: "Replace a custom role", Tags: tags}), s.updateRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteRole", Method: http.MethodDelete, Path: r + "/{role}", Summary: "Delete a custom role and its grants", Tags: tags, DefaultStatus: http.StatusNoContent}), s.deleteRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "grantRole", Method: http.MethodPost, Path: "/orgs/{org}/role-bindings", Summary: "Grant a role to a user or user group", Tags: tags, DefaultStatus: http.StatusNoContent}), s.grantRole)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "revokeRole", Method: http.MethodDelete, Path: "/orgs/{org}/role-bindings/{binding}", Summary: "Revoke a role grant", Tags: tags, DefaultStatus: http.StatusNoContent}), s.revokeRole)
}

// RolePermissions is what a custom role may view and edit.
type RolePermissions struct {
	Groups map[string]string `json:"groups" doc:"Level per settings group, including items added later: view or edit"`
	Items  map[string]string `json:"items" doc:"Level per settings item (group.item): view or edit"`
}

// CustomRole is a role defined by the organization.
type CustomRole struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Permissions RolePermissions `json:"permissions"`
	Grantees    []SubjectGrant  `json:"grantees"`
	UserCount   int             `json:"user_count" doc:"Users the role applies to, directly or through groups"`
	UpdatedAt   time.Time       `json:"updated_at"`
	version.Field
}

// roleVersion covers what updateRole changes.
func roleVersion(r gen.Role) string { return version.Of(r.Name, r.Description, r.Permissions) }

// BuiltinRole is a role defined by EnvArk.
type BuiltinRole struct {
	ID       string         `json:"id" enum:"instance_admin,org_admin,member,auditor"`
	Grantees []SubjectGrant `json:"grantees"`
}

// CatalogGroup lists the settings items of one group that roles inside an
// organization can hold.
type CatalogGroup struct {
	Group string   `json:"group"`
	Items []string `json:"items"`
}

func catalog() []CatalogGroup {
	out := make([]CatalogGroup, 0, len(policy.OrgGroups))
	for _, g := range policy.OrgGroups {
		out = append(out, CatalogGroup{Group: string(g), Items: policy.GroupItems[g]})
	}
	return out
}

func storedPermissions(raw json.RawMessage) RolePermissions {
	var p policy.RolePermissions
	_ = json.Unmarshal(raw, &p)
	out := RolePermissions{Groups: map[string]string{}, Items: map[string]string{}}
	for g, l := range p.Groups {
		out.Groups[string(g)] = l
	}
	for k, l := range p.Items {
		out.Items[k] = l
	}
	return out
}

func (v *orgView) customRole(r gen.Role) CustomRole {
	out := CustomRole{
		ID: r.ID.String(), Name: r.Name, Description: r.Description,
		Permissions: storedPermissions(r.Permissions), Grantees: []SubjectGrant{}, UpdatedAt: r.UpdatedAt,
		Field: version.Field{Version: roleVersion(r)},
	}
	users := map[uuid.UUID]bool{}
	for _, b := range v.bindings {
		if b.RoleID == nil || *b.RoleID != r.ID {
			continue
		}
		out.Grantees = append(out.Grantees, SubjectGrant{BindingID: b.ID.String(), Subject: v.subject(b.SubjectType, b.SubjectID)})
		switch b.SubjectType {
		case "user":
			users[b.SubjectID] = true
		case "group":
			for _, m := range v.groupMembers[b.SubjectID] {
				users[m.UserID] = true
			}
		}
	}
	out.UserCount = len(users)
	return out
}

// RolesOutput lists every role.
type RolesOutput struct {
	Body struct {
		Builtin []BuiltinRole  `json:"builtin"`
		Custom  []CustomRole   `json:"custom"`
		Catalog []CatalogGroup `json:"catalog" doc:"Settings groups and items a custom role can hold"`
	}
}

func (s *Service) listRoles(ctx context.Context, in *OrgPath) (*RolesOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.roles", policy.View); err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &RolesOutput{}
	for _, id := range BuiltinRoles {
		br := BuiltinRole{ID: id, Grantees: []SubjectGrant{}}
		switch id {
		case RoleInstanceAdmin:
			for _, m := range v.members {
				if m.IsInstanceAdmin {
					br.Grantees = append(br.Grantees, SubjectGrant{Subject: v.subject("user", m.ID)})
				}
			}
		case RoleMember:
			for _, m := range v.members {
				if slices.ContainsFunc(v.userGrants(m.ID), func(g Grant) bool { return g.Role.ID == RoleMember }) {
					br.Grantees = append(br.Grantees, SubjectGrant{Subject: v.subject("user", m.ID)})
				}
			}
		default:
			for _, b := range v.bindings {
				if b.BuiltinRole != nil && *b.BuiltinRole == id {
					br.Grantees = append(br.Grantees, SubjectGrant{BindingID: b.ID.String(), Subject: v.subject(b.SubjectType, b.SubjectID)})
				}
			}
		}
		out.Body.Builtin = append(out.Body.Builtin, br)
	}
	out.Body.Custom = make([]CustomRole, 0, len(v.roles))
	for _, r := range v.roles {
		out.Body.Custom = append(out.Body.Custom, v.customRole(r))
	}
	out.Body.Catalog = catalog()
	return out, nil
}

// RolePath selects a custom role.
type RolePath struct {
	Org  string `path:"org"`
	Role string `path:"role" doc:"Custom role id"`
}

// RoleOutput returns one custom role.
type RoleOutput struct {
	Body CustomRole
}

func (s *Service) roleOutput(ctx context.Context, orgID, id uuid.UUID) (*RoleOutput, error) {
	v, err := loadView(ctx, s.DB.Queries, orgID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	r, ok := v.roleByID[id]
	if !ok {
		return nil, apierr.NotFound("role")
	}
	return &RoleOutput{Body: v.customRole(r)}, nil
}

func (s *Service) getRole(ctx context.Context, in *RolePath) (*RoleOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.roles", policy.View); err != nil {
		return nil, err
	}
	id, err := parseID(in.Role, "role")
	if err != nil {
		return nil, err
	}
	return s.roleOutput(ctx, acc.Org.ID, id)
}

// RoleBody is the editable part of a custom role.
type RoleBody struct {
	Name        string          `json:"name" minLength:"1" maxLength:"64"`
	Description string          `json:"description,omitempty" maxLength:"200"`
	Permissions RolePermissions `json:"permissions"`
}

// validate checks the body and returns the stored permission form.
func (b RoleBody) validate() (string, json.RawMessage, error) {
	name := strings.TrimSpace(b.Name)
	var fields []apierr.FieldError
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		fields = append(fields, apierr.Field("body.name", "invalid_name", "1–64 characters"))
	}
	stored := policy.RolePermissions{Groups: map[policy.Group]string{}, Items: map[string]string{}}
	for g, l := range b.Permissions.Groups {
		loc := "body.permissions.groups." + g
		switch {
		case !slices.Contains(policy.OrgGroups, policy.Group(g)):
			fields = append(fields, apierr.Field(loc, "unknown_setting", "not a settings group a role can hold"))
		case l == "view" || l == "edit":
			stored.Groups[policy.Group(g)] = l
		case l != "" && l != "none":
			fields = append(fields, apierr.Field(loc, "invalid_level", "view or edit"))
		}
	}
	for key, l := range b.Permissions.Items {
		loc := "body.permissions.items." + key
		g, item, ok := strings.Cut(key, ".")
		switch {
		case !ok || !slices.Contains(policy.OrgGroups, policy.Group(g)) || !slices.Contains(policy.GroupItems[policy.Group(g)], item):
			fields = append(fields, apierr.Field(loc, "unknown_setting", "not a settings item a role can hold"))
		case l == "view" || l == "edit":
			stored.Items[key] = l
		case l != "" && l != "none":
			fields = append(fields, apierr.Field(loc, "invalid_level", "view or edit"))
		}
	}
	if len(fields) > 0 {
		return "", nil, apierr.Invalid(fields...)
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return "", nil, apierr.Internal(err)
	}
	return name, raw, nil
}

// CreateRoleInput creates a custom role.
type CreateRoleInput struct {
	Org  string `path:"org"`
	Body RoleBody
}

func (s *Service) createRole(ctx context.Context, in *CreateRoleInput) (*RoleOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.roles", policy.Edit); err != nil {
		return nil, err
	}
	name, perms, err := in.Body.validate()
	if err != nil {
		return nil, err
	}
	id := uuid.NewV7()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateRole(ctx, gen.CreateRoleParams{ID: id, OrgID: acc.Org.ID, Name: name, Description: strings.TrimSpace(in.Body.Description), Permissions: perms}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionRoleCreate, ResourceType: "role", Resource: name})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "role name taken", apierr.Field("body.name", apierr.CodeNameTaken, "role name taken"))
	}
	if err != nil {
		return nil, fail(err)
	}
	return s.roleOutput(ctx, acc.Org.ID, id)
}

// UpdateRoleInput replaces a custom role.
type UpdateRoleInput struct {
	Org  string `path:"org"`
	Role string `path:"role"`
	Body struct {
		RoleBody
		version.Given
	}
}

func (s *Service) updateRole(ctx context.Context, in *UpdateRoleInput) (*RoleOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.roles", policy.Edit); err != nil {
		return nil, err
	}
	id, err := parseID(in.Role, "role")
	if err != nil {
		return nil, err
	}
	name, perms, err := in.Body.validate()
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		cur, err := q.GetRole(ctx, gen.GetRoleParams{OrgID: acc.Org.ID, ID: id})
		if db.IsNotFound(err) {
			return apierr.NotFound("role")
		} else if err != nil {
			return err
		}
		if err := version.Check(in.Body.Version, roleVersion(cur)); err != nil {
			return err
		}
		if err := q.UpdateRole(ctx, gen.UpdateRoleParams{OrgID: acc.Org.ID, ID: id, Name: name, Description: strings.TrimSpace(in.Body.Description), Permissions: perms}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionRoleUpdate, ResourceType: "role", Resource: name})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "role name taken", apierr.Field("body.name", apierr.CodeNameTaken, "role name taken"))
	}
	if err != nil {
		return nil, fail(err)
	}
	return s.roleOutput(ctx, acc.Org.ID, id)
}

func (s *Service) deleteRole(ctx context.Context, in *RolePath) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.roles", policy.Edit); err != nil {
		return nil, err
	}
	id, err := parseID(in.Role, "role")
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		r, err := q.GetRole(ctx, gen.GetRoleParams{OrgID: acc.Org.ID, ID: id})
		if db.IsNotFound(err) {
			return apierr.NotFound("role")
		}
		if err != nil {
			return err
		}
		// Grants of the role go with it (foreign key cascade).
		if err := q.DeleteRole(ctx, gen.DeleteRoleParams{OrgID: acc.Org.ID, ID: id}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionRoleDelete, ResourceType: "role", Resource: r.Name})
	})
	if err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

// roleChoice is a grantable role: org_admin, auditor or a custom role.
type roleChoice struct {
	builtin string
	custom  uuid.UUID
	name    string
}

func (r roleChoice) binding(orgID uuid.UUID, subjectType string, subjectID uuid.UUID) gen.CreateRoleBindingParams {
	p := gen.CreateRoleBindingParams{ID: uuid.NewV7(), OrgID: orgID, SubjectType: subjectType, SubjectID: subjectID}
	if r.builtin != "" {
		p.BuiltinRole = &r.builtin
	} else {
		p.RoleID = &r.custom
	}
	return p
}

// parseRoles resolves grantable role ids. member is implied and skipped.
func (v *orgView) parseRoles(ids []string, loc string) ([]roleChoice, []apierr.FieldError) {
	var out []roleChoice
	var fields []apierr.FieldError
	for i, id := range ids {
		r, ok := v.parseRole(id)
		switch {
		case id == RoleMember:
		case !ok:
			fields = append(fields, apierr.Field(loc+"["+strconv.Itoa(i)+"]", "role_not_found", "no such grantable role"))
		default:
			out = append(out, r)
		}
	}
	return out, fields
}

func (v *orgView) parseRole(id string) (roleChoice, bool) {
	if id == RoleOrgAdmin || id == RoleAuditor {
		return roleChoice{builtin: id, name: id}, true
	}
	rid, err := uuid.Parse(id)
	if err != nil {
		return roleChoice{}, false
	}
	r, ok := v.roleByID[rid]
	return roleChoice{custom: rid, name: r.Name}, ok
}

// GrantRoleInput grants a role.
type GrantRoleInput struct {
	Org  string `path:"org"`
	Body struct {
		Role        string `json:"role" doc:"org_admin, auditor or a custom role id"`
		SubjectType string `json:"subject_type" enum:"user,group"`
		SubjectID   string `json:"subject_id"`
	}
}

func (s *Service) grantRole(ctx context.Context, in *GrantRoleInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.roles", policy.Edit); err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var fields []apierr.FieldError
	role, ok := v.parseRole(in.Body.Role)
	if !ok {
		fields = append(fields, apierr.Field("body.role", "role_not_found", "no such grantable role"))
	}
	subject, name, ok := v.resolveSubject(in.Body.SubjectType, in.Body.SubjectID)
	if !ok {
		fields = append(fields, apierr.Field("body.subject_id", "subject_not_found", "no such user or user group"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateRoleBinding(ctx, role.binding(acc.Org.ID, in.Body.SubjectType, subject)); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionRoleGrant, ResourceType: "role", Resource: role.name,
			Detail: map[string]any{"subject_type": in.Body.SubjectType, "subject": name},
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

// resolveSubject finds a user, group or machine identity of the organization by id.
func (v *orgView) resolveSubject(typ, id string) (uuid.UUID, string, bool) {
	sid, err := uuid.Parse(id)
	if err != nil {
		return uuid.UUID{}, "", false
	}
	switch typ {
	case "user":
		m, ok := v.memberByID[sid]
		return sid, m.Username, ok
	case "group":
		g, ok := v.groupByID[sid]
		return sid, g.Name, ok
	case "machine":
		m, ok := v.machineByID[sid]
		return sid, m.Name, ok
	}
	return uuid.UUID{}, "", false
}

// BindingPath selects a role grant.
type BindingPath struct {
	Org     string `path:"org"`
	Binding string `path:"binding" doc:"Role grant id"`
}

func (s *Service) revokeRole(ctx context.Context, in *BindingPath) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.roles", policy.Edit); err != nil {
		return nil, err
	}
	id, err := parseID(in.Binding, "role grant")
	if err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		b, err := q.GetRoleBinding(ctx, gen.GetRoleBindingParams{OrgID: acc.Org.ID, ID: id})
		if db.IsNotFound(err) {
			return apierr.NotFound("role grant")
		}
		if err != nil {
			return err
		}
		if err := q.DeleteRoleBinding(ctx, gen.DeleteRoleBindingParams{OrgID: acc.Org.ID, ID: id}); err != nil {
			return err
		}
		if err := checkAdmins(ctx, q, acc.Org.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionRoleRevoke, ResourceType: "role", Resource: v.roleRef(b).Name,
			Detail: map[string]any{"subject_type": b.SubjectType, "subject": v.subject(b.SubjectType, b.SubjectID).Name},
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	return nil, nil
}
