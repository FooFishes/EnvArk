package members

import (
	"context"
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

func registerGroups(api *httpapi.API, reg func(huma.Operation) huma.Operation, s *Service) {
	const g = "/orgs/{org}/groups"
	tags := []string{"groups"}
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listGroups", Method: http.MethodGet, Path: g, Summary: "List user groups", Tags: tags}), s.listGroups)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createGroup", Method: http.MethodPost, Path: g, Summary: "Create a user group", Tags: tags, DefaultStatus: http.StatusCreated}), s.createGroup)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getGroup", Method: http.MethodGet, Path: g + "/{group}", Summary: "Get a user group with members, roles and path policies", Tags: tags}), s.getGroup)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateGroup", Method: http.MethodPatch, Path: g + "/{group}", Summary: "Rename a user group", Tags: tags}), s.updateGroup)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteGroup", Method: http.MethodDelete, Path: g + "/{group}", Summary: "Delete a user group with its role grants and path policies", Tags: tags, DefaultStatus: http.StatusNoContent}), s.deleteGroup)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "addGroupMember", Method: http.MethodPost, Path: g + "/{group}/members", Summary: "Add a user to a group", Tags: tags, DefaultStatus: http.StatusNoContent}), s.addGroupMember)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "removeGroupMember", Method: http.MethodDelete, Path: g + "/{group}/members/{user}", Summary: "Remove a user from a group", Tags: tags, DefaultStatus: http.StatusNoContent}), s.removeGroupMember)
}

// GroupPath selects a user group.
type GroupPath struct {
	Org   string `path:"org"`
	Group string `path:"group" doc:"User group id"`
}

// GroupsOutput lists user groups.
type GroupsOutput struct {
	Body struct {
		Groups []GroupSummary `json:"groups"`
	}
}

func (s *Service) listGroups(ctx context.Context, in *OrgPath) (*GroupsOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.groups", policy.View); err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &GroupsOutput{}
	out.Body.Groups = make([]GroupSummary, 0, len(v.groups))
	for _, g := range v.groups {
		out.Body.Groups = append(out.Body.Groups, v.groupSummary(g))
	}
	return out, nil
}

// GroupMember is one user in a group.
type GroupMember struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Roles       []Grant   `json:"roles"`
	Disabled    bool      `json:"disabled"`
	AddedAt     time.Time `json:"added_at"`
}

// GroupDetailOutput is a user group with everything granted to it.
type GroupDetailOutput struct {
	Body struct {
		Group    GroupSummary  `json:"group"`
		Members  []GroupMember `json:"members"`
		Roles    []Grant       `json:"roles"`
		Policies []Policy      `json:"policies"`
	}
}

func (s *Service) groupDetail(ctx context.Context, orgID, id uuid.UUID) (*GroupDetailOutput, error) {
	v, err := loadView(ctx, s.DB.Queries, orgID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	g, ok := v.groupByID[id]
	if !ok {
		return nil, apierr.NotFound("user group")
	}
	out := &GroupDetailOutput{}
	out.Body.Group = v.groupSummary(g)
	out.Body.Members = []GroupMember{}
	for _, gm := range v.groupMembers[id] {
		m := v.memberByID[gm.UserID]
		out.Body.Members = append(out.Body.Members, GroupMember{
			ID: m.ID.String(), Username: m.Username, DisplayName: m.DisplayName,
			Roles: v.userGrants(m.ID), Disabled: m.DisabledAt != nil, AddedAt: gm.AddedAt,
		})
	}
	sortMembers(out.Body.Members)
	out.Body.Roles = v.subjectGrants("group", id)
	out.Body.Policies = v.subjectPolicies("group", id)
	return out, nil
}

func sortMembers(ms []GroupMember) {
	slices.SortFunc(ms, func(a, b GroupMember) int { return compareFold(a.Username, b.Username) })
}

func (s *Service) getGroup(ctx context.Context, in *GroupPath) (*GroupDetailOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.groups", policy.View); err != nil {
		return nil, err
	}
	id, err := parseID(in.Group, "user group")
	if err != nil {
		return nil, err
	}
	return s.groupDetail(ctx, acc.Org.ID, id)
}

func validGroupName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= 64
}

// CreateGroupInput creates a user group.
type CreateGroupInput struct {
	Org  string `path:"org"`
	Body struct {
		Name        string   `json:"name" minLength:"1" maxLength:"64"`
		Description string   `json:"description,omitempty" maxLength:"200"`
		Members     []string `json:"members,omitempty" doc:"Usernames"`
	}
}

func (s *Service) createGroup(ctx context.Context, in *CreateGroupInput) (*GroupDetailOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.groups", policy.Edit); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Body.Name)
	var fields []apierr.FieldError
	if !validGroupName(name) {
		fields = append(fields, apierr.Field("body.name", "invalid_name", "1–64 characters"))
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var users []uuid.UUID
	for i, u := range in.Body.Members {
		m, ok := v.memberByName(strings.TrimSpace(u))
		if !ok {
			fields = append(fields, apierr.Field("body.members["+strconv.Itoa(i)+"]", CodeNotMember, "not a user of this organization"))
			continue
		}
		users = append(users, m.ID)
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	id := uuid.NewV7()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateGroup(ctx, gen.CreateGroupParams{ID: id, OrgID: acc.Org.ID, Name: name, Description: strings.TrimSpace(in.Body.Description)}); err != nil {
			return err
		}
		for _, u := range users {
			if err := q.AddGroupMember(ctx, gen.AddGroupMemberParams{GroupID: id, UserID: u}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionGroupCreate, ResourceType: "group", Resource: name})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "group name taken", apierr.Field("body.name", apierr.CodeNameTaken, "group name taken"))
	}
	if err != nil {
		return nil, fail(err)
	}
	return s.groupDetail(ctx, acc.Org.ID, id)
}

