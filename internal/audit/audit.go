// Package audit records security-relevant operations and serves the audit log.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// Result of an audited operation.
const (
	ResultSuccess = "success"
	ResultDenied  = "denied"
	ResultFailure = "failure"
)

// Actions recorded in the log. The Web console labels each one.
const (
	ActionLogin        = "auth.login"
	ActionLoginFailed  = "auth.login_failed"
	ActionLogout       = "auth.logout"
	ActionInstanceInit = "instance.init"
	// ActionInstanceUnseal records unsealing a server, or a root key or set
	// of shares it refused.
	ActionInstanceUnseal = "instance.unseal"
	// ActionInstanceCustody records switching how the root key is kept.
	ActionInstanceCustody = "instance.custody"
	// ActionInstanceAdminGrant and ActionInstanceAdminRevoke record making a
	// user an instance administrator and taking it away.
	ActionInstanceAdminGrant = "instance.admin_grant"
	// ActionInstanceRootKeyRotate records replacing the root key.
	ActionInstanceRootKeyRotate = "instance.root_key_rotate"
	// ActionInstanceLimits records changing the limits and defaults for every organization.
	ActionInstanceLimits      = "instance.limits_update"
	ActionInstanceAdminRevoke = "instance.admin_revoke"
	ActionOrgCreate           = "org.create"
	// ActionInstanceRegistration records opening or closing registration.
	ActionInstanceRegistration = "instance.registration_update"
	// ActionUserRegister records a person registering their own account.
	ActionUserRegister   = "user.register"
	ActionProjectCreate  = "project.create"
	ActionProjectDelete  = "project.delete"
	ActionProjectUpdate  = "project.update"
	ActionEnvCreate      = "environment.create"
	ActionEnvDelete      = "environment.delete"
	ActionFolderCreate   = "folder.create"
	ActionFolderDelete   = "folder.delete"
	ActionSecretRead     = "secret.read"
	ActionSecretCreate   = "secret.create"
	ActionSecretUpdate   = "secret.update"
	ActionSecretDelete   = "secret.delete"
	ActionSecretRollback = "secret.rollback"
	// ActionSecretShare records making a one-time share link, and
	// ActionSecretShareOpen the link being opened.
	ActionSecretShare     = "secret.share"
	ActionSecretShareOpen = "secret.share_open"
	ActionEnvRollback     = "environment.rollback"
	ActionSettingsUpdate  = "settings.update"

	ActionMemberCreate      = "member.create"
	ActionMemberDisable     = "member.disable"
	ActionMemberEnable      = "member.enable"
	ActionGroupCreate       = "group.create"
	ActionGroupUpdate       = "group.update"
	ActionGroupDelete       = "group.delete"
	ActionGroupMemberAdd    = "group.member_add"
	ActionGroupMemberRemove = "group.member_remove"
	ActionRoleCreate        = "role.create"
	ActionRoleUpdate        = "role.update"
	ActionRoleDelete        = "role.delete"
	ActionRoleGrant         = "role.grant"
	ActionRoleRevoke        = "role.revoke"
	ActionPolicyCreate      = "policy.create"
	ActionPolicyDelete      = "policy.delete"
	ActionPolicyExpire      = "policy.expire"
	ActionPolicyUsedUp      = "policy.used_up"

	ActionMemberPasswordReset     = "member.password_reset"
	ActionBackupTargetCreate      = "backup.target_create"
	ActionBackupTargetUpdate      = "backup.target_update"
	ActionBackupTargetDelete      = "backup.target_delete"
	ActionBackupKeySet            = "backup.key_set"
	ActionBackupKeyClear          = "backup.key_clear"
	ActionBackupSnapshot          = "backup.snapshot"
	ActionBackupRetentionUpdate   = "backup.retention_update"
	ActionInstanceRestore         = "instance.restore"
	ActionMachineCreate           = "machine.create"
	ActionMachineUpdate           = "machine.update"
	ActionMachineDelete           = "machine.delete"
	ActionMachineSecretRegenerate = "machine.secret_regenerate"
	ActionMachineLogin            = "machine.login"
	ActionMachineLoginFailed      = "machine.login_failed"
	ActionMachineRenew            = "machine.renew"
	ActionCertCreate              = "cert.create"
	ActionCertVersion             = "cert.version"
	ActionCertDelete              = "cert.delete"
	ActionCertExport              = "cert.export"
	ActionCertExpiryReminder      = "cert.expiry_reminder"
	ActionMailUpdate              = "mail.update"
	ActionIdpCreate               = "idp.create"
	ActionIdpUpdate               = "idp.update"
	ActionIdpDelete               = "idp.delete"
	ActionPasskeyCreate           = "passkey.create"
	ActionPasskeyDelete           = "passkey.delete"
	ActionIdentityBind            = "identity.bind"
	ActionIdentityUnbind          = "identity.unbind"
	ActionInstanceLogin           = "instance.login_update"
	ActionCLILogin                = "cli.login"
	ActionCLILoginDenied          = "cli.login_denied"
	ActionCLILogout               = "cli.logout"
	ActionCLIRevoke               = "cli.revoke"
	ActionMemberEmailChange       = "member.email_change"
	ActionMemberInvite            = "member.invite"
	ActionMemberInviteWithdraw    = "member.invite_withdraw"
	ActionMemberInviteDecline     = "member.invite_decline"
	ActionMemberJoin              = "member.join"
	ActionSyncTargetCreate        = "sync.target_create"
	ActionSyncTargetUpdate        = "sync.target_update"
	ActionSyncTargetDelete        = "sync.target_delete"
	ActionSyncRun                 = "sync.run"
	ActionSyncPush                = "sync.push"
	ActionKMSKeyCreate            = "kms.key_create"
	ActionKMSKeyDelete            = "kms.key_delete"
	ActionKMSSign                 = "kms.sign"
	ActionKMSVerify               = "kms.verify"
	ActionKMSEncrypt              = "kms.encrypt"
	ActionKMSDecrypt              = "kms.decrypt"
	ActionCACreate                = "ca.create"
	ActionCADelete                = "ca.delete"
	ActionCARevoke                = "ca.revoke"
	ActionCATemplateCreate        = "ca.template_create"
	ActionCATemplateUpdate        = "ca.template_update"
	ActionCATemplateDelete        = "ca.template_delete"
	ActionCAIssue                 = "ca.issue"
	ActionCACertRevoke            = "ca.certificate_revoke"
	ActionApprovalSubmit          = "approval.submit"
	ActionApprovalApprove         = "approval.approve"
	ActionApprovalReject          = "approval.reject"
	ActionApprovalWithdraw        = "approval.withdraw"
	ActionApprovalFail            = "approval.fail"
	ActionProtectionUpdate        = "approval.protection_update"
	ActionDatabaseCreate          = "database.create"
	ActionDatabaseUpdate          = "database.update"
	ActionDatabaseDelete          = "database.delete"
	ActionRotationCreate          = "database.rotation_create"
	ActionRotationUpdate          = "database.rotation_update"
	ActionRotationDelete          = "database.rotation_delete"
	ActionRotate                  = "database.rotate"
	ActionCredentialCreate        = "database.credential_create"
	ActionCredentialRevoke        = "database.credential_revoke"
	ActionCredentialDrop          = "database.credential_drop"
	ActionGatewayTokenCreate      = "gateway.token_create"
	ActionGatewayRegister         = "gateway.register"
	ActionGatewayDelete           = "gateway.delete"
	// ActionAgentAuthorize and ActionAgentRevoke record a user letting an
	// agent work over MCP and ending that; ActionAgentInput a user filling in
	// values an agent asked for, or refusing to.
	ActionAgentAuthorize = "agent.authorize"
	ActionAgentDeny      = "agent.deny"
	ActionAgentRevoke    = "agent.revoke"
	ActionAgentInput     = "agent.input"
	// ActionAgentUpdate records a user changing what an agent may do.
	ActionAgentUpdate = "agent.update"
	// ActionAgentDecline records a user refusing to confirm what an agent
	// prepared. What they confirm is recorded by the operation itself.
	ActionAgentDecline = "agent.decline"
	// ActionInstanceMCP records turning the MCP endpoint on or off.
	ActionInstanceMCP = "instance.mcp_update"
	// ActionGitHubAppCreate and ActionGitHubAppDelete record the instance
	// getting a GitHub App and forgetting it; the other two an organization
	// connecting a repository through it and letting go of it.
	ActionGitHubAppCreate            = "github.app_create"
	ActionGitHubAppDelete            = "github.app_delete"
	ActionGitHubRepositoryConnect    = "github.repository_connect"
	ActionGitHubRepositoryDisconnect = "github.repository_disconnect"
)

