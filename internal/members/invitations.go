package members

import (
	"context"
	"net/http"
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
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// Error codes of invitations.
const (
	CodeUserNotFound   = "user_not_found"
	CodeAlreadyMember  = "already_member"
	CodeAlreadyInvited = "already_invited"
)

// invitationTTL is how long a user can answer an invitation.
const invitationTTL = 7 * 24 * time.Hour

func registerInvitations(api *httpapi.API, reg func(huma.Operation) huma.Operation, s *Service) {
	registerInviteLinks(api, s)
	const o, me = "/orgs/{org}/invitations", "/me/invitations"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listInvitations", Method: http.MethodGet, Path: o, Summary: "List the open invitations of an organization"}), s.listInvitations)
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "createInvitation", Method: http.MethodPost, Path: o, DefaultStatus: http.StatusCreated,
		Summary:     "Invite a person to an organization",
		Description: "By email, the person answers with the mailed link, with an account they have or a new one. By username, the existing user answers in the console. They join only once they accept; the roles and user groups are granted then.",
	}), s.createInvitation)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "withdrawInvitation", Method: http.MethodDelete, Path: o + "/{invitation}", Summary: "Withdraw an open invitation", DefaultStatus: http.StatusNoContent}), s.withdrawInvitation)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "resendInvitation", Method: http.MethodPost, Path: o + "/{invitation}/resend", Summary: "Mail a new link for an open invitation; the old one stops working"}), s.resendInvitation)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "listMyInvitations", Method: http.MethodGet, Path: me, Summary: "List the open invitations of the caller"}), s.listMyInvitations)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "acceptInvitation", Method: http.MethodPost, Path: me + "/{invitation}/accept", Summary: "Accept an invitation and join the organization"}), s.acceptInvitation)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "declineInvitation", Method: http.MethodPost, Path: me + "/{invitation}/decline", Summary: "Decline an invitation", DefaultStatus: http.StatusNoContent}), s.declineInvitation)
}

