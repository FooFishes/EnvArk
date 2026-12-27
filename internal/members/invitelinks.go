package members

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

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
	"github.com/FooFishes/EnvArk/internal/notify"
)

// An invitation by email is answered by whoever holds its link. Accounts do
// not prove the email they carry, so an invitation is never shown to an
// account because the addresses match.

func registerInviteLinks(api *httpapi.API, s *Service) {
	tags := []string{"invitations"}
	const p = "/invitations"
	huma.Register(api.V1, huma.Operation{
		OperationID: "openInvitation", Method: http.MethodPost, Path: p + "/open",
		Summary: "The invitation of a mailed link", Tags: tags,
	}, s.openInvitation)
	huma.Register(api.V1, huma.Operation{
		OperationID: "joinByInvitation", Method: http.MethodPost, Path: p + "/join",
		Summary: "Accept the invitation of a link with the caller's account", Tags: tags, Security: httpapi.BrowserAuth,
	}, s.joinByInvitation)
	huma.Register(api.V1, huma.Operation{
		OperationID: "registerByInvitation", Method: http.MethodPost, Path: p + "/register",
		Summary:     "Accept the invitation of a link with a new account and log in",
		Description: "Works whether or not registration is open. The account gets the invited email.",
		Tags:        tags,
	}, s.registerByInvitation)
	huma.Register(api.V1, huma.Operation{
		OperationID: "declineByLink", Method: http.MethodPost, Path: p + "/decline",
		Summary: "Decline the invitation of a link", Tags: tags, DefaultStatus: http.StatusNoContent,
	}, s.declineByLink)
}

// inviteMail is the mail that tells a person they were invited.
type inviteMail struct {
	org, by, to string
	// token is empty for an existing user, who answers in the console.
	token string
	lang  i18n.Lang
}

func (m inviteMail) write(base string) notify.Mail {
	link := base + "/"
	if m.token != "" {
		link = base + "/invite/" + url.PathEscape(m.token)
	}
	return notify.Mail{
		To:      []string{m.to},
		Subject: i18n.In(m.lang, m.by+" invited you to "+m.org+" on EnvArk", m.by+" 邀请你加入 EnvArk 中的 "+m.org),
		Text: i18n.In(m.lang,
			m.by+" invited you to join "+m.org+" on EnvArk. Open this link within 7 days to answer:\n\n"+link+"\n\nIf you do not know the sender, ignore this mail.\n",
			m.by+" 邀请你加入 EnvArk 中的组织 "+m.org+"。在 7 天内打开下面的链接，接受或拒绝邀请：\n\n"+link+"\n\n如果不认识邀请人，忽略这封邮件即可。\n"),
	}
}

// sendInvite mails an invitation and tells whether the mail server took it.
// Failing does not undo the invitation: the administrator can hand over the
// link or send it again.
func (s *Service) sendInvite(ctx context.Context, m inviteMail) bool {
	if s.PublicURL == "" || m.to == "" {
		return false
	}
	cfg, err := notify.LoadMail(ctx, s.DB.Queries, s.Keys)
	if err == nil && cfg == nil {
		return false
	}
	if err == nil {
		err = cfg.Send(ctx, m.write(s.PublicURL))
	}
	if err != nil {
		s.Log.WarnContext(ctx, "invitation mail failed", "err", err)
	}
	return err == nil
}

// LinkInvitationOutput is an invitation as the holder of its link sees it.
type LinkInvitationOutput struct {
	Body struct {
		OrgName    string    `json:"org_name"`
		Email      string    `json:"email" doc:"The invited address"`
		HasAccount bool      `json:"has_account" doc:"An account carries the invited address"`
		Roles      []RoleRef `json:"roles" doc:"Granted on acceptance; empty for a plain member"`
		Groups     []Ref     `json:"groups" doc:"User groups joined on acceptance"`
		InvitedBy  string    `json:"invited_by" doc:"Empty when unknown"`
		ExpiresAt  time.Time `json:"expires_at"`
	}
}

