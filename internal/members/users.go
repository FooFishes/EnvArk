package members

import (
	"context"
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
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Register adds every operation of the package to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		if len(op.Tags) == 0 {
			op.Tags = []string{"members"}
		}
		return op
	}
	const o = "/orgs/{org}"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listMembers", Method: http.MethodGet, Path: o + "/members", Summary: "List the users of an organization"}), s.listMembers)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createMember", Method: http.MethodPost, Path: o + "/members", Summary: "Add a user to an organization", DefaultStatus: http.StatusCreated}), s.createMember)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getMember", Method: http.MethodGet, Path: o + "/members/{user}", Summary: "Get a user with roles, groups and effective permissions"}), s.getMember)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "disableMember", Method: http.MethodPost, Path: o + "/members/{user}/disable", Summary: "Disable a user and end their sessions; a user of several organizations is only barred from this one", DefaultStatus: http.StatusNoContent}), s.disableMember)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "enableMember", Method: http.MethodPost, Path: o + "/members/{user}/enable", Summary: "Enable a disabled user", DefaultStatus: http.StatusNoContent}), s.enableMember)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "resetMemberPassword", Method: http.MethodPut, Path: o + "/members/{user}/password", Summary: "Set a user's password and end their logins", Description: "Needs a recent verification. The user's other login methods stay."}), s.resetPassword)
	registerGroups(api, reg, s)
	registerRoles(api, reg, s)
	registerPolicies(api, reg, s)
	registerEmail(api, reg, s)
	registerInvitations(api, reg, s)
	registerInstanceAdmins(api, s)
}

// OrgPath selects an organization.
type OrgPath struct {
	Org string `path:"org" doc:"Organization slug"`
}

// MemberPath selects a user of an organization.
type MemberPath struct {
	Org  string `path:"org" doc:"Organization slug"`
	User string `path:"user" doc:"Username"`
}