// Invitation is an open invitation as the organization's administrators see it.
type Invitation struct {
	ID        string    `json:"id"`
	Username  string    `json:"username,omitempty" doc:"The invited user; absent when invited by email"`
	Email     string    `json:"email,omitempty" doc:"The invited address; absent when invited by username"`
	Roles     []RoleRef `json:"roles" doc:"Granted on acceptance; empty for a plain member"`
	Groups    []Ref     `json:"groups" doc:"User groups joined on acceptance"`
	InvitedBy string    `json:"invited_by" doc:"Empty when unknown"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// MyInvitation is an open invitation as the invited user sees it.
type MyInvitation struct {
	ID        string    `json:"id"`
	OrgName   string    `json:"org_name"`
	Roles     []RoleRef `json:"roles" doc:"Granted on acceptance; empty for a plain member"`
	Groups    []Ref     `json:"groups" doc:"User groups joined on acceptance"`
	InvitedBy string    `json:"invited_by" doc:"Empty when unknown"`
	ExpiresAt time.Time `json:"expires_at"`
}

// InvitationsOutput lists an organization's open invitations.
type InvitationsOutput struct {
	Body struct {
		Invitations []Invitation `json:"invitations"`
	}
}

// MyInvitationsOutput lists the caller's open invitations.
type MyInvitationsOutput struct {
	Body struct {
		Invitations []MyInvitation `json:"invitations"`
	}
}

// invited resolves what an invitation grants, leaving out the custom roles
// and user groups deleted since.
func (v *orgView) invited(roles []string, groups []uuid.UUID) ([]roleChoice, []uuid.UUID) {
	var rs []roleChoice
	for _, id := range roles {
		if r, ok := v.parseRole(id); ok {
			rs = append(rs, r)
		}
	}
	var gs []uuid.UUID
	for _, id := range groups {
		if _, ok := v.groupByID[id]; ok {
			gs = append(gs, id)
		}
	}
	return rs, gs
}

func (v *orgView) invitedRefs(roles []string, groups []uuid.UUID) ([]RoleRef, []Ref) {
	rs, gs := v.invited(roles, groups)
	roleRefs, groupRefs := []RoleRef{}, []Ref{}
	for _, r := range rs {
		ref := RoleRef{ID: r.builtin, Name: r.name, Builtin: r.builtin != ""}
		if !ref.Builtin {
			ref.ID = r.custom.String()
		}
		roleRefs = append(roleRefs, ref)
	}
	for _, g := range gs {
		groupRefs = append(groupRefs, *v.groupRef(g))
	}
	return roleRefs, groupRefs
}

func (s *Service) listInvitations(ctx context.Context, in *OrgPath) (*InvitationsOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.users", policy.View); err != nil {
		return nil, err
	}
	rows, err := s.DB.ListOrgInvitations(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &InvitationsOutput{}
	out.Body.Invitations = make([]Invitation, 0, len(rows))
	for _, r := range rows {
		roles, groups := v.invitedRefs(r.Roles, r.Groups)
		out.Body.Invitations = append(out.Body.Invitations, Invitation{
			ID: r.ID.String(), Username: r.Username, Email: r.Email, Roles: roles, Groups: groups,
			InvitedBy: r.InvitedBy, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt,
		})
	}
	return out, nil
}

// CreateInvitationInput invites an email address or an existing user.
type CreateInvitationInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body struct {
		Email    string   `json:"email,omitempty" maxLength:"254" doc:"The address to mail the invitation to; either this or username"`
		Username string   `json:"username,omitempty" maxLength:"64" doc:"An existing user of the instance; either this or email"`
		Roles    []string `json:"roles,omitempty" doc:"org_admin, auditor or custom role ids; member is implied"`
		Groups   []string `json:"groups,omitempty" doc:"User group ids"`
	}
}

// InvitationOutput returns one invitation and what became of its mail.
type InvitationOutput struct {
	Body struct {
		Invitation
		MailSent bool   `json:"mail_sent"`
		Token    string `json:"token,omitempty" doc:"Of an email invitation whose mail was not sent: hand the console address /invite/{token} to the person instead. Shown only now"`
	}
}

func (s *Service) createInvitation(ctx context.Context, in *CreateInvitationInput) (*InvitationOutput, error) {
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
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	roles, fields := v.parseRoles(in.Body.Roles, "body.roles")
	groups, groupFields := v.parseGroups(in.Body.Groups, "body.groups")
	fields = append(fields, groupFields...)
	email, username := strings.TrimSpace(in.Body.Email), strings.TrimSpace(in.Body.Username)
	var user gen.User
	if email != "" {
		fields = append(fields, v.checkInvitedEmail(email)...)
		if username != "" {
			fields = append(fields, apierr.Field("body.username", "email_or_username", "invite by email or by username, not both"))
		}
	} else {
		user, err = s.DB.GetUserByUsername(ctx, username)
		switch {
		case db.IsNotFound(err):
			fields = append(fields, apierr.Field("body.username", CodeUserNotFound, "no such user"))
		case err != nil:
			return nil, apierr.Internal(err)
		default:
			if _, ok := v.memberByID[user.ID]; ok {
				fields = append(fields, apierr.Field("body.username", CodeAlreadyMember, "already a user of this organization"))
			} else if user.DisabledAt != nil {
				fields = append(fields, apierr.Field("body.username", CodeUserDisabled, "the user is disabled"))
			}
		}
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	roleIDs := []string{}
	for _, r := range roles {
		if r.builtin != "" {
			roleIDs = append(roleIDs, r.builtin)
		} else {
			roleIDs = append(roleIDs, r.custom.String())
		}
	}
	now := time.Now()
	expires := now.Add(invitationTTL)
	id, by := uuid.NewV7(), acc.Principal.UserID
	token, hash := identity.NewLinkToken()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		var n int64
		var err error
		field, resource := "body.email", email
		if email != "" {
			n, err = q.CreateEmailInvitation(ctx, gen.CreateEmailInvitationParams{
				ID: id, OrgID: acc.Org.ID, Email: email, TokenHash: hash, Roles: roleIDs, Groups: groups, InvitedBy: &by, ExpiresAt: expires,
			})
		} else {
			field, resource = "body.username", user.Username
			n, err = q.CreateOrgInvitation(ctx, gen.CreateOrgInvitationParams{
				ID: id, OrgID: acc.Org.ID, UserID: &user.ID, Roles: roleIDs, Groups: groups, InvitedBy: &by, ExpiresAt: expires,
			})
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.Invalid(apierr.Field(field, CodeAlreadyInvited, "there is an open invitation"))
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionMemberInvite, ResourceType: "user", Resource: resource})
	})
	if err != nil {
		return nil, fail(err)
	}
	m := inviteMail{org: acc.Org.Name, by: acc.Principal.Username, to: email, token: token, lang: i18n.FromContext(ctx)}
	if email == "" {
		m.token = ""
		if user.Email != nil {
			m.to = *user.Email
		}
		if user.Language != nil {
			m.lang, _ = i18n.Parse(*user.Language)
		}
	}
	out := &InvitationOutput{}
	out.Body.Invitation = Invitation{
		ID: id.String(), Username: user.Username, Email: email, InvitedBy: acc.Principal.Username, CreatedAt: now, ExpiresAt: expires,
	}
	out.Body.Roles, out.Body.Groups = v.invitedRefs(roleIDs, groups)
	if out.Body.MailSent = s.sendInvite(ctx, m); !out.Body.MailSent {
		out.Body.Token = m.token
	}
	return out, nil
}

// checkInvitedEmail refuses an address no mail can be sent to and one a user
// of the organization already has.
func (v *orgView) checkInvitedEmail(email string) []apierr.FieldError {
	if !instance.ValidEmail(email) {
		return []apierr.FieldError{apierr.Field("body.email", "invalid_email", "not an email address")}
	}
	for _, m := range v.members {
		if m.Email != nil && equalFold(strings.TrimSpace(*m.Email), email) {
			return []apierr.FieldError{apierr.Field("body.email", CodeAlreadyMember, "already a user of this organization")}
		}
	}
	return nil
}

func (s *Service) resendInvitation(ctx context.Context, in *InvitationPath) (*InvitationOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.users", policy.Edit); err != nil {
		return nil, err
	}
	id, err := parseID(in.Invitation, "invitation")
	if err != nil {
		return nil, err
	}
	token, hash := identity.NewLinkToken()
	var inv gen.OrgInvitation
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inv, err = q.RenewEmailInvitation(ctx, gen.RenewEmailInvitationParams{ID: id, OrgID: acc.Org.ID, TokenHash: hash, ExpiresAt: time.Now().Add(invitationTTL)})
		if db.IsNotFound(err) {
			return apierr.NotFound("invitation")
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionMemberInvite, ResourceType: "user", Resource: *inv.Email})
	})
	if err != nil {
		return nil, fail(err)
	}
	v, err := loadView(ctx, s.DB.Queries, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &InvitationOutput{}
	out.Body.Invitation = Invitation{ID: inv.ID.String(), Email: *inv.Email, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt}
	if inv.InvitedBy != nil {
		if by, err := s.DB.GetUserByID(ctx, *inv.InvitedBy); err == nil {
			out.Body.InvitedBy = by.Username
		}
	}
	out.Body.Roles, out.Body.Groups = v.invitedRefs(inv.Roles, inv.Groups)
	m := inviteMail{org: acc.Org.Name, by: acc.Principal.Username, to: *inv.Email, token: token, lang: i18n.FromContext(ctx)}
	if out.Body.MailSent = s.sendInvite(ctx, m); !out.Body.MailSent {
		out.Body.Token = token
	}
	return out, nil
}

// InvitationPath selects an invitation of an organization.
type InvitationPath struct {
	Org        string `path:"org" doc:"Organization slug"`
	Invitation string `path:"invitation" doc:"Invitation id"`
}

func (s *Service) withdrawInvitation(ctx context.Context, in *InvitationPath) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.users", policy.Edit); err != nil {
		return nil, err
	}
	id, err := parseID(in.Invitation, "invitation")
	if err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inv, err := q.TakeOrgInvitation(ctx, gen.TakeOrgInvitationParams{ID: id, OrgID: acc.Org.ID})
		if db.IsNotFound(err) {
			return apierr.NotFound("invitation")
		}
		if err != nil {
			return err
		}
		resource := ""
		if inv.Email != nil {
			resource = *inv.Email
		} else {
			user, err := q.GetUserByID(ctx, *inv.UserID)
			if err != nil {
				return err
			}
			resource = user.Username
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionMemberInviteWithdraw, ResourceType: "user", Resource: resource})
	})
	return nil, fail(err)
}

// invitee is the caller as the user who answers invitations.
func invitee(ctx context.Context) (*auth.Principal, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	if p.IsMachine() {
		return nil, apierr.Forbidden()
	}
	return p, nil
}

func (s *Service) listMyInvitations(ctx context.Context, _ *struct{}) (*MyInvitationsOutput, error) {
	p, err := invitee(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListUserInvitations(ctx, &p.UserID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &MyInvitationsOutput{}
	out.Body.Invitations = make([]MyInvitation, 0, len(rows))
	for _, r := range rows {
		v, err := loadView(ctx, s.DB.Queries, r.OrgID)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		roles, groups := v.invitedRefs(r.Roles, r.Groups)
		out.Body.Invitations = append(out.Body.Invitations, MyInvitation{
			ID: r.ID.String(), OrgName: r.OrgName, Roles: roles, Groups: groups, InvitedBy: r.InvitedBy, ExpiresAt: r.ExpiresAt,
		})
	}
	return out, nil
}

// MyInvitationPath selects an invitation of the caller.
type MyInvitationPath struct {
	Invitation string `path:"invitation" doc:"Invitation id"`
}

// JoinedOutput is the organization the caller joined.
type JoinedOutput struct {
	Body identity.OrgRef
}

func (s *Service) acceptInvitation(ctx context.Context, in *MyInvitationPath) (*JoinedOutput, error) {
	out := &JoinedOutput{}
	err := s.answer(ctx, in, audit.ActionMemberJoin, func(q *gen.Queries, p *auth.Principal, inv gen.OrgInvitation) (err error) {
		out.Body, err = join(ctx, q, p.UserID, inv)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// join makes the user a member of the organization that invited them, with
// the roles and user groups the invitation grants.
func join(ctx context.Context, q *gen.Queries, uid uuid.UUID, inv gen.OrgInvitation) (identity.OrgRef, error) {
	var none identity.OrgRef
	// An administrator changing the account waits, then finds it shared.
	if err := q.LockUser(ctx, uid); err != nil {
		return none, err
	}
	v, err := loadView(ctx, q, inv.OrgID)
	if err != nil {
		return none, err
	}
	// Also one the organization disabled: an invitation does not let them in again.
	if _, ok := v.memberByID[uid]; ok {
		return none, apierr.Conflict(CodeAlreadyMember, "already a user of this organization")
	}
	if err := q.AddOrgMember(ctx, gen.AddOrgMemberParams{OrgID: inv.OrgID, UserID: uid}); err != nil {
		return none, err
	}
	roles, groups := v.invited(inv.Roles, inv.Groups)
	for _, r := range roles {
		if err := q.CreateRoleBinding(ctx, r.binding(inv.OrgID, "user", uid)); err != nil {
			return none, err
		}
	}
	for _, g := range groups {
		if err := q.AddGroupMember(ctx, gen.AddGroupMemberParams{GroupID: g, UserID: uid}); err != nil {
			return none, err
		}
	}
	if err := q.DeleteUserOrgInvitations(ctx, gen.DeleteUserOrgInvitationsParams{OrgID: inv.OrgID, UserID: &uid}); err != nil {
		return none, err
	}
	org, err := q.GetOrgByID(ctx, inv.OrgID)
	return identity.OrgRef{Slug: org.Slug, Name: org.Name}, err
}

func (s *Service) declineInvitation(ctx context.Context, in *MyInvitationPath) (*struct{}, error) {
	return nil, s.answer(ctx, in, audit.ActionMemberInviteDecline, nil)
}

// answer uses up an open invitation of the caller, does what follows from
// the answer and records it in the organization's audit log.
func (s *Service) answer(ctx context.Context, in *MyInvitationPath, action string, then func(*gen.Queries, *auth.Principal, gen.OrgInvitation) error) error {
	p, err := invitee(ctx)
	if err != nil {
		return err
	}
	id, err := parseID(in.Invitation, "invitation")
	if err != nil {
		return err
	}
	return fail(s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inv, err := q.TakeUserInvitation(ctx, gen.TakeUserInvitationParams{ID: id, UserID: &p.UserID})
		if db.IsNotFound(err) {
			return apierr.NotFound("invitation")
		}
		if err != nil {
			return err
		}
		if then != nil {
			if err := then(q, p, inv); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &inv.OrgID, Action: action, ResourceType: "user", Resource: p.Username})
	}))
}
