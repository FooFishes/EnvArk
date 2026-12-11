package policy

import (
	"context"
	"net/http"
	"slices"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// Access is everything a principal may do inside one organization.
type Access struct {
	Org       gen.Org
	Principal *auth.Principal
	Settings  *Settings
	Paths     *Paths
	GroupIDs  []uuid.UUID
}

// Loader builds Access values from the database.
type Loader struct{ DB *db.DB }

// ForOrg resolves the caller's access to the organization with the given slug.
// Callers that are not active members get 403; unknown organizations get 404.
func (l *Loader) ForOrg(ctx context.Context, slug string) (*Access, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	org, err := l.DB.GetOrgBySlug(ctx, slug)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("organization")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	m, err := l.DB.GetOrgMember(ctx, gen.GetOrgMemberParams{OrgID: org.ID, UserID: p.UserID})
	if db.IsNotFound(err) || (err == nil && m.DisabledAt != nil) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "not a member of this organization")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	groups, err := l.DB.ListUserGroupIDs(ctx, gen.ListUserGroupIDsParams{UserID: p.UserID, OrgID: org.ID})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	settings := NewSettings()
	if p.IsInstanceAdmin {
		settings.AddInstanceAdmin()
	}
	bindings, err := l.DB.ListRoleBindingsForSubjects(ctx, gen.ListRoleBindingsForSubjectsParams{OrgID: org.ID, UserID: p.UserID, GroupIds: groups})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	for _, b := range bindings {
		if b.BuiltinRole != nil {
			settings.AddBuiltin(*b.BuiltinRole)
		} else {
			settings.AddCustom(b.Permissions)
		}
	}
	rows, err := l.DB.ListPathPoliciesForSubjects(ctx, gen.ListPathPoliciesForSubjectsParams{OrgID: org.ID, UserID: p.UserID, GroupIds: groups, MachineID: uuid.Nil()})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	rules := make([]Rule, 0, len(rows))
	for _, r := range rows {
		sc, err := ParseScope(r.Scope)
		if err != nil {
			continue
		}
		acts := make([]Action, 0, len(r.Actions))
		for _, a := range r.Actions {
			if slices.Contains(AllActions, Action(a)) {
				acts = append(acts, Action(a))
			}
		}
		rules = append(rules, Rule{ID: r.ID, ProjectID: r.ProjectID, Scope: sc, Actions: acts})
	}
	return &Access{Org: org, Principal: p, Settings: settings, Paths: NewPaths(rules), GroupIDs: groups}, nil
}

// Require returns 403 unless the caller holds want on the settings item.
func (a *Access) Require(item string, want Level) error {
	if a.Settings.Can(item, want) {
		return nil
	}
	return apierr.Forbidden()
}
