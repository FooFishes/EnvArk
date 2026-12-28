// Package members serves the 成员与权限 area: users, user groups, custom
// roles with their grants, and path policies.
package members

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Service implements the member endpoints.
type Service struct {
	DB       *db.DB
	Keys     *seal.Keyring
	Sessions *auth.Sessions
	Access   *policy.Loader
	Identity *identity.Service
	Log      *slog.Logger
	// PublicURL is the Web console address that mailed links open, without a
	// trailing slash; empty when not configured.
	PublicURL string
}

// Built-in role identifiers. Custom roles are identified by their UUID.
const (
	RoleInstanceAdmin = "instance_admin"
	RoleOrgAdmin      = policy.RoleOrgAdmin
	RoleMember        = "member"
	RoleAuditor       = policy.RoleAuditor
)

// BuiltinRoles in display order.
var BuiltinRoles = []string{RoleInstanceAdmin, RoleOrgAdmin, RoleMember, RoleAuditor}

// Error codes specific to member management.
const (
	CodeLastOrgAdmin = "last_org_admin"
	CodeSelf         = "self_not_allowed"
	CodeNotMember    = "not_a_member"
	// CodeAccountShared: the account also belongs to other organizations, so
	// one organization's administrator cannot change it.
	CodeAccountShared = "account_shared"
)

// Ref names an object.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RoleRef names a role.
type RoleRef struct {
	ID      string `json:"id" doc:"instance_admin, org_admin, member, auditor, or a custom role id"`
	Name    string `json:"name" doc:"Custom role name; built-in roles repeat their id"`
	Builtin bool   `json:"builtin"`
}

// Grant is a role a user holds and where it comes from.
type Grant struct {
	Role      RoleRef `json:"role"`
	BindingID string  `json:"binding_id,omitempty" doc:"Absent for roles that follow from the account itself (member, instance_admin)"`
	Via       *Ref    `json:"via,omitempty" doc:"The user group the role comes from; absent when granted to the user"`
}

// Subject is who a role or path policy is granted to.
type Subject struct {
	Type string `json:"type" enum:"user,group,machine"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind tells machine identities apart.
	Kind string `json:"kind,omitempty" enum:"approle,oidc" doc:"Machine identities only: approle, or oidc for a federation trust rule"`
}

// SubjectGrant is a role binding seen from the role.
type SubjectGrant struct {
	BindingID string  `json:"binding_id,omitempty"`
	Subject   Subject `json:"subject"`
}

// Policy is a path policy.
type Policy struct {
	ID      string   `json:"id"`
	Subject Subject  `json:"subject"`
	Project Ref      `json:"project"`
	Scope   string   `json:"scope" doc:"environment:path, e.g. prod:/ai/*"`
	Actions []string `json:"actions"`
	// ExpiresAt and SingleUse make a temporary grant (临时授权).
	ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"The grant is taken back at this time"`
	SingleUse bool       `json:"single_use" doc:"The grant is taken back after its first use"`
	CreatedBy string     `json:"created_by" doc:"Who granted it; empty when unknown"`
	// Single-use grants allow each object in their scope once.
	Used      []string  `json:"used,omitempty" doc:"Single-use grants: the objects used, as prod:/db/PASSWORD or kms:release"`
	Objects   *int      `json:"objects,omitempty" doc:"Single-use grants: how many objects the scope covers"`
	CreatedAt time.Time `json:"created_at"`
}

// Temporary tells whether the grant is taken back by itself.
func (p Policy) Temporary() bool { return p.ExpiresAt != nil || p.SingleUse }

// PolicyGrant is a path policy that applies to a user and where it comes from.
type PolicyGrant struct {
	Policy
	Via *Ref `json:"via,omitempty" doc:"The user group the policy comes from; absent when granted to the user"`
}

// orgView is a snapshot of everything member-related in one organization.
// Organizations are small enough to load whole, which keeps every view consistent.
type orgView struct {
	members      []gen.ListOrgMembersRow
	memberByID   map[uuid.UUID]gen.ListOrgMembersRow
	groups       []gen.UserGroup
	groupByID    map[uuid.UUID]gen.UserGroup
	groupMembers map[uuid.UUID][]gen.UserGroupMember
	userGroups   map[uuid.UUID][]uuid.UUID
	roles        []gen.Role
	roleByID     map[uuid.UUID]gen.Role
	bindings     []gen.RoleBinding
	policies     []gen.ListOrgPathPoliciesRow
	machineByID  map[uuid.UUID]gen.ListOrgMachineSubjectsRow
	// logins says how each member logs in and which Passkeys they hold.
	logins map[uuid.UUID]gen.ListOrgMemberLoginsRow
	// identities are the identity providers each member has bound.
	identities map[uuid.UUID][]Ref
}

