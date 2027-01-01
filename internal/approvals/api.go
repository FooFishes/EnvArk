package approvals

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// Error codes.
const (
	CodeDecided         = "request_decided"
	CodeReasonRequired  = "reason_required"
	CodeNotSigningKey   = "not_signing_key"
	CodeSubmitterGone   = "submitter_unavailable"
	CodeKindUnsupported = "kind_unsupported"
)

// pageSize is how many requests one list page holds.
const pageSize = 50

// MaxReason caps the reason given when rejecting.
const MaxReason = 500

// Service serves approval requests and the protection settings.
type Service struct {
	DB     *db.DB
	Access *policy.Loader
	Log    *slog.Logger
	// Handlers apply approved requests, by kind.
	Handlers map[string]Handler
	// Readers show the values of secret requests, by kind.
	Readers map[string]ValueReader
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"approvals"}
		return op
	}
	r := "/orgs/{org}/approval-requests"
	list := reg(huma.Operation{
		OperationID: "listApprovalRequests", Method: http.MethodGet, Path: r, Summary: "List approval requests: waiting, decided or submitted by the caller",
		Description: "Machine identities list only the requests they submitted, whatever the view.",
	})
	list.Security = httpapi.SessionOrMachineAuth
	huma.Register(api.V1, list, s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getApprovalSummary", Method: http.MethodGet, Path: r + "-summary", Summary: "How many requests wait for a decision, and what the caller may do"}), s.summary)
	get := reg(huma.Operation{
		OperationID: "getApprovalRequest", Method: http.MethodGet, Path: r + "/{number}", Summary: "Get an approval request",
		Description: "Machine identities and the command line may read the requests they submitted, to collect a signature once approved.",
	})
	get.Security = httpapi.SessionOrMachineAuth
	huma.Register(api.V1, get, s.get)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "readApprovalValues", Method: http.MethodPost, Path: r + "/{number}/values", Summary: "Values before and after the change, for the keys the caller may read"}), s.values)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "approveRequest", Method: http.MethodPost, Path: r + "/{number}/approve", Summary: "Approve a request and apply it as its submitter"}), s.approve)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "rejectRequest", Method: http.MethodPost, Path: r + "/{number}/reject", Summary: "Reject a request with a reason"}), s.reject)
	withdraw := reg(huma.Operation{OperationID: "withdrawRequest", Method: http.MethodPost, Path: r + "/{number}/withdraw", Summary: "Withdraw a request the caller submitted"})
	withdraw.Security = httpapi.SessionOrMachineAuth
	huma.Register(api.V1, withdraw, s.withdraw)

	p := "/orgs/{org}/approval-protection"
	huma.Register(api.V1, reg(huma.Operation{OperationID: "getApprovalProtection", Method: http.MethodGet, Path: p, Summary: "Environments and KMS signing keys with their approval protection"}), s.protection)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "setEnvironmentProtection", Method: http.MethodPut, Path: p + "/environments/{project}/{environment}", Summary: "Turn approval protection of an environment on or off"}), s.protectEnv)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "setKMSKeyProtection", Method: http.MethodPut, Path: p + "/kms-keys/{project}/{key}", Summary: "Turn approval protection of a KMS signing key on or off"}), s.protectKey)
}

// ApprovalSubject is who submitted or decided.
type ApprovalSubject struct {
	Type string `json:"type" enum:"user,machine"`
	Name string `json:"name"`
}

// ApprovalDecision is how a request was decided.
type ApprovalDecision struct {
	By           string    `json:"by" doc:"Empty when the request expired"`
	At           time.Time `json:"at"`
	SelfApproved bool      `json:"self_approved" doc:"The approver submitted the request"`
	Reason       string    `json:"reason,omitempty" doc:"Why it was rejected"`
	Failure      string    `json:"failure,omitempty" doc:"Error code when the approved operation could not apply"`
}