// AllActions lists every action, in the order the console offers them as a filter.
var AllActions = []string{
	ActionSecretRead, ActionSecretCreate, ActionSecretUpdate, ActionSecretDelete, ActionSecretRollback,
	ActionSecretShare, ActionSecretShareOpen,
	ActionEnvRollback, ActionProjectCreate, ActionProjectUpdate, ActionProjectDelete,
	ActionEnvCreate, ActionEnvDelete, ActionFolderCreate, ActionFolderDelete,
	ActionSettingsUpdate, ActionLogin, ActionLoginFailed, ActionLogout, ActionInstanceInit,
	ActionMemberCreate, ActionMemberDisable, ActionMemberEnable, ActionMemberPasswordReset,
	ActionGroupCreate, ActionGroupUpdate, ActionGroupDelete, ActionGroupMemberAdd, ActionGroupMemberRemove,
	ActionRoleCreate, ActionRoleUpdate, ActionRoleDelete, ActionRoleGrant, ActionRoleRevoke,
	ActionPolicyCreate, ActionPolicyDelete, ActionPolicyExpire, ActionPolicyUsedUp,
	ActionBackupTargetCreate, ActionBackupTargetUpdate, ActionBackupTargetDelete,
	ActionBackupKeySet, ActionBackupKeyClear, ActionBackupSnapshot, ActionInstanceRestore,
	ActionMachineCreate, ActionMachineUpdate, ActionMachineDelete, ActionMachineSecretRegenerate,
	ActionMachineLogin, ActionMachineLoginFailed, ActionMachineRenew,
	ActionCertCreate, ActionCertVersion, ActionCertDelete, ActionCertExport, ActionCertExpiryReminder,
	ActionMailUpdate, ActionInstanceUnseal, ActionInstanceCustody, ActionInstanceAdminGrant, ActionInstanceAdminRevoke, ActionInstanceRootKeyRotate, ActionInstanceLimits, ActionInstanceRegistration, ActionInstanceLogin, ActionUserRegister, ActionOrgCreate,
	ActionIdpCreate, ActionIdpUpdate, ActionIdpDelete, ActionPasskeyCreate, ActionPasskeyDelete, ActionIdentityBind, ActionIdentityUnbind,
	ActionCLILogin, ActionCLILoginDenied, ActionCLILogout, ActionCLIRevoke,
	ActionBackupRetentionUpdate,
	ActionMemberEmailChange, ActionMemberInvite, ActionMemberInviteWithdraw, ActionMemberInviteDecline, ActionMemberJoin,
	ActionSyncTargetCreate, ActionSyncTargetUpdate, ActionSyncTargetDelete, ActionSyncRun, ActionSyncPush,
	ActionKMSKeyCreate, ActionKMSKeyDelete, ActionKMSSign, ActionKMSVerify, ActionKMSEncrypt, ActionKMSDecrypt,
	ActionApprovalSubmit, ActionApprovalApprove, ActionApprovalReject, ActionApprovalWithdraw, ActionApprovalFail,
	ActionProtectionUpdate,
	ActionCACreate, ActionCADelete, ActionCARevoke,
	ActionCATemplateCreate, ActionCATemplateUpdate, ActionCATemplateDelete, ActionCAIssue, ActionCACertRevoke,
	ActionDatabaseCreate, ActionDatabaseUpdate, ActionDatabaseDelete,
	ActionRotationCreate, ActionRotationUpdate, ActionRotationDelete, ActionRotate,
	ActionCredentialCreate, ActionCredentialRevoke, ActionCredentialDrop,
	ActionGatewayTokenCreate, ActionGatewayRegister, ActionGatewayDelete,
	ActionAgentAuthorize, ActionAgentUpdate, ActionAgentDeny, ActionAgentRevoke, ActionAgentInput, ActionAgentDecline, ActionInstanceMCP,
	ActionGitHubAppCreate, ActionGitHubAppDelete, ActionGitHubRepositoryConnect, ActionGitHubRepositoryDisconnect,
}

