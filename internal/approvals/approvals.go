// Package approvals holds operations on protected environments and KMS
// signing keys until an approver approves them, then applies them as their
// submitter. The packages that own the operations (secrets, kms) submit
// requests and register a Handler that applies them.
package approvals

import (
	"context"
	"encoding/json"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// ApprovalRequestView kinds.
const (
	KindSecretChange   = "secret_change"
	KindSecretRollback = "secret_rollback"
	KindEnvRollback    = "environment_rollback"
	KindKMSSign        = "kms_sign"
)

// ApprovalRequestView states.
const (
	StatusPending   = "pending"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
	StatusWithdrawn = "withdrawn"
	StatusExpired   = "expired"
	// StatusFailed: approved, but the operation could no longer apply.
	StatusFailed = "failed"
)

// Settings items of the 审批 group.
const (
	ItemRequests   = "approvals.requests"
	ItemProtection = "approvals.protection"
)

// Lifetime is how long a request waits for a decision before it expires.
var Lifetime = map[string]time.Duration{
	KindSecretChange:   7 * 24 * time.Hour,
	KindSecretRollback: 7 * 24 * time.Hour,
	KindEnvRollback:    7 * 24 * time.Hour,
	KindKMSSign:        24 * time.Hour,
}

// Item is one key a secret request touches.
type Item struct {
	Op          string
	SecretID    *uuid.UUID
	Folder      string
	Key         string
	NewKey      *string
	FromVersion *int32
}

// Submission is a request about to be stored.
type Submission struct {
	Org       gen.Org
	Kind      string
	ProjectID uuid.UUID
	EnvID     *uuid.UUID
	KMSKeyID  *uuid.UUID
	Note      string
	Principal *auth.Principal
	// Payload, when set, is sealed with ProjectKey: it may hold values.
	Payload    []byte
	ProjectKey crypto.Key
	// Summary is stored as is and shown to whoever sees the request.
	Summary       map[string]any
	BaseChangeset *uuid.UUID
	Items         []Item
	// Resource names the protected object in the audit log.
	Resource     string
	ResourceType string
}

// ApprovalRef names a stored request; operations that were held return it.
type ApprovalRef struct {
	Number    int       `json:"number" doc:"Shown as #12; open it with getApprovalRequest"`
	Status    string    `json:"status" enum:"pending,approved,rejected,withdrawn,expired,failed"`
	ExpiresAt time.Time `json:"expires_at"`
}

func payloadAAD(id uuid.UUID) []byte { return []byte("envark/approval/v1:" + id.String()) }
func dataKeyAAD(id uuid.UUID) []byte { return []byte("envark/approval-data-key/v1:" + id.String()) }

// Submit stores a request inside the caller's transaction and records it in
// the audit log.
func Submit(ctx context.Context, q *gen.Queries, s Submission) (ApprovalRef, error) {
	if err := q.LockOrgApprovals(ctx, s.Org.ID.String()); err != nil {
		return ApprovalRef{}, err
	}
	n, err := q.NextApprovalNumber(ctx, s.Org.ID)
	if err != nil {
		return ApprovalRef{}, err
	}
	id := uuid.NewV7()
	var payload, dataKey []byte
	if s.Payload != nil {
		dk := crypto.NewKey()
		payload = crypto.Seal(dk, s.Payload, payloadAAD(id))
		dataKey = crypto.Wrap(s.ProjectKey, dk, dataKeyAAD(id))
	}
	summary := json.RawMessage(`{}`)
	if len(s.Summary) > 0 {
		if summary, err = json.Marshal(s.Summary); err != nil {
			return ApprovalRef{}, err
		}
	}
	subjectType, subjectID := "user", s.Principal.UserID
	if s.Principal.Machine != nil {
		subjectType, subjectID = "machine", s.Principal.Machine.ID
	}
	expires := time.Now().Add(Lifetime[s.Kind]).Truncate(time.Second)
	if err := q.InsertApprovalRequest(ctx, gen.InsertApprovalRequestParams{
		ID: id, OrgID: s.Org.ID, Number: n, Kind: s.Kind, ProjectID: s.ProjectID, EnvironmentID: s.EnvID, KmsKeyID: s.KMSKeyID,
		Note: s.Note, SubmitterType: subjectType, SubmitterID: subjectID, SubmitterName: s.Principal.Name(),
		Payload: payload, DataKey: dataKey, Summary: summary, BaseChangeset: s.BaseChangeset, ExpiresAt: expires,
	}); err != nil {
		return ApprovalRef{}, err
	}
	for i, it := range s.Items {
		if err := q.InsertApprovalItem(ctx, gen.InsertApprovalItemParams{
			RequestID: id, Position: int32(i), Op: it.Op, SecretID: it.SecretID, Folder: it.Folder, Key: it.Key,
			NewKey: it.NewKey, FromVersion: it.FromVersion,
		}); err != nil {
			return ApprovalRef{}, err
		}
	}
	if err := audit.Record(ctx, q, audit.Event{
		OrgID: &s.Org.ID, Action: audit.ActionApprovalSubmit, ResourceType: s.ResourceType, Resource: s.Resource,
		Detail: map[string]any{"request": n, "kind": s.Kind, "keys": len(s.Items)},
	}); err != nil {
		return ApprovalRef{}, err
	}
	return ApprovalRef{Number: int(n), Status: StatusPending, ExpiresAt: expires}, nil
}

// OpenPayload decrypts the payload of a request with its project key.
func OpenPayload(pk crypto.Key, r gen.ApprovalRequest) ([]byte, error) {
	dk, err := crypto.Unwrap(pk, r.DataKey, dataKeyAAD(r.ID))
	if err != nil {
		return nil, err
	}
	return crypto.Open(dk, r.Payload, payloadAAD(r.ID))
}

// Outcome is what applying an approved request produced.
type Outcome struct {
	// Result is kept with the request and shown with it, such as a signature.
	Result map[string]any
	// AfterCommit runs once the approval is committed.
	AfterCommit func()
}

// Handler applies the requests of the kinds it owns.
type Handler interface {
	// Execute applies r as its submitter, whose access acc is, inside q's
	// transaction; ctx carries the submitter as the caller. An *apierr.Problem
	// means the request can no longer apply: the approval then records its
	// code as the failure and nothing of the operation is kept.
	Execute(ctx context.Context, q *gen.Queries, acc *policy.Access, r gen.ApprovalRequest) (Outcome, error)
}

// ValueReader shows the values a secret request changes.
type ValueReader interface {
	// Values returns, for each item the caller may read, the value before and
	// after the change, and records the reads in the audit log.
	Values(ctx context.Context, acc *policy.Access, r gen.ApprovalRequest, items []gen.ApprovalRequestItem) ([]ApprovalItemValues, error)
}

// ApprovalValue is a value of a key as a request shows it.
type ApprovalValue struct {
	ValueType string  `json:"value_type" enum:"text,multiline,file"`
	Value     *string `json:"value,omitempty"`
	FileName  *string `json:"file_name,omitempty"`
	Size      int     `json:"size"`
	RefLabel  *string `json:"ref_label,omitempty" doc:"Set when the value is a reference"`
}

// ApprovalItemValues are the values on both sides of one item.
type ApprovalItemValues struct {
	Position int            `json:"position"`
	Before   *ApprovalValue `json:"before,omitempty" doc:"Absent for a new key"`
	After    *ApprovalValue `json:"after,omitempty" doc:"Absent for a deleted key"`
}