// UpdateGroupInput renames a user group.
type UpdateGroupInput struct {
	Org   string `path:"org"`
	Group string `path:"group"`
	Body  struct {
		Name        *string `json:"name,omitempty" minLength:"1" maxLength:"64"`
		Description *string `json:"description,omitempty" maxLength:"200"`
		version.Given
	}
}

func (s *Service) updateGroup(ctx context.Context, in *UpdateGroupInput) (*GroupDetailOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.groups", policy.Edit); err != nil {
		return nil, err
	}
	id, err := parseID(in.Group, "user group")
	if err != nil {
		return nil, err
	}
	g, err := s.DB.GetGroup(ctx, gen.GetGroupParams{OrgID: acc.Org.ID, ID: id})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("user group")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := version.Check(in.Body.Version, groupVersion(g.Name, g.Description)); err != nil {
		return nil, err
	}
	name, desc := g.Name, g.Description
	if in.Body.Name != nil {
		name = strings.TrimSpace(*in.Body.Name)
		if !validGroupName(name) {
			return nil, apierr.Invalid(apierr.Field("body.name", "invalid_name", "1–64 characters"))
		}
	}
	if in.Body.Description != nil {
		desc = strings.TrimSpace(*in.Body.Description)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.UpdateGroup(ctx, gen.UpdateGroupParams{OrgID: acc.Org.ID, ID: id, Name: name, Description: desc}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionGroupUpdate, ResourceType: "group", Resource: name,
			Detail: map[string]any{"previous_name": g.Name},
		})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "group name taken", apierr.Field("body.name", apierr.CodeNameTaken, "group name taken"))
	}
	if err != nil {
		return nil, fail(err)
	}
	return s.groupDetail(ctx, acc.Org.ID, id)
}

func (s *Service) deleteGroup(ctx context.Context, in *GroupPath) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.groups", policy.Edit); err != nil {
		return nil, err
	}
	id, err := parseID(in.Group, "user group")
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		g, err := q.GetGroup(ctx, gen.GetGroupParams{OrgID: acc.Org.ID, ID: id})
		if db.IsNotFound(err) {
			return apierr.NotFound("user group")
		}
		if err != nil {
			return err
		}
		// Grants name the group without a foreign key; remove them with it.
		if err := q.DeleteRoleBindingsForSubject(ctx, gen.DeleteRoleBindingsForSubjectParams{OrgID: acc.Org.ID, SubjectType: "group", SubjectID: id}); err != nil {
			return err
		}
		if err := q.DeletePathPoliciesForSubject(ctx, gen.DeletePathPoliciesForSubjectParams{OrgID: acc.Org.ID, SubjectType: "group", SubjectID: id}); err != nil {
			return err
		}
		if err := q.DeleteGroup(ctx, gen.DeleteGroupParams{OrgID: acc.Org.ID, ID: id}); err != nil {
			return err
		}
		if err := checkAdmins(ctx, q, acc.Org.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionGroupDelete, ResourceType: "group", Resource: g.Name})
	})
	if err != nil {
		return nil, fail(err)
	}
	return nil, nil
}

// GroupMemberInput adds a user to a group.
type GroupMemberInput struct {
	Org   string `path:"org"`
	Group string `path:"group"`
	Body  struct {
		User string `json:"user" minLength:"1" doc:"Username"`
	}
}

// GroupMemberPath selects a user in a group.
type GroupMemberPath struct {
	Org   string `path:"org"`
	Group string `path:"group"`
	User  string `path:"user" doc:"Username"`
}

func (s *Service) addGroupMember(ctx context.Context, in *GroupMemberInput) (*struct{}, error) {
	return nil, s.changeGroupMember(ctx, in.Org, in.Group, in.Body.User, true)
}

func (s *Service) removeGroupMember(ctx context.Context, in *GroupMemberPath) (*struct{}, error) {
	return nil, s.changeGroupMember(ctx, in.Org, in.Group, in.User, false)
}

func (s *Service) changeGroupMember(ctx context.Context, org, group, user string, add bool) error {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return err
	}
	if err := acc.Require("members.groups", policy.Edit); err != nil {
		return err
	}
	id, err := parseID(group, "user group")
	if err != nil {
		return err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return apierr.Internal(err)
	}
	g, ok := v.groupByID[id]
	if !ok {
		return apierr.NotFound("user group")
	}
	m, ok := v.memberByName(strings.TrimSpace(user))
	if !ok {
		if add {
			return apierr.Invalid(apierr.Field("body.user", CodeNotMember, "not a user of this organization"))
		}
		return apierr.NotFound("user")
	}
	action := audit.ActionGroupMemberRemove
	if add {
		action = audit.ActionGroupMemberAdd
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if add {
			if err := q.AddGroupMember(ctx, gen.AddGroupMemberParams{GroupID: id, UserID: m.ID}); err != nil {
				return err
			}
		} else {
			n, err := q.RemoveGroupMember(ctx, gen.RemoveGroupMemberParams{GroupID: id, UserID: m.ID})
			if err != nil {
				return err
			}
			if n == 0 {
				return apierr.NotFound("group member")
			}
			if err := checkAdmins(ctx, q, acc.Org.ID); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: action, ResourceType: "group", Resource: g.Name,
			Detail: map[string]any{"user": m.Username},
		})
	})
	if err != nil {
		return fail(err)
	}
	return nil
}