// InstanceActions lists the actions recorded without an organization, in the
// order the instance audit log (实例审计) offers them as a filter. An action
// recorded without an organization belongs here as well as in AllActions.
var InstanceActions = []string{
	ActionBackupSnapshot, ActionInstanceRestore, ActionInstanceUnseal, ActionInstanceCustody,
	ActionInstanceAdminGrant, ActionInstanceAdminRevoke, ActionInstanceRootKeyRotate, ActionInstanceLimits, ActionInstanceRegistration, ActionInstanceLogin, ActionUserRegister, ActionOrgCreate,
	ActionBackupTargetCreate, ActionBackupTargetUpdate, ActionBackupTargetDelete,
	ActionBackupKeySet, ActionBackupKeyClear, ActionBackupRetentionUpdate,
	ActionMailUpdate, ActionIdpCreate, ActionIdpUpdate, ActionIdpDelete,
	ActionLogin, ActionLoginFailed, ActionLogout, ActionPasskeyCreate, ActionPasskeyDelete, ActionIdentityBind, ActionIdentityUnbind,
	ActionCLILogin, ActionCLILoginDenied, ActionCLILogout, ActionCLIRevoke,
	ActionMachineLoginFailed, ActionInstanceMCP, ActionAgentDeny,
	ActionGitHubAppCreate, ActionGitHubAppDelete,
}