// MemberSummary is one row of the user list.
type MemberSummary struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	DisplayName string     `json:"display_name"`
	Email       string     `json:"email,omitempty"`
	Roles       []Grant    `json:"roles"`
	Groups      []Ref      `json:"groups"`
	MFA         []string   `json:"mfa" doc:"Bound second factors, e.g. totp"`
	HasPassword bool       `json:"has_password"`
	Identities  []Ref      `json:"identities" doc:"The identity providers the user can log in through"`
	Disabled    bool       `json:"disabled"`
	Shared      bool       `json:"shared" doc:"The account also belongs to other organizations: only the user or an instance administrator changes its email and password, and disabling it bars it from this organization alone"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
	JoinedAt    time.Time  `json:"joined_at"`
	version.Field
}

// memberVersion covers what an administrator changes on a user's page.
func memberVersion(m MemberSummary) string { return version.Of(m.Email) }

// unclaimed tells whether the user has no login method yet: the first login
// with the verified email, through an identity provider or a mailed link,
// makes the account theirs.
func (m MemberSummary) unclaimed() bool {
	return !m.HasPassword && len(m.Identities) == 0 && !slices.Contains(m.MFA, "passkey")
}

// Error codes of the email of a user without a password.
const (
	// CodeEmailRequired: without a password only the email identifies them.
	CodeEmailRequired = "email_required"
	// CodeEmailTaken: another account names the email, so the first login
	// could not tell the two apart.
	CodeEmailTaken = "email_taken"
)

func errEmailTaken() apierr.FieldError {
	return apierr.Field("body.email", CodeEmailTaken, "another account has this email")
}

// disabled tells whether a user cannot enter the organization: their account
// is disabled, or only their membership here.
func disabled(m gen.ListOrgMembersRow) bool { return m.DisabledAt != nil || m.MemberDisabledAt != nil }

func (v *orgView) memberSummary(m gen.ListOrgMembersRow) MemberSummary {
	out := MemberSummary{
		ID: m.ID.String(), Username: m.Username, DisplayName: m.DisplayName,
		Roles: v.userGrants(m.ID), Groups: []Ref{}, MFA: []string{},
		Disabled: disabled(m), Shared: m.OrgCount > 1, LastLoginAt: m.LastLoginAt, JoinedAt: m.JoinedAt,
	}
	if m.Email != nil {
		out.Email = *m.Email
	}
	for _, g := range v.userGroups[m.ID] {
		out.Groups = append(out.Groups, *v.groupRef(g))
	}
	if m.TotpEnabledAt != nil {
		out.MFA = append(out.MFA, "totp")
	}
	out.Identities = append([]Ref{}, v.identities[m.ID]...)
	if l, ok := v.logins[m.ID]; ok {
		out.HasPassword = l.HasPassword
		if l.PasskeyCount > 0 {
			out.MFA = append(out.MFA, "passkey")
		}
	}
	out.Version = memberVersion(out)
	return out
}

// MembersOutput lists users.
type MembersOutput struct {
	Body struct {
		Members []MemberSummary `json:"members"`
	}
}

func (s *Service) listMembers(ctx context.Context, in *OrgPath) (*MembersOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.users", policy.View); err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &MembersOutput{}
	out.Body.Members = make([]MemberSummary, 0, len(v.members))
	for _, m := range v.members {
		out.Body.Members = append(out.Body.Members, v.memberSummary(m))
	}
	return out, nil
}

// CreateMemberInput adds an account to the organization.
type CreateMemberInput struct {
	Org  string `path:"org"`
	Body struct {
		Username    string   `json:"username" minLength:"1" maxLength:"64"`
		Email       string   `json:"email,omitempty" maxLength:"254" doc:"Required without a password: the first login with this verified email makes the account the user's"`
		DisplayName string   `json:"display_name,omitempty" maxLength:"64"`
		Password    string   `json:"password,omitempty" maxLength:"256" doc:"Initial password. Without one the user first logs in through an identity provider or a mailed link"`
		Roles       []string `json:"roles,omitempty" doc:"org_admin, auditor or custom role ids; member is implied"`
		Groups      []string `json:"groups,omitempty" doc:"User group ids"`
	}
}

// MemberOutput returns one user.
type MemberOutput struct {
	Body MemberSummary
}

func (s *Service) createMember(ctx context.Context, in *CreateMemberInput) (*MemberOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.users", policy.Edit); err != nil {
		return nil, err
	}
	if err := requireGrants(acc, in.Body.Roles, in.Body.Groups); err != nil {
		return nil, err
	}
	b := in.Body
	username := strings.TrimSpace(b.Username)
	email := strings.TrimSpace(b.Email)
	var fields []apierr.FieldError
	if !instance.ValidUsername(username) {
		fields = append(fields, apierr.Field("body.username", "invalid_username", "letters, digits, '.', '_' and '-'"))
	}
	if email != "" && !instance.ValidEmail(email) {
		fields = append(fields, apierr.Field("body.email", "invalid_email", "not an email address"))
	}
	switch {
	case b.Password != "":
		fields = append(fields, checkPassword(b.Password)...)
	case email == "":
		fields = append(fields, apierr.Field("body.email", CodeEmailRequired, "without a password the email identifies the user at the first login"))
	default:
		n, err := s.DB.CountOtherUsersByEmail(ctx, gen.CountOtherUsersByEmailParams{Email: email})
		if err != nil {
			return nil, apierr.Internal(err)
		}
		if n > 0 {
			fields = append(fields, errEmailTaken())
		}
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	roles, roleFields := v.parseRoles(b.Roles, "body.roles")
	fields = append(fields, roleFields...)
	groups, groupFields := v.parseGroups(b.Groups, "body.groups")
	fields = append(fields, groupFields...)
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	var hash *string
	if b.Password != "" {
		h, err := auth.HashPassword(b.Password)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		hash = &h
	}
	uid := uuid.NewV7()
	var emailPtr *string
	if email != "" {
		emailPtr = &email
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateUser(ctx, gen.CreateUserParams{
			ID: uid, Username: username, Email: emailPtr, DisplayName: strings.TrimSpace(b.DisplayName), PasswordHash: hash,
		}); err != nil {
			return err
		}
		if err := q.AddOrgMember(ctx, gen.AddOrgMemberParams{OrgID: acc.Org.ID, UserID: uid}); err != nil {
			return err
		}
		for _, r := range roles {
			if err := q.CreateRoleBinding(ctx, r.binding(acc.Org.ID, "user", uid)); err != nil {
				return err
			}
		}
		for _, g := range groups {
			if err := q.AddGroupMember(ctx, gen.AddGroupMemberParams{GroupID: g, UserID: uid}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionMemberCreate, ResourceType: "user", Resource: username})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "username taken", apierr.Field("body.username", apierr.CodeNameTaken, "username taken"))
	}
	if err != nil {
		return nil, fail(err)
	}
	v, err = loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return &MemberOutput{Body: v.memberSummary(v.memberByID[uid])}, nil
}

// requireGrants checks that the caller may give a new user the roles and
// user groups.
func requireGrants(acc *policy.Access, roles, groups []string) error {
	if len(roles) > 0 {
		if err := acc.Require("members.roles", policy.Edit); err != nil {
			return err
		}
	}
	if len(groups) > 0 {
		return acc.Require("members.groups", policy.Edit)
	}
	return nil
}

// parseGroups resolves user group ids, with a field error for each unknown one.
func (v *orgView) parseGroups(ids []string, loc string) ([]uuid.UUID, []apierr.FieldError) {
	out := []uuid.UUID{}
	var fields []apierr.FieldError
	for i, g := range ids {
		id, err := uuid.Parse(g)
		if _, ok := v.groupByID[id]; err != nil || !ok {
			fields = append(fields, apierr.Field(loc+"["+strconv.Itoa(i)+"]", "group_not_found", "no such user group"))
			continue
		}
		out = append(out, id)
	}
	return out, fields
}

// GroupSummary is one row of the user group list.
type GroupSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MemberCount int    `json:"member_count"`
	RoleCount   int    `json:"role_count"`
	PolicyCount int    `json:"policy_count"`
	version.Field
}

// groupVersion covers what updateGroup changes.
func groupVersion(name, description string) string { return version.Of(name, description) }

func (v *orgView) groupSummary(g gen.UserGroup) GroupSummary {
	return GroupSummary{
		ID: g.ID.String(), Name: g.Name, Description: g.Description, Field: version.Field{Version: groupVersion(g.Name, g.Description)},
		MemberCount: len(v.groupMembers[g.ID]),
		RoleCount:   len(v.subjectGrants("group", g.ID)),
		PolicyCount: len(v.subjectPolicies("group", g.ID)),
	}
}

// MemberDetailOutput is the user detail page.
type MemberDetailOutput struct {
	Body struct {
		Member      MemberSummary     `json:"member"`
		Groups      []GroupSummary    `json:"groups"`
		Policies    []PolicyGrant     `json:"policies" doc:"Path policies that apply, with the group they come from"`
		Permissions map[string]string `json:"permissions" doc:"Effective settings permission per item (group.item → view or edit)"`
		IsSelf      bool              `json:"is_self"`
	}
}

func (s *Service) getMember(ctx context.Context, in *MemberPath) (*MemberDetailOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.users", policy.View); err != nil {
		return nil, err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	m, ok := v.memberByName(in.User)
	if !ok {
		return nil, apierr.NotFound("user")
	}
	out := &MemberDetailOutput{}
	out.Body.Member = v.memberSummary(m)
	out.Body.Groups = []GroupSummary{}
	for _, g := range v.userGroups[m.ID] {
		out.Body.Groups = append(out.Body.Groups, v.groupSummary(v.groupByID[g]))
	}
	out.Body.Policies = v.userPolicies(m.ID)
	out.Body.Permissions = v.userSettings(m.ID).Snapshot()
	out.Body.IsSelf = m.ID == acc.Principal.UserID
	return out, nil
}

func (s *Service) disableMember(ctx context.Context, in *MemberPath) (*struct{}, error) {
	return nil, s.setDisabled(ctx, in, true)
}

func (s *Service) enableMember(ctx context.Context, in *MemberPath) (*struct{}, error) {
	return nil, s.setDisabled(ctx, in, false)
}

func (s *Service) setDisabled(ctx context.Context, in *MemberPath, disable bool) error {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return err
	}
	if err := acc.Require("members.users", policy.Edit); err != nil {
		return err
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return apierr.Internal(err)
	}
	m, ok := v.memberByName(in.User)
	if !ok {
		return apierr.NotFound("user")
	}
	if err := guardTarget(acc.Principal, m, "cannot disable yourself"); err != nil {
		return err
	}
	if disabled(m) == disable {
		return nil
	}
	var at *time.Time
	action := audit.ActionMemberEnable
	if disable {
		now := time.Now()
		at = &now
		action = audit.ActionMemberDisable
	}
	shared := false
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.LockUser(ctx, m.ID); err != nil {
			return err
		}
		orgs, err := q.CountUserOrgs(ctx, m.ID)
		if err != nil {
			return err
		}
		shared = orgs > 1
		// An account of several organizations is only barred from this one.
		if shared || !disable {
			if err := q.SetOrgMemberDisabled(ctx, gen.SetOrgMemberDisabledParams{OrgID: acc.Org.ID, UserID: m.ID, DisabledAt: at}); err != nil {
				return err
			}
		}
		if !shared || (!disable && m.DisabledAt != nil) {
			if err := guardShared(acc.Principal, orgs); err != nil {
				return err
			}
			if err := q.SetUserDisabled(ctx, gen.SetUserDisabledParams{ID: m.ID, DisabledAt: at}); err != nil {
				return err
			}
		}
		if disable {
			if err := checkAdmins(ctx, q, acc.Org.ID); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: action, ResourceType: "user", Resource: m.Username})
	})
	if err != nil {
		return fail(err)
	}
	if disable && !shared {
		s.endAllLogins(ctx, m.ID, m.Username)
	}
	return nil
}

func equalFold(a, b string) bool { return strings.EqualFold(a, b) }

func compareFold(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