func (s *Service) openInvitation(ctx context.Context, in *identity.LinkTokenInput) (*LinkInvitationOutput, error) {
	inv, err := s.DB.GetInvitationByToken(ctx, identity.HashLinkToken(in.Body.Token))
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("invitation")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	v, err := loadView(ctx, s.DB.Queries, inv.OrgID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &LinkInvitationOutput{}
	out.Body.OrgName, out.Body.Email, out.Body.HasAccount = inv.OrgName, *inv.Email, inv.HasAccount
	out.Body.InvitedBy, out.Body.ExpiresAt = inv.Inviter, inv.ExpiresAt
	out.Body.Roles, out.Body.Groups = v.invitedRefs(inv.Roles, inv.Groups)
	return out, nil
}

// takeLink uses up the open invitation of a link.
func takeLink(ctx context.Context, q *gen.Queries, token string) (gen.OrgInvitation, error) {
	inv, err := q.TakeInvitationByToken(ctx, identity.HashLinkToken(token))
	if db.IsNotFound(err) {
		return inv, apierr.NotFound("invitation")
	}
	return inv, err
}

func (s *Service) joinByInvitation(ctx context.Context, in *identity.LinkTokenInput) (*JoinedOutput, error) {
	p, err := invitee(ctx)
	if err != nil {
		return nil, err
	}
	out := &JoinedOutput{}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inv, err := takeLink(ctx, q, in.Body.Token)
		if err != nil {
			return err
		}
		if out.Body, err = join(ctx, q, p.UserID, inv); err != nil {
			return err
		}
		return recordLinkJoin(ctx, q, inv, p.Username)
	})
	if err != nil {
		return nil, fail(err)
	}
	return out, nil
}

// recordLinkJoin names both the account that joined and the invited address:
// they need not match.
func recordLinkJoin(ctx context.Context, q *gen.Queries, inv gen.OrgInvitation, username string) error {
	return audit.Record(ctx, q, audit.Event{
		OrgID: &inv.OrgID, Action: audit.ActionMemberJoin, ResourceType: "user", Resource: username,
		Detail: map[string]any{"invited_email": *inv.Email},
	})
}

// RegisterByInvitationInput creates the account that accepts an invitation.
type RegisterByInvitationInput struct {
	Body struct {
		Token string `json:"token" minLength:"1" maxLength:"100"`
		identity.NewAccount
	}
}

// RegisteredOutput logs the new user in.
type RegisteredOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      identity.OrgRef
}

func (s *Service) registerByInvitation(ctx context.Context, in *RegisterByInvitationInput) (*RegisteredOutput, error) {
	if err := in.Body.Check(); err != nil {
		return nil, err
	}
	// Hashing is slow on purpose: do not do it for a link that is none.
	if _, err := s.DB.GetInvitationByToken(ctx, identity.HashLinkToken(in.Body.Token)); db.IsNotFound(err) {
		return nil, apierr.NotFound("invitation")
	} else if err != nil {
		return nil, apierr.Internal(err)
	}
	hash, err := auth.HashPassword(in.Body.Password)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &RegisteredOutput{}
	var user gen.User
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inv, err := takeLink(ctx, q, in.Body.Token)
		if err != nil {
			return err
		}
		ctx, u, err := in.Body.Create(ctx, q, strings.TrimSpace(*inv.Email), hash)
		if err != nil {
			return err
		}
		user = u
		if out.Body, err = join(ctx, q, u.ID, inv); err != nil {
			return err
		}
		return recordLinkJoin(ctx, q, inv, u.Username)
	})
	if err != nil {
		return nil, fail(identity.UsernameTaken(err))
	}
	if out.SetCookie, _, err = s.Identity.BeginSession(ctx, user); err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}

func (s *Service) declineByLink(ctx context.Context, in *identity.LinkTokenInput) (*struct{}, error) {
	return nil, fail(s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inv, err := takeLink(ctx, q, in.Body.Token)
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &inv.OrgID, Action: audit.ActionMemberInviteDecline, ResourceType: "user", Resource: *inv.Email, ActorName: *inv.Email,
		})
	}))
}