func loadView(ctx context.Context, q *gen.Queries, orgID uuid.UUID) (*orgView, error) {
	v := &orgView{
		memberByID:   map[uuid.UUID]gen.ListOrgMembersRow{},
		groupByID:    map[uuid.UUID]gen.UserGroup{},
		groupMembers: map[uuid.UUID][]gen.UserGroupMember{},
		userGroups:   map[uuid.UUID][]uuid.UUID{},
		roleByID:     map[uuid.UUID]gen.Role{},
		logins:       map[uuid.UUID]gen.ListOrgMemberLoginsRow{},
		identities:   map[uuid.UUID][]Ref{},
	}
	var err error
	if v.members, err = q.ListOrgMembers(ctx, orgID); err != nil {
		return nil, err
	}
	for _, m := range v.members {
		v.memberByID[m.ID] = m
	}
	if v.groups, err = q.ListGroups(ctx, orgID); err != nil {
		return nil, err
	}
	for _, g := range v.groups {
		v.groupByID[g.ID] = g
	}
	ms, err := q.ListOrgGroupMemberships(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if _, ok := v.memberByID[m.UserID]; !ok {
			continue
		}
		v.groupMembers[m.GroupID] = append(v.groupMembers[m.GroupID], m)
		v.userGroups[m.UserID] = append(v.userGroups[m.UserID], m.GroupID)
	}
	for uid := range v.userGroups {
		slices.SortFunc(v.userGroups[uid], func(a, b uuid.UUID) int {
			return compareFold(v.groupByID[a].Name, v.groupByID[b].Name)
		})
	}
	if v.roles, err = q.ListRoles(ctx, orgID); err != nil {
		return nil, err
	}
	for _, r := range v.roles {
		v.roleByID[r.ID] = r
	}
	if v.bindings, err = q.ListOrgRoleBindings(ctx, orgID); err != nil {
		return nil, err
	}
	if v.policies, err = q.ListOrgPathPolicies(ctx, orgID); err != nil {
		return nil, err
	}
	machines, err := q.ListOrgMachineSubjects(ctx, orgID)
	if err != nil {
		return nil, err
	}
	v.machineByID = make(map[uuid.UUID]gen.ListOrgMachineSubjectsRow, len(machines))
	for _, m := range machines {
		v.machineByID[m.ID] = m
	}
	logins, err := q.ListOrgMemberLogins(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for _, l := range logins {
		v.logins[l.ID] = l
	}
	identities, err := q.ListOrgMemberIdentities(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for _, d := range identities {
		v.identities[d.UserID] = append(v.identities[d.UserID], Ref{ID: d.IdpID.String(), Name: d.Name})
	}
	return v, nil
}

func (v *orgView) roleRef(b gen.RoleBinding) RoleRef {
	if b.BuiltinRole != nil {
		return RoleRef{ID: *b.BuiltinRole, Name: *b.BuiltinRole, Builtin: true}
	}
	if b.RoleID == nil {
		return RoleRef{}
	}
	return RoleRef{ID: b.RoleID.String(), Name: v.roleByID[*b.RoleID].Name}
}

func (v *orgView) groupRef(id uuid.UUID) *Ref {
	return &Ref{ID: id.String(), Name: v.groupByID[id].Name}
}

// userName is the username of a member; "" when unknown or not given.
func (v *orgView) userName(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return v.memberByID[*id].Username
}

func (v *orgView) subject(typ string, id uuid.UUID) Subject {
	s := Subject{Type: typ, ID: id.String()}
	switch typ {
	case "user":
		s.Name = v.memberByID[id].Username
	case "group":
		s.Name = v.groupByID[id].Name
	case "machine":
		m := v.machineByID[id]
		s.Name, s.Kind = m.Name, m.Kind
	}
	return s
}

// userGrants lists every role the user holds, directly or through groups.
func (v *orgView) userGrants(uid uuid.UUID) []Grant {
	m := v.memberByID[uid]
	var out []Grant
	if m.IsInstanceAdmin {
		out = append(out, Grant{Role: RoleRef{ID: RoleInstanceAdmin, Name: RoleInstanceAdmin, Builtin: true}})
	}
	groups := v.userGroups[uid]
	admin := false
	for _, b := range v.bindings {
		var via *Ref
		switch {
		case b.SubjectType == "user" && b.SubjectID == uid:
		case b.SubjectType == "group" && slices.Contains(groups, b.SubjectID):
			via = v.groupRef(b.SubjectID)
		default:
			continue
		}
		ref := v.roleRef(b)
		if ref.ID == RoleOrgAdmin || ref.ID == RoleAuditor {
			admin = true
		}
		out = append(out, Grant{Role: ref, BindingID: b.ID.String(), Via: via})
	}
	if !admin {
		// Everyone who is neither organization administrator nor auditor is a member.
		out = append(out, Grant{Role: RoleRef{ID: RoleMember, Name: RoleMember, Builtin: true}})
	}
	slices.SortStableFunc(out, func(a, b Grant) int { return roleRank(a.Role) - roleRank(b.Role) })
	return out
}

// holdsBuiltin reports whether the user holds a built-in organization role
// (org_admin, auditor), directly or through one of their groups.
func (v *orgView) holdsBuiltin(uid uuid.UUID, role string) bool {
	groups := v.userGroups[uid]
	for _, b := range v.bindings {
		if b.BuiltinRole == nil || *b.BuiltinRole != role {
			continue
		}
		if (b.SubjectType == "user" && b.SubjectID == uid) || (b.SubjectType == "group" && slices.Contains(groups, b.SubjectID)) {
			return true
		}
	}
	return false
}

func roleRank(r RoleRef) int {
	if i := slices.Index(BuiltinRoles, r.ID); i >= 0 && r.Builtin {
		return i
	}
	return len(BuiltinRoles)
}

// userSettings is the settings permission the user ends up with.
func (v *orgView) userSettings(uid uuid.UUID) *policy.Settings {
	st := policy.NewSettings()
	if v.memberByID[uid].IsInstanceAdmin {
		st.AddInstanceAdmin()
	}
	groups := v.userGroups[uid]
	for _, b := range v.bindings {
		if !(b.SubjectType == "user" && b.SubjectID == uid) && !(b.SubjectType == "group" && slices.Contains(groups, b.SubjectID)) {
			continue
		}
		if b.BuiltinRole != nil {
			st.AddBuiltin(*b.BuiltinRole)
		} else if b.RoleID != nil {
			st.AddCustom(v.roleByID[*b.RoleID].Permissions)
		}
	}
	return st
}

func (v *orgView) policy(p gen.ListOrgPathPoliciesRow) Policy {
	return Policy{
		ID: p.ID.String(), Subject: v.subject(p.SubjectType, p.SubjectID),
		Project: Ref{ID: p.ProjectID.String(), Name: p.ProjectName},
		Scope:   p.Scope, Actions: p.Actions, CreatedAt: p.CreatedAt,
		ExpiresAt: p.ExpiresAt, SingleUse: p.SingleUse, CreatedBy: v.userName(p.CreatedBy),
	}
}

// userPolicies lists the path policies that apply to the user.
func (v *orgView) userPolicies(uid uuid.UUID) []PolicyGrant {
	groups := v.userGroups[uid]
	out := []PolicyGrant{}
	for _, p := range v.policies {
		switch {
		case p.SubjectType == "user" && p.SubjectID == uid:
			out = append(out, PolicyGrant{Policy: v.policy(p)})
		case p.SubjectType == "group" && slices.Contains(groups, p.SubjectID):
			out = append(out, PolicyGrant{Policy: v.policy(p), Via: v.groupRef(p.SubjectID)})
		}
	}
	return out
}

func (v *orgView) subjectPolicies(typ string, id uuid.UUID) []Policy {
	out := []Policy{}
	for _, p := range v.policies {
		if p.SubjectType == typ && p.SubjectID == id {
			out = append(out, v.policy(p))
		}
	}
	return out
}

func (v *orgView) subjectGrants(typ string, id uuid.UUID) []Grant {
	out := []Grant{}
	for _, b := range v.bindings {
		if b.SubjectType == typ && b.SubjectID == id {
			out = append(out, Grant{Role: v.roleRef(b), BindingID: b.ID.String()})
		}
	}
	return out
}

func (v *orgView) memberByName(name string) (gen.ListOrgMembersRow, bool) {
	for _, m := range v.members {
		if equalFold(m.Username, name) {
			return m, true
		}
	}
	return gen.ListOrgMembersRow{}, false
}

// checkAdmins fails when the change left the organization without an
// enabled organization administrator. Call it inside the transaction.
func checkAdmins(ctx context.Context, q *gen.Queries, orgID uuid.UUID) error {
	return CheckOrgAdmins(ctx, q, orgID)
}

// CheckOrgAdmins fails with last_org_admin when the change made in the
// transaction left the organization without an enabled organization
// administrator who can log in. Call it inside the transaction, after the
// change: it locks the organization first, so concurrent changes are
// counted one after the other.
func CheckOrgAdmins(ctx context.Context, q *gen.Queries, orgID uuid.UUID) error {
	if err := q.LockOrgAdmins(ctx, orgID); err != nil {
		return err
	}
	n, err := q.CountActiveOrgAdmins(ctx, orgID)
	if err != nil {
		return err
	}
	if n == 0 {
		return apierr.Conflict(CodeLastOrgAdmin, "the organization needs at least one administrator")
	}
	return nil
}

// fail passes API problems through and hides everything else.
func fail(err error) error {
	if err == nil {
		return nil
	}
	var p *apierr.Problem
	if errors.As(err, &p) {
		return p
	}
	return apierr.Internal(err)
}

func parseID(s, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, apierr.NotFound(what)
	}
	return id, nil
}