// Event is one audit record.
type Event struct {
	// OrgID is the organization whose audit log holds the record; nil for
	// instance-level operations, listed in the instance audit log (实例审计).
	OrgID        *uuid.UUID
	Action       string
	ResourceType string
	Resource     string
	Result       string
	Detail       map[string]any
	// ActorName overrides the principal, e.g. for failed logins.
	ActorName string
	// ActorType overrides the type that goes with ActorName ("user" by
	// default), e.g. "machine" for a failed machine login.
	ActorType string
}

type requestKey struct{}

// RequestInfo describes the client of a request.
type RequestInfo struct{ IP string }

// WithRequest stores request information for later audit records.
func WithRequest(ctx context.Context, info RequestInfo) context.Context {
	return context.WithValue(ctx, requestKey{}, info)
}

func requestFrom(ctx context.Context) RequestInfo {
	info, _ := ctx.Value(requestKey{}).(RequestInfo)
	return info
}

// ClientIP returns the client address recorded for the request, or "".
func ClientIP(ctx context.Context) string { return requestFrom(ctx).IP }

// Record writes an event using q, which may be bound to the caller's
// transaction so that the record commits together with the change.
func Record(ctx context.Context, q *gen.Queries, e Event) error {
	actorType, actorName := "system", e.ActorName
	var actorID *uuid.UUID
	if p := auth.FromContext(ctx); p != nil {
		actorType = "user"
		id := p.UserID
		if p.Machine != nil {
			actorType = "machine"
			id = p.Machine.ID
		}
		actorID = &id
		if actorName == "" {
			actorName = p.Name()
		}
	} else if actorName != "" {
		actorType = "user"
		if e.ActorType != "" {
			actorType = e.ActorType
		}
	}
	if actorName == "" {
		actorName = "system"
	}
	if e.Result == "" {
		e.Result = ResultSuccess
	}
	// What an agent did on behalf of a user names both.
	if p := auth.FromContext(ctx); p != nil && (p.Agent != nil || p.Via != "") {
		d := maps.Clone(e.Detail)
		if d == nil {
			d = map[string]any{}
		}
		d["agent"] = p.Via
		if p.Agent != nil {
			d["agent"] = p.Agent.Name
		}
		e.Detail = d
	}
	detail := json.RawMessage(`{}`)
	if len(e.Detail) > 0 {
		b, err := json.Marshal(e.Detail)
		if err != nil {
			return err
		}
		detail = b
	}
	var ip *string
	if info := requestFrom(ctx); info.IP != "" {
		ip = &info.IP
	}
	return q.InsertAuditEvent(ctx, gen.InsertAuditEventParams{
		ID:           uuid.NewV7(),
		OrgID:        e.OrgID,
		OccurredAt:   time.Now(),
		ActorType:    actorType,
		ActorID:      actorID,
		ActorName:    actorName,
		Action:       e.Action,
		ResourceType: e.ResourceType,
		Resource:     e.Resource,
		Result:       e.Result,
		Ip:           ip,
		Detail:       detail,
	})
}

// RecordBestEffort writes an event outside a transaction and logs failures
// instead of returning them. Use it only where the operation itself must not
// fail because of the audit log, such as recording a failed login.
func RecordBestEffort(ctx context.Context, q *gen.Queries, log *slog.Logger, e Event) {
	if err := Record(ctx, q, e); err != nil {
		log.ErrorContext(ctx, "write audit event", "action", e.Action, "err", err)
	}
}

// RecordForUser writes an event about a user's own account, such as a login
// or a changed email, into the audit log of each organization the user
// belongs to, where organization administrators and auditors search it. A
// user of no organization, or an unknown one (user nil), leaves one record
// of the instance.
func RecordForUser(ctx context.Context, q *gen.Queries, user *uuid.UUID, e Event) error {
	if user != nil {
		orgs, err := q.ListUserOrgs(ctx, *user)
		if err != nil {
			return err
		}
		if len(orgs) > 0 {
			for _, o := range orgs {
				e.OrgID = &o.ID
				if err := Record(ctx, q, e); err != nil {
					return err
				}
			}
			return nil
		}
	}
	e.OrgID = nil
	return Record(ctx, q, e)
}

// RecordForUserBestEffort is RecordForUser for events that must not fail the request.
func RecordForUserBestEffort(ctx context.Context, q *gen.Queries, log *slog.Logger, user *uuid.UUID, e Event) {
	if err := RecordForUser(ctx, q, user, e); err != nil {
		log.ErrorContext(ctx, "write audit event", "action", e.Action, "err", err)
	}
}
