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

// Agent is the authorization the caller is held to, or nil when a user or
// machine identity acts itself. Settings reach every project, so checks of a
// settings item that is about one project ask Agent as well; Paths does so
// by itself.
func (a *Access) Agent() *auth.Agent {
	if a.Principal == nil {
		return nil
	}
	return a.Principal.Agent
}

// Loader builds Access values from the database.
type Loader struct{ DB *db.DB }

// ForOrg resolves the caller's access to the organization with the given slug.
// Callers that are not active members get 403; unknown organizations get 404.
// Machine identities get the path policies granted to them and no settings.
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
	return l.ForPrincipal(ctx, org, p)
}

// ForPrincipal resolves the access of p in org, for the caller or for someone
// acting later on their behalf, such as the submitter of an approved request.
func (l *Loader) ForPrincipal(ctx context.Context, org gen.Org, p *auth.Principal) (*Access, error) {
	if p.Machine != nil {
		return l.forMachine(ctx, org, p)
	}
	// An agent works in the one organization the user chose for it.
	if p.Agent != nil && p.Agent.OrgID != org.ID {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "the authorization does not include this organization")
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
	paths, err := l.paths(ctx, rows)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if p.Agent != nil {
		settings = settings.forAgent(p.Agent)
		paths.agent = p.Agent
	}
	return &Access{Org: org, Principal: p, Settings: settings, Paths: paths, GroupIDs: groups}, nil
}

// paths evaluates rows, with the objects single-use rules were used on.
func (l *Loader) paths(ctx context.Context, rows []gen.ListPathPoliciesForSubjectsRow) (*Paths, error) {
	p := NewPaths(toRules(rows))
	ids := p.SingleUse()
	if len(ids) == 0 {
		return p, nil
	}
	uses, err := l.DB.ListPathPolicyUses(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, u := range uses {
		p.SetUsed(u.PolicyID, u.Object)
	}
	return p, nil
}

// Subject rebuilds the principal of a user or machine identity recorded
// earlier, as they are now. A deleted or disabled subject is an error.
func (l *Loader) Subject(ctx context.Context, org gen.Org, subjectType string, id uuid.UUID) (*auth.Principal, error) {
	if subjectType == "machine" {
		m, err := l.DB.GetMachineIdentityByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if m.OrgID != org.ID {
			return nil, apierr.Forbidden()
		}
		return &auth.Principal{Machine: &auth.Machine{ID: m.ID, OrgID: m.OrgID, Name: m.Name, Kind: m.Kind}}, nil
	}
	u, err := l.DB.GetUserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u.DisabledAt != nil {
		return nil, apierr.Forbidden()
	}
	return &auth.Principal{UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName, IsInstanceAdmin: u.IsInstanceAdmin}, nil
}

// forMachine resolves a machine identity's access: no settings at all, and
// the path policies granted to the identity. An identity belongs to one
// organization and is refused everywhere else.
func (l *Loader) forMachine(ctx context.Context, org gen.Org, p *auth.Principal) (*Access, error) {
	if p.Machine.OrgID != org.ID {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "not a member of this organization")
	}
	rows, err := l.DB.ListPathPoliciesForSubjects(ctx, gen.ListPathPoliciesForSubjectsParams{
		OrgID: org.ID, UserID: uuid.Nil(), GroupIds: []uuid.UUID{}, MachineID: p.Machine.ID,
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	paths, err := l.paths(ctx, rows)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &Access{Org: org, Principal: p, Settings: NewSettings(), Paths: paths, GroupIDs: []uuid.UUID{}}, nil
}

// PathsFromRows evaluates path policies loaded outside a request, such as
// those of every member when choosing who gets an expiry reminder.
func PathsFromRows(rows []gen.ListPathPoliciesForSubjectsRow) *Paths { return NewPaths(toRules(rows)) }

func toRules(rows []gen.ListPathPoliciesForSubjectsRow) []Rule {
	rules := make([]Rule, 0, len(rows))
	for _, r := range rows {
		if ResourceKind(r.Scope) != "" {
			kind, name, ok := ParseResourceScope(r.Scope)
			if !ok {
				continue
			}
			acts := make([]Action, 0, len(r.Actions))
			for _, a := range r.Actions {
				if slices.Contains(Actions[kind], Action(a)) {
					acts = append(acts, Action(a))
				}
			}
			rules = append(rules, Rule{ID: r.ID, ProjectID: r.ProjectID, Kind: kind, Name: name, Actions: acts, SingleUse: r.SingleUse})
			continue
		}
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
		rules = append(rules, Rule{ID: r.ID, ProjectID: r.ProjectID, Scope: sc, Actions: acts, SingleUse: r.SingleUse})
	}
	return rules
}

// CanIn is Settings.Can for an item that is used on something in a project:
// settings reach every project, an agent's authorization perhaps not.
func (a *Access) CanIn(project uuid.UUID, item string, want Level) bool {
	return a.Agent().AllowsProject(project) && a.Settings.Can(item, want)
}

// Require returns 403 unless the caller holds want on the settings item.
func (a *Access) Require(item string, want Level) error {
	if a.Settings.Can(item, want) {
		return nil
	}
	return apierr.Forbidden()
}