// ApprovalRequestView is an approval request as listed.
type ApprovalRequestView struct {
	Number      int               `json:"number"`
	Kind        string            `json:"kind" enum:"secret_change,secret_rollback,environment_rollback,kms_sign"`
	Status      string            `json:"status" enum:"pending,approved,rejected,withdrawn,expired,failed"`
	Note        string            `json:"note"`
	Project     string            `json:"project"`
	Environment *string           `json:"environment,omitempty"`
	KMSKey      *string           `json:"kms_key,omitempty"`
	Submitter   ApprovalSubject   `json:"submitter"`
	SubmittedAt time.Time         `json:"submitted_at"`
	ExpiresAt   time.Time         `json:"expires_at"`
	Decision    *ApprovalDecision `json:"decision,omitempty"`
	// ItemCount is how many keys a secret request touches.
	ItemCount int `json:"item_count"`
	// Kind-specific facts.
	Digest     string     `json:"digest,omitempty" doc:"kms_sign: SHA-256 digest in hexadecimal"`
	Scheme     string     `json:"scheme,omitempty" doc:"kms_sign: RSA signature scheme"`
	Algorithm  string     `json:"algorithm,omitempty" doc:"kms_sign: algorithm of the key"`
	RollbackTo *time.Time `json:"rollback_to,omitempty" doc:"environment_rollback: point in time to restore"`
	Version    int        `json:"version,omitempty" doc:"secret_rollback: version to restore"`
}

// summary is the stored, displayable part of a request.
type summary struct {
	Digest     string     `json:"digest,omitempty"`
	Scheme     string     `json:"scheme,omitempty"`
	Algorithm  string     `json:"algorithm,omitempty"`
	RollbackTo *time.Time `json:"at,omitempty"`
	Version    int        `json:"version,omitempty"`
}

func requestView(number int32, kind, status, note, project string, env, key *string, subjectType, subjectName string,
	created, expires time.Time, decidedBy string, decidedAt *time.Time, self bool, reason, failure string, raw json.RawMessage, items int,
) ApprovalRequestView {
	r := ApprovalRequestView{
		Number: int(number), Kind: kind, Status: status, Note: note, Project: project, Environment: env, KMSKey: key,
		Submitter: ApprovalSubject{Type: subjectType, Name: subjectName}, SubmittedAt: created, ExpiresAt: expires, ItemCount: items,
	}
	if decidedAt != nil && status != StatusPending {
		r.Decision = &ApprovalDecision{By: decidedBy, At: *decidedAt, SelfApproved: self, Reason: reason, Failure: failure}
	}
	var sm summary
	if len(raw) > 0 && json.Unmarshal(raw, &sm) == nil {
		r.Digest, r.Scheme, r.Algorithm, r.RollbackTo, r.Version = sm.Digest, sm.Scheme, sm.Algorithm, sm.RollbackTo, sm.Version
	}
	return r
}

// OrgParam names the organization.
type OrgParam struct {
	Org string `path:"org"`
}

// ApprovalListInput selects one view of the requests.
type ApprovalListInput struct {
	OrgParam
	View   string `query:"view" enum:"pending,done,mine" default:"pending" doc:"pending and done need the Approve requests permission"`
	Before int    `query:"before" doc:"Requests numbered below this, for the next page"`
}

// ApprovalListOutput is one page.
type ApprovalListOutput struct {
	Body struct {
		Requests []ApprovalRequestView `json:"requests"`
		// NextBefore continues the list; absent on the last page.
		NextBefore *int `json:"next_before,omitempty"`
	}
}

func (s *Service) access(ctx context.Context, org string) (*policy.Access, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	// Requests past their time are decided as expired before anyone looks.
	if err := s.DB.ExpireApprovalRequests(ctx, acc.Org.ID); err != nil {
		return nil, apierr.Internal(err)
	}
	return acc, nil
}

