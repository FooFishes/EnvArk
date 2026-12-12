package kms

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/approvals"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// signSummary is what a held signing request stores: nothing secret.
type signSummary struct {
	Digest    string `json:"digest"`
	Scheme    string `json:"scheme,omitempty"`
	Algorithm string `json:"algorithm"`
}

// holdSign stores a signing request for a protected key instead of signing.
func (s *Service) holdSign(ctx context.Context, acc *policy.Access, p gen.Project, k gen.KmsKey, digest []byte, scheme, note string) (*KMSSignOutput, error) {
	scheme, err := schemeFor(k.Algorithm, scheme)
	if err != nil {
		return nil, badRequest(err)
	}
	keyID := k.ID
	var ref approvals.ApprovalRef
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		ref, err = approvals.Submit(ctx, q, approvals.Submission{
			Org: acc.Org, Kind: approvals.KindKMSSign, ProjectID: p.ID, KMSKeyID: &keyID, Note: note, Principal: acc.Principal,
			Summary:      map[string]any{"digest": hex.EncodeToString(digest), "scheme": scheme, "algorithm": k.Algorithm},
			ResourceType: "kms_key", Resource: p.Name + "/" + k.Name,
		})
		return err
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &KMSSignOutput{Status: http.StatusAccepted}
	out.Body.Algorithm, out.Body.Scheme, out.Body.Approval = k.Algorithm, scheme, &ref
	return out, nil
}

// ApprovalHandler signs approved signing requests.
func (s *Service) ApprovalHandler() approvals.Handler { return signHandler{s} }

type signHandler struct{ s *Service }

func (h signHandler) Execute(ctx context.Context, q *gen.Queries, acc *policy.Access, r gen.ApprovalRequest) (approvals.Outcome, error) {
	gone := apierr.Conflict(apierr.CodeStale, "the key no longer exists")
	if r.KmsKeyID == nil {
		return approvals.Outcome{}, gone
	}
	k, err := q.GetKMSKeyByID(ctx, *r.KmsKeyID)
	if db.IsNotFound(err) {
		return approvals.Outcome{}, gone
	}
	if err != nil {
		return approvals.Outcome{}, err
	}
	p, err := q.GetProjectByID(ctx, k.ProjectID)
	if err != nil {
		return approvals.Outcome{}, err
	}
	// The submitter must still be allowed to sign with the key.
	if !acc.Paths.CanKMS(p.ID, k.Name, policy.ActionSign) {
		return approvals.Outcome{}, apierr.Forbidden()
	}
	var sm signSummary
	if err := json.Unmarshal(r.Summary, &sm); err != nil {
		return approvals.Outcome{}, err
	}
	digest, err := hex.DecodeString(sm.Digest)
	if err != nil {
		return approvals.Outcome{}, err
	}
	pk, err := h.s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return approvals.Outcome{}, err
	}
	sig, scheme, err := Sign(pk, k.ID, k.Algorithm, k.Material, digest, sm.Scheme)
	if errors.Is(err, ErrScheme) {
		return approvals.Outcome{}, apierr.Conflict(CodeInvalidScheme, "the scheme does not fit the key")
	}
	if err != nil {
		return approvals.Outcome{}, err
	}
	if err := recordUse(ctx, q, acc, p, k, "sign", digest); err != nil {
		return approvals.Outcome{}, err
	}
	return approvals.Outcome{Result: map[string]any{
		"signature": base64.StdEncoding.EncodeToString(sig), "algorithm": k.Algorithm, "scheme": scheme,
	}}, nil
}