func (s *Service) list(ctx context.Context, in *ApprovalListInput) (*ApprovalListOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	params := gen.ListApprovalRequestsParams{OrgID: acc.Org.ID, RowLimit: pageSize + 1}
	view := in.View
	if acc.Principal.IsMachine() {
		view = "mine"
	}
	switch view {
	case "mine":
		id, kind := acc.Principal.UserID, "user"
		if m := acc.Principal.Machine; m != nil {
			id, kind = m.ID, "machine"
		}
		params.SubmitterID, params.SubmitterType = &id, &kind
	case "done":
		if err := acc.Require(ItemRequests, policy.View); err != nil {
			return nil, err
		}
		params.Statuses = []string{StatusApproved, StatusRejected, StatusWithdrawn, StatusExpired, StatusFailed}
	default:
		if err := acc.Require(ItemRequests, policy.View); err != nil {
			return nil, err
		}
		params.Statuses = []string{StatusPending}
	}
	if in.Before > 0 {
		b := int32(in.Before)
		params.BeforeNumber = &b
	}
	rows, err := s.DB.ListApprovalRequests(ctx, params)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ApprovalListOutput{}
	out.Body.Requests = make([]ApprovalRequestView, 0, len(rows))
	for i, r := range rows {
		if i == pageSize {
			next := int(rows[i-1].Number)
			out.Body.NextBefore = &next
			break
		}
		out.Body.Requests = append(out.Body.Requests, requestView(r.Number, r.Kind, r.Status, r.Note, r.ProjectName, r.EnvironmentName, r.KmsKeyName,
			r.SubmitterType, r.SubmitterName, r.CreatedAt, r.ExpiresAt, r.DecidedByName, r.DecidedAt, r.SelfApproved, r.Reason, r.Failure, r.Summary, int(r.ItemCount)))
	}
	return out, nil
}

// ApprovalSummaryOutput feeds the 审批 menu.
type ApprovalSummaryOutput struct {
	Body struct {
		Pending    int  `json:"pending" doc:"Requests waiting for a decision; 0 without the Approve requests permission"`
		Review     bool `json:"review" doc:"May see and decide requests"`
		Decide     bool `json:"decide" doc:"May approve and reject"`
		Protect    bool `json:"protect" doc:"May change approval protection"`
		Protection bool `json:"protection" doc:"May see approval protection"`
	}
}

func (s *Service) summary(ctx context.Context, in *OrgParam) (*ApprovalSummaryOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	out := &ApprovalSummaryOutput{}
	out.Body.Review = acc.Settings.Can(ItemRequests, policy.View)
	out.Body.Decide = acc.Settings.Can(ItemRequests, policy.Edit)
	out.Body.Protection = acc.Settings.Can(ItemProtection, policy.View)
	out.Body.Protect = acc.Settings.Can(ItemProtection, policy.Edit)
	if out.Body.Review {
		n, err := s.DB.CountPendingApprovals(ctx, acc.Org.ID)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		out.Body.Pending = int(n)
	}
	return out, nil
}

// NumberParam names one request.
type NumberParam struct {
	OrgParam
	Number int `path:"number" minimum:"1"`
}

// ApprovalItemView is one key a secret request touches.
type ApprovalItemView struct {
	Position int     `json:"position"`
	Op       string  `json:"op" enum:"create,update,delete,rollback"`
	Folder   string  `json:"folder"`
	Key      string  `json:"key"`
	NewKey   *string `json:"new_key,omitempty" doc:"The new name when the change renames the key"`
}

// ApprovalCan is what the caller may do with a request.
type ApprovalCan struct {
	Approve  bool `json:"approve"`
	Reject   bool `json:"reject"`
	Withdraw bool `json:"withdraw"`
	Values   bool `json:"values" doc:"May ask for the values before and after; keys the caller cannot read are left out"`
}

// ApprovalRequestDetail is a request with its keys and outcome.
type ApprovalRequestDetail struct {
	ApprovalRequestView
	Items []ApprovalItemView `json:"items"`
	// Signature is the result of an approved signing request.
	Signature string      `json:"signature,omitempty" doc:"Base64; ASN.1 DER for ECDSA"`
	Can       ApprovalCan `json:"can"`
}

// ApprovalDetailOutput returns one request.
type ApprovalDetailOutput struct {
	Body ApprovalRequestDetail
}

// load finds a request the caller may see: an approver sees every request,
// everyone else only their own.
func (s *Service) load(ctx context.Context, acc *policy.Access, number int) (gen.GetApprovalRequestRow, error) {
	r, err := s.DB.GetApprovalRequest(ctx, gen.GetApprovalRequestParams{OrgID: acc.Org.ID, Number: int32(number)})
	if db.IsNotFound(err) {
		return r, apierr.NotFound("approval request")
	}
	if err != nil {
		return r, apierr.Internal(err)
	}
	if !acc.Agent().AllowsProject(r.ProjectID) || (!acc.Settings.Can(ItemRequests, policy.View) && !own(acc, r.SubmitterType, r.SubmitterID)) {
		return r, apierr.NotFound("approval request")
	}
	return r, nil
}

func own(acc *policy.Access, subjectType string, id uuid.UUID) bool {
	p := acc.Principal
	if p.Machine != nil {
		return subjectType == "machine" && p.Machine.ID == id
	}
	return subjectType == "user" && p.UserID == id
}

func (s *Service) detail(ctx context.Context, acc *policy.Access, r gen.GetApprovalRequestRow) (*ApprovalDetailOutput, error) {
	items, err := s.DB.ListApprovalItems(ctx, r.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ApprovalDetailOutput{}
	b := &out.Body
	b.ApprovalRequestView = requestView(r.Number, r.Kind, r.Status, r.Note, r.ProjectName, r.EnvironmentName, r.KmsKeyName, r.SubmitterType, r.SubmitterName,
		r.CreatedAt, r.ExpiresAt, r.DecidedByName, r.DecidedAt, r.SelfApproved, r.Reason, r.Failure, r.Summary, len(items))
	b.Items = make([]ApprovalItemView, len(items))
	for i, it := range items {
		b.Items[i] = ApprovalItemView{Position: int(it.Position), Op: it.Op, Folder: it.Folder, Key: it.Key, NewKey: it.NewKey}
	}
	if r.Status == StatusApproved && len(r.Result) > 0 {
		var res struct {
			Signature string `json:"signature"`
		}
		if json.Unmarshal(r.Result, &res) == nil {
			b.Signature = res.Signature
		}
	}
	pending := r.Status == StatusPending
	decide := acc.Settings.Can(ItemRequests, policy.Edit)
	b.Can = ApprovalCan{
		Approve:  pending && decide,
		Reject:   pending && decide,
		Withdraw: pending && own(acc, r.SubmitterType, r.SubmitterID),
		Values:   s.Readers[r.Kind] != nil && acc.Principal.Machine == nil,
	}
	return out, nil
}

func (s *Service) get(ctx context.Context, in *NumberParam) (*ApprovalDetailOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	r, err := s.load(ctx, acc, in.Number)
	if err != nil {
		return nil, err
	}
	return s.detail(ctx, acc, r)
}

// ApprovalValuesOutput holds the values of the keys the caller may read.
type ApprovalValuesOutput struct {
	Body struct {
		Items []ApprovalItemValues `json:"items"`
	}
}

func (s *Service) values(ctx context.Context, in *NumberParam) (*ApprovalValuesOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	r, err := s.load(ctx, acc, in.Number)
	if err != nil {
		return nil, err
	}
	reader := s.Readers[r.Kind]
	if reader == nil {
		return nil, apierr.Conflict(CodeKindUnsupported, "this request has no values")
	}
	items, err := s.DB.ListApprovalItems(ctx, r.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	vals, err := reader.Values(ctx, acc, request(r), items)
	if err != nil {
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return nil, prob
		}
		return nil, apierr.Internal(err)
	}
	out := &ApprovalValuesOutput{}
	out.Body.Items = vals
	return out, nil
}

// request drops the joined names.
func request(r gen.GetApprovalRequestRow) gen.ApprovalRequest {
	return gen.ApprovalRequest{
		ID: r.ID, OrgID: r.OrgID, Number: r.Number, Kind: r.Kind, ProjectID: r.ProjectID, EnvironmentID: r.EnvironmentID, KmsKeyID: r.KmsKeyID,
		Status: r.Status, Note: r.Note, SubmitterType: r.SubmitterType, SubmitterID: r.SubmitterID, SubmitterName: r.SubmitterName,
		Payload: r.Payload, DataKey: r.DataKey, Summary: r.Summary, BaseChangeset: r.BaseChangeset, DecidedBy: r.DecidedBy,
		DecidedByName: r.DecidedByName, DecidedAt: r.DecidedAt, SelfApproved: r.SelfApproved, Reason: r.Reason, Failure: r.Failure,
		Result: r.Result, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt,
	}
}

func (s *Service) approve(ctx context.Context, in *NumberParam) (*ApprovalDetailOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require(ItemRequests, policy.Edit); err != nil {
		return nil, err
	}
	row, err := s.load(ctx, acc, in.Number)
	if err != nil {
		return nil, err
	}
	handler := s.Handlers[row.Kind]
	if handler == nil {
		return nil, apierr.Conflict(CodeKindUnsupported, "requests of this kind cannot be applied")
	}
	var after func()
	err = s.DB.Tx(ctx, func(q *gen.Queries, tx pgx.Tx) error {
		r, err := q.LockApprovalRequest(ctx, row.ID)
		if err != nil {
			return err
		}
		if r.Status != StatusPending || !r.ExpiresAt.After(time.Now()) {
			return apierr.Conflict(CodeDecided, "the request is no longer waiting for a decision")
		}
		status, failure := StatusApproved, ""
		var result []byte
		outcome, err := s.execute(ctx, q, tx, acc.Org, handler, r)
		var prob *apierr.Problem
		switch {
		case errors.As(err, &prob):
			status, failure = StatusFailed, failureCode(prob)
			if failure == apierr.CodeForbidden {
				// Not allowed any more because the single-use grant the
				// request relied on was used before the approval.
				spent, err := q.SingleUseUsedSince(ctx, gen.SingleUseUsedSinceParams{
					OrgID: acc.Org.ID, Since: r.CreatedAt, SubjectType: r.SubmitterType, SubjectID: r.SubmitterID,
				})
				if err != nil {
					return err
				}
				if spent {
					failure = policy.CodeSingleUseSpent
				}
			}
		case err != nil:
			return err
		default:
			after = outcome.AfterCommit
			if outcome.Result != nil {
				if result, err = json.Marshal(outcome.Result); err != nil {
					return err
				}
			}
		}
		self := own(acc, r.SubmitterType, r.SubmitterID)
		approver := acc.Principal.UserID
		if err := q.DecideApprovalRequest(ctx, gen.DecideApprovalRequestParams{
			ID: r.ID, Status: status, DecidedBy: &approver, DecidedByName: acc.Principal.Name(), SelfApproved: self, Failure: failure, Result: result,
		}); err != nil {
			return err
		}
		detail := map[string]any{"request": r.Number, "kind": r.Kind, "submitter": r.SubmitterName, "self_approved": self}
		res := audit.ResultSuccess
		if failure != "" {
			detail["failure"] = failure
			res = audit.ResultFailure
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionApprovalApprove, ResourceType: "approval_request",
			Resource: "#" + itoa(r.Number), Detail: detail, Result: res,
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if after != nil {
		after()
	}
	return s.get(ctx, in)
}

// failureCode names why an approved operation could not apply: the first
// field's code, such as stale or key_exists, when the problem has fields.
func failureCode(p *apierr.Problem) string {
	if len(p.Errors) > 0 && p.Errors[0].Code != "" {
		return p.Errors[0].Code
	}
	return p.Code
}

// execute applies r as its submitter in a savepoint, so a failure keeps
// nothing of the operation while the decision is still recorded.
func (s *Service) execute(ctx context.Context, q *gen.Queries, tx pgx.Tx, org gen.Org, h Handler, r gen.ApprovalRequest) (Outcome, error) {
	gone := apierr.Conflict(CodeSubmitterGone, "the submitter can no longer act in this organization")
	p, err := s.Access.Subject(ctx, org, r.SubmitterType, r.SubmitterID)
	if err != nil {
		var prob *apierr.Problem
		if db.IsNotFound(err) || errors.As(err, &prob) {
			return Outcome{}, gone
		}
		return Outcome{}, err
	}
	sctx := auth.WithPrincipal(ctx, p)
	acc, err := s.Access.ForPrincipal(sctx, org, p)
	if err != nil {
		var prob *apierr.Problem
		if errors.As(err, &prob) && prob.Status != http.StatusInternalServerError {
			return Outcome{}, gone
		}
		return Outcome{}, err
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return Outcome{}, err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	out, err := h.Execute(sctx, q.WithTx(sp), acc, r)
	if err != nil {
		return Outcome{}, err
	}
	return out, sp.Commit(ctx)
}

// RejectInput rejects a request.
type RejectInput struct {
	NumberParam
	Body struct {
		Reason string `json:"reason" doc:"Shown to the submitter"`
	}
}

func (s *Service) reject(ctx context.Context, in *RejectInput) (*ApprovalDetailOutput, error) {
	reason := strings.TrimSpace(in.Body.Reason)
	if reason == "" {
		return nil, apierr.Invalid(apierr.Field("body.reason", CodeReasonRequired, "a reason is required"))
	}
	if utf8.RuneCountInString(reason) > MaxReason {
		return nil, apierr.Invalid(apierr.Field("body.reason", "too_long", "at most 500 characters"))
	}
	return s.decide(ctx, in.NumberParam, StatusRejected, reason)
}

func (s *Service) withdraw(ctx context.Context, in *NumberParam) (*ApprovalDetailOutput, error) {
	return s.decide(ctx, *in, StatusWithdrawn, "")
}

// decide rejects or withdraws a waiting request.
func (s *Service) decide(ctx context.Context, in NumberParam, status, reason string) (*ApprovalDetailOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	row, err := s.load(ctx, acc, in.Number)
	if err != nil {
		return nil, err
	}
	action := audit.ActionApprovalReject
	if status == StatusWithdrawn {
		action = audit.ActionApprovalWithdraw
		if !own(acc, row.SubmitterType, row.SubmitterID) {
			return nil, apierr.Forbidden()
		}
	} else if err := acc.Require(ItemRequests, policy.Edit); err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		r, err := q.LockApprovalRequest(ctx, row.ID)
		if err != nil {
			return err
		}
		if r.Status != StatusPending || !r.ExpiresAt.After(time.Now()) {
			return apierr.Conflict(CodeDecided, "the request is no longer waiting for a decision")
		}
		// A machine identity withdrawing its own request is named, not linked to a user.
		var by *uuid.UUID
		if !acc.Principal.IsMachine() {
			by = &acc.Principal.UserID
		}
		if err := q.DecideApprovalRequest(ctx, gen.DecideApprovalRequestParams{
			ID: r.ID, Status: status, DecidedBy: by, DecidedByName: acc.Principal.Name(), Reason: reason,
		}); err != nil {
			return err
		}
		detail := map[string]any{"request": r.Number, "kind": r.Kind, "submitter": r.SubmitterName}
		if reason != "" {
			detail["reason"] = reason
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: action, ResourceType: "approval_request", Resource: "#" + itoa(r.Number), Detail: detail,
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.get(ctx, &in)
}

func itoa(n int32) string { return strconv.Itoa(int(n)) }

// Protection ----------------------------------------------------------------

// ProtectedEnvironment is an environment and its protection.
type ProtectedEnvironment struct {
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Color       string `json:"color" enum:"celadon,mist,gamboge,clay,graphite,indigo"`
	Protected   bool   `json:"protected"`
}

// ProtectedKey is a KMS signing key and its protection.
type ProtectedKey struct {
	Project   string `json:"project"`
	Key       string `json:"key"`
	Algorithm string `json:"algorithm"`
	Protected bool   `json:"protected"`
}

// ApprovalProtectionOutput lists what can be protected.
type ApprovalProtectionOutput struct {
	Body struct {
		Environments []ProtectedEnvironment `json:"environments"`
		KMSKeys      []ProtectedKey         `json:"kms_keys" doc:"Signing keys only"`
		Edit         bool                   `json:"edit" doc:"May turn protection on and off"`
	}
}

func (s *Service) protection(ctx context.Context, in *OrgParam) (*ApprovalProtectionOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require(ItemProtection, policy.View); err != nil {
		return nil, err
	}
	envs, err := s.DB.ListProtectionTargets(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	keys, err := s.DB.ListKMSKeys(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ApprovalProtectionOutput{}
	out.Body.Edit = acc.Settings.Can(ItemProtection, policy.Edit)
	out.Body.Environments = make([]ProtectedEnvironment, len(envs))
	for i, e := range envs {
		out.Body.Environments[i] = ProtectedEnvironment{Project: e.ProjectName, Environment: e.EnvironmentName, Color: e.Color, Protected: e.Protected}
	}
	out.Body.KMSKeys = []ProtectedKey{}
	for _, k := range keys {
		if k.Purpose == "sign" {
			out.Body.KMSKeys = append(out.Body.KMSKeys, ProtectedKey{Project: k.ProjectName, Key: k.Name, Algorithm: k.Algorithm, Protected: k.Protected})
		}
	}
	return out, nil
}

// ApprovalProtectionBody turns protection on or off.
type ApprovalProtectionBody struct {
	Protected bool `json:"protected"`
}

// ProtectEnvInput names an environment.
type ProtectEnvInput struct {
	OrgParam
	Project     string `path:"project"`
	Environment string `path:"environment"`
	Body        ApprovalProtectionBody
}

// ProtectKeyInput names a KMS key.
type ProtectKeyInput struct {
	OrgParam
	Project string `path:"project"`
	Key     string `path:"key"`
	Body    ApprovalProtectionBody
}

func (s *Service) protectEnv(ctx context.Context, in *ProtectEnvInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require(ItemProtection, policy.Edit); err != nil {
		return nil, err
	}
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: in.Project})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("project")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	env, err := s.DB.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: p.ID, Name: in.Environment})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("environment")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if env.Protected == in.Body.Protected {
		return nil, nil
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.SetEnvironmentProtected(ctx, gen.SetEnvironmentProtectedParams{ID: env.ID, Protected: in.Body.Protected}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionProtectionUpdate, ResourceType: "environment", Resource: p.Name + "/" + env.Name,
			Detail: map[string]any{"protected": in.Body.Protected},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

func (s *Service) protectKey(ctx context.Context, in *ProtectKeyInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require(ItemProtection, policy.Edit); err != nil {
		return nil, err
	}
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: in.Project})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("project")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	k, err := s.DB.GetKMSKey(ctx, gen.GetKMSKeyParams{ProjectID: p.ID, Name: in.Key})
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("KMS key")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if k.Purpose != "sign" {
		return nil, apierr.Conflict(CodeNotSigningKey, "only signing keys can be protected")
	}
	if k.Protected == in.Body.Protected {
		return nil, nil
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.SetKMSKeyProtected(ctx, gen.SetKMSKeyProtectedParams{ID: k.ID, Protected: in.Body.Protected}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionProtectionUpdate, ResourceType: "kms_key", Resource: p.Name + "/" + k.Name,
			Detail: map[string]any{"protected": in.Body.Protected},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
