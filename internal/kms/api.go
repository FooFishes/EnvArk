package kms

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/approvals"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// SettingsItem is KMS › 签名密钥: view shows every key of every project,
// edit creates and deletes them. Using a key always takes a path policy.
const SettingsItem = "kms.signing_keys"

// Error codes; the console shows its own text for each.
const (
	CodeInvalidKeyName  = "invalid_key_name"
	CodeInvalidAlg      = "invalid_algorithm"
	CodeWrongPurpose    = "key_purpose_mismatch"
	CodeInvalidDigest   = "invalid_digest"
	CodeInvalidScheme   = "invalid_scheme"
	CodeInvalidSig      = "invalid_signature"
	CodeInvalidCipher   = "invalid_ciphertext"
	CodeTooLarge        = "plaintext_too_large"
	CodeProjectNotFound = "project_not_found"
	CodeProtected       = "kms_key_protected"
)

// usageShown is how many uses the key page lists.
const usageShown = 50

// Service serves KMS keys.
type Service struct {
	DB     *db.DB
	Keys   *seal.Keyring
	Access *policy.Loader
	Log    *slog.Logger
}

// Register adds the KMS operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"kms"}
		return op
	}
	// Operations machine identities and the command line call too.
	use := func(op huma.Operation) huma.Operation {
		op = reg(op)
		op.Security = httpapi.SessionOrMachineAuth
		return op
	}
	k := "/orgs/{org}/projects/{project}/kms/keys"
	huma.Register(api.V1, use(huma.Operation{OperationID: "listKMSKeys", Method: http.MethodGet, Path: "/orgs/{org}/kms/keys", Summary: "List the KMS keys of some or all projects"}), s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createKMSKey", Method: http.MethodPost, Path: k, Summary: "Create a KMS key in a project", DefaultStatus: http.StatusCreated}), s.create)
	huma.Register(api.V1, use(huma.Operation{OperationID: "getKMSKey", Method: http.MethodGet, Path: k + "/{key}", Summary: "Get a KMS key, its public key and recent uses"}), s.get)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteKMSKey", Method: http.MethodDelete, Path: k + "/{key}", Summary: "Delete a KMS key", DefaultStatus: http.StatusNoContent}), s.delete)
	huma.Register(api.V1, use(huma.Operation{OperationID: "kmsSign", Method: http.MethodPost, Path: k + "/{key}/sign", Summary: "Sign a SHA-256 digest"}), s.sign)
	huma.Register(api.V1, use(huma.Operation{OperationID: "kmsVerify", Method: http.MethodPost, Path: k + "/{key}/verify", Summary: "Verify a signature over a SHA-256 digest"}), s.verify)
	huma.Register(api.V1, use(huma.Operation{OperationID: "kmsEncrypt", Method: http.MethodPost, Path: k + "/{key}/encrypt", Summary: "Encrypt up to 64 KiB"}), s.encrypt)
	huma.Register(api.V1, use(huma.Operation{OperationID: "kmsDecrypt", Method: http.MethodPost, Path: k + "/{key}/decrypt", Summary: "Decrypt a ciphertext of this key"}), s.decrypt)
}

// KMSKeyCan is what the caller may do with a key.
type KMSKeyCan struct {
	Sign   bool `json:"sign" doc:"Sign and verify"`
	Crypt  bool `json:"crypt" doc:"Encrypt and decrypt"`
	Manage bool `json:"manage" doc:"Delete the key"`
}

// Key is a KMS key as listed.
type KMSKey struct {
	Project     string     `json:"project"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Purpose     string     `json:"purpose" enum:"sign,encrypt"`
	Algorithm   string     `json:"algorithm" enum:"ecdsa-p256,ecdsa-p384,rsa-2048,rsa-3072,rsa-4096,aes-256-gcm"`
	Protected   bool       `json:"protected" doc:"Every signature waits for approval"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	Can         KMSKeyCan  `json:"can"`
}

// KMSUsage is one use of a key.
type KMSUsage struct {
	Operation string    `json:"operation" enum:"sign,verify,encrypt,decrypt"`
	Digest    string    `json:"digest,omitempty" doc:"SHA-256 digest in hexadecimal, for sign and verify"`
	Actor     string    `json:"actor"`
	ActorType string    `json:"actor_type" enum:"user,machine,system"`
	IP        string    `json:"ip,omitempty"`
	At        time.Time `json:"at"`
}

// KMSKeyDetail is a key with its public key and recent uses.
type KMSKeyDetail struct {
	KMSKey
	PublicKey string     `json:"public_key,omitempty" doc:"PEM; absent for symmetric keys"`
	Usage     []KMSUsage `json:"usage"`
}

// ListKMSKeysInput selects projects; none lists every project the caller sees.
type ListKMSKeysInput struct {
	Org      string   `path:"org"`
	Projects []string `query:"project" doc:"Project names; repeat for several"`
}

// KMSKeysOutput lists keys.
type KMSKeysOutput struct {
	Body struct {
		Keys []KMSKey `json:"keys"`
	}
}

// visible reports whether the caller sees a key at all.
func visible(acc *policy.Access, project uuid.UUID, name string) bool {
	return acc.CanIn(project, SettingsItem, policy.View) || acc.Paths.SeesKMSKey(project, name)
}

func canOf(acc *policy.Access, project uuid.UUID, name string) KMSKeyCan {
	machine := acc.Principal.Machine != nil
	return KMSKeyCan{
		Sign:   acc.Paths.CanKMS(project, name, policy.ActionSign),
		Crypt:  acc.Paths.CanKMS(project, name, policy.ActionCrypt),
		Manage: !machine && (acc.CanIn(project, SettingsItem, policy.Edit) || acc.Paths.CanKMS(project, name, policy.ActionManage)),
	}
}

func (s *Service) list(ctx context.Context, in *ListKMSKeysInput) (*KMSKeysOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListKMSKeys(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &KMSKeysOutput{}
	out.Body.Keys = []KMSKey{}
	for _, r := range rows {
		if len(in.Projects) > 0 && !slices.Contains(in.Projects, r.ProjectName) {
			continue
		}
		if !visible(acc, r.ProjectID, r.Name) {
			continue
		}
		out.Body.Keys = append(out.Body.Keys, KMSKey{
			Project: r.ProjectName, Name: r.Name, Description: r.Description, Purpose: r.Purpose, Algorithm: r.Algorithm,
			Protected: r.Protected, CreatedBy: r.CreatedByName, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, Can: canOf(acc, r.ProjectID, r.Name),
		})
	}
	return out, nil
}

// KMSProjectInput names a project.
type KMSProjectInput struct {
	Org     string `path:"org"`
	Project string `path:"project"`
}

// CreateKMSKeyInput creates a key.
type CreateKMSKeyInput struct {
	KMSProjectInput
	Body struct {
		Name        string `json:"name" doc:"Lowercase letters, digits and hyphens, e.g. android-release"`
		Description string `json:"description,omitempty" maxLength:"500"`
		Algorithm   string `json:"algorithm" doc:"ecdsa-p256, ecdsa-p384, rsa-2048, rsa-3072, rsa-4096 sign; aes-256-gcm encrypts"`
	}
}

// KMSKeyOutput is one key.
type KMSKeyOutput struct{ Body KMSKeyDetail }

// project finds a project the caller sees; 404 otherwise.
func (s *Service) project(ctx context.Context, acc *policy.Access, name string) (gen.Project, error) {
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: name})
	if db.IsNotFound(err) {
		return gen.Project{}, apierr.NotFound("project")
	}
	if err != nil {
		return gen.Project{}, apierr.Internal(err)
	}
	if !acc.Paths.SeesProject(p.ID) && !acc.CanIn(p.ID, SettingsItem, policy.View) && !acc.CanIn(p.ID, "secrets.projects", policy.View) {
		return gen.Project{}, apierr.NotFound("project")
	}
	return p, nil
}

func (s *Service) create(ctx context.Context, in *CreateKMSKeyInput) (*KMSKeyOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, err := s.project(ctx, acc, in.Project)
	if err != nil {
		return nil, err
	}
	if acc.Principal.Machine != nil || !(acc.CanIn(p.ID, SettingsItem, policy.Edit) || acc.Paths.CanKMSAll(p.ID, policy.ActionManage)) {
		return nil, apierr.Forbidden()
	}
	name := strings.TrimSpace(in.Body.Name)
	var fields []apierr.FieldError
	if !policy.ValidName(name) {
		fields = append(fields, apierr.Field("body.name", CodeInvalidKeyName, "lowercase letters, digits and hyphens"))
	}
	purpose := PurposeOf(in.Body.Algorithm)
	if purpose == "" {
		fields = append(fields, apierr.Field("body.algorithm", CodeInvalidAlg, "unknown algorithm"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	id := uuid.NewV7()
	g, err := Generate(pk, id, in.Body.Algorithm)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	creator := acc.Principal.UserID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateKMSKey(ctx, gen.CreateKMSKeyParams{
			ID: id, OrgID: acc.Org.ID, ProjectID: p.ID, Name: name, Description: strings.TrimSpace(in.Body.Description),
			Purpose: purpose, Algorithm: in.Body.Algorithm, PublicKey: g.PublicKey, Material: g.Material,
			CreatedBy: &creator, CreatedByName: acc.Principal.Name(),
		}); err != nil {
			return err
		}
		// The creator may use the key they made, like the creator of a project.
		if !acc.Paths.CanKMS(p.ID, name, policy.ActionSign) || !acc.Paths.CanKMS(p.ID, name, policy.ActionCrypt) {
			acts := make([]string, len(policy.KMSActions))
			for i, a := range policy.KMSActions {
				acts[i] = string(a)
			}
			if err := q.CreatePathPolicy(ctx, gen.CreatePathPolicyParams{
				ID: uuid.NewV7(), OrgID: acc.Org.ID, ProjectID: p.ID, SubjectType: "user", SubjectID: creator,
				Scope: policy.KMSScope(name), Actions: acts, CreatedBy: &creator,
			}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionKMSKeyCreate, ResourceType: "kms_key", Resource: p.Name + "/" + name,
			Detail: map[string]any{"algorithm": in.Body.Algorithm},
		})
	})
	if db.IsUniqueViolation(err, "kms_keys_name_key") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "key name taken", apierr.Field("body.name", apierr.CodeNameTaken, "key name taken"))
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.detail(ctx, in.Org, p.Name, name)
}

// KMSKeyInput names a key.
type KMSKeyInput struct {
	Org     string `path:"org"`
	Project string `path:"project"`
	Key     string `path:"key"`
}

// load finds a key the caller sees; 404 otherwise.
func (s *Service) load(ctx context.Context, acc *policy.Access, project, name string) (gen.Project, gen.KmsKey, error) {
	p, err := s.project(ctx, acc, project)
	if err != nil {
		return p, gen.KmsKey{}, err
	}
	k, err := s.DB.GetKMSKey(ctx, gen.GetKMSKeyParams{ProjectID: p.ID, Name: name})
	if db.IsNotFound(err) || (err == nil && !visible(acc, p.ID, name)) {
		return p, gen.KmsKey{}, apierr.NotFound("KMS key")
	}
	if err != nil {
		return p, gen.KmsKey{}, apierr.Internal(err)
	}
	return p, k, nil
}

func (s *Service) get(ctx context.Context, in *KMSKeyInput) (*KMSKeyOutput, error) {
	return s.detail(ctx, in.Org, in.Project, in.Key)
}

func (s *Service) detail(ctx context.Context, org, project, name string) (*KMSKeyOutput, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	p, k, err := s.load(ctx, acc, project, name)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListKMSUsage(ctx, gen.ListKMSUsageParams{KeyID: k.ID, Limit: usageShown})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &KMSKeyOutput{Body: KMSKeyDetail{
		KMSKey: KMSKey{
			Project: p.Name, Name: k.Name, Description: k.Description, Purpose: k.Purpose, Algorithm: k.Algorithm,
			Protected: k.Protected, CreatedBy: k.CreatedByName, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, Can: canOf(acc, p.ID, k.Name),
		},
		PublicKey: PublicKeyPEM(k.PublicKey),
		Usage:     make([]KMSUsage, 0, len(rows)),
	}}
	for _, r := range rows {
		u := KMSUsage{Operation: r.Operation, Actor: r.ActorName, ActorType: r.ActorType, At: r.OccurredAt}
		if len(r.Digest) > 0 {
			u.Digest = hex.EncodeToString(r.Digest)
		}
		if r.Ip != nil {
			u.IP = *r.Ip
		}
		out.Body.Usage = append(out.Body.Usage, u)
	}
	return out, nil
}

func (s *Service) delete(ctx context.Context, in *KMSKeyInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, k, err := s.load(ctx, acc, in.Project, in.Key)
	if err != nil {
		return nil, err
	}
	if !canOf(acc, p.ID, k.Name).Manage {
		return nil, apierr.Forbidden()
	}
	if k.Protected {
		return nil, apierr.Conflict(CodeProtected, "turn approval protection off before deleting the key")
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeleteKMSKey(ctx, k.ID); err != nil {
			return err
		}
		// Grants on the key alone go with it; a key created later under the
		// same name starts without them.
		if err := q.DeleteScopePolicies(ctx, gen.DeleteScopePoliciesParams{ProjectID: p.ID, Scope: policy.KMSScope(k.Name)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionKMSKeyDelete, ResourceType: "kms_key", Resource: p.Name + "/" + k.Name,
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// operation prepares one use of a key: the caller must hold action, and the
// key must serve purpose. Refusals of a key the caller sees are audited.
func (s *Service) operation(ctx context.Context, in *KMSKeyInput, action policy.Action, purpose, op string) (*policy.Access, gen.Project, gen.KmsKey, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, gen.Project{}, gen.KmsKey{}, err
	}
	p, err := s.project(ctx, acc, in.Project)
	if err != nil {
		return nil, p, gen.KmsKey{}, err
	}
	k, err := s.DB.GetKMSKey(ctx, gen.GetKMSKeyParams{ProjectID: p.ID, Name: in.Key})
	if db.IsNotFound(err) {
		return nil, p, k, apierr.NotFound("KMS key")
	}
	if err != nil {
		return nil, p, k, apierr.Internal(err)
	}
	if !acc.Paths.CanKMS(p.ID, k.Name, action) {
		audit.RecordBestEffort(ctx, s.DB.Queries, s.Log, audit.Event{
			OrgID: &acc.Org.ID, Action: "kms." + op, ResourceType: "kms_key", Resource: p.Name + "/" + k.Name, Result: audit.ResultDenied,
		})
		if !visible(acc, p.ID, k.Name) {
			return nil, p, k, apierr.NotFound("KMS key")
		}
		return nil, p, k, apierr.Forbidden()
	}
	if k.Purpose != purpose {
		return nil, p, k, apierr.Conflict(CodeWrongPurpose, "the key is a "+k.Purpose+" key")
	}
	return acc, p, k, nil
}

// record writes the use and its audit event.
func (s *Service) record(ctx context.Context, acc *policy.Access, p gen.Project, k gen.KmsKey, op string, digest []byte) error {
	return s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error { return recordUse(ctx, q, acc, p, k, op, digest) })
}

// recordUse writes the use and its audit event inside q's transaction.
func recordUse(ctx context.Context, q *gen.Queries, acc *policy.Access, p gen.Project, k gen.KmsKey, op string, digest []byte) error {
	// The use of a single-use grant commits with the record.
	action := policy.ActionCrypt
	if op == "sign" || op == "verify" {
		action = policy.ActionSign
	}
	if !acc.Paths.UseNamed(policy.KindKMS, p.ID, k.Name, action) {
		return apierr.Forbidden()
	}
	if err := acc.Claim(ctx, q); err != nil {
		return err
	}
	actorType, actorID := "user", acc.Principal.UserID
	if acc.Principal.Machine != nil {
		actorType, actorID = "machine", acc.Principal.Machine.ID
	}
	var ip *string
	if v := audit.ClientIP(ctx); v != "" {
		ip = &v
	}
	detail := map[string]any{}
	if digest != nil {
		detail["digest"] = hex.EncodeToString(digest)
	}
	if err := q.RecordKMSUsage(ctx, gen.RecordKMSUsageParams{
		ID: uuid.NewV7(), KeyID: k.ID, Operation: op, Digest: digest,
		ActorType: actorType, ActorID: &actorID, ActorName: acc.Principal.Name(), Ip: ip,
	}); err != nil {
		return err
	}
	return audit.Record(ctx, q, audit.Event{
		OrgID: &acc.Org.ID, Action: "kms." + op, ResourceType: "kms_key", Resource: p.Name + "/" + k.Name, Detail: detail,
	})
}

// KMSSignInput signs a digest.
type KMSSignInput struct {
	KMSKeyInput
	Body struct {
		Digest string `json:"digest" doc:"SHA-256 digest of the artifact in hexadecimal, optionally prefixed with sha256:"`
		Scheme string `json:"scheme,omitempty" enum:"pkcs1v15,pss" doc:"RSA keys only; pkcs1v15 by default"`
		Note   string `json:"note,omitempty" maxLength:"500" doc:"Shown to approvers when the key is protected"`
	}
}

// KMSSignOutput is a signature, or, for a protected key, the approval
// request that holds the signing (202).
type KMSSignOutput struct {
	Status int
	Body   struct {
		Signature string                 `json:"signature,omitempty" doc:"Base64; ASN.1 DER for ECDSA"`
		Algorithm string                 `json:"algorithm"`
		Scheme    string                 `json:"scheme,omitempty"`
		Approval  *approvals.ApprovalRef `json:"approval,omitempty" doc:"Set when the key is protected: read the request with getApprovalRequest until it is approved, then take its signature"`
	}
}

func badRequest(err error) error {
	switch {
	case errors.Is(err, ErrDigest):
		return apierr.Invalid(apierr.Field("body.digest", CodeInvalidDigest, err.Error()))
	case errors.Is(err, ErrScheme):
		return apierr.Invalid(apierr.Field("body.scheme", CodeInvalidScheme, err.Error()))
	case errors.Is(err, ErrCiphertext):
		return apierr.Invalid(apierr.Field("body.ciphertext", CodeInvalidCipher, err.Error()))
	}
	return apierr.Internal(err)
}

func (s *Service) sign(ctx context.Context, in *KMSSignInput) (*KMSSignOutput, error) {
	digest, err := ParseDigest(in.Body.Digest)
	if err != nil {
		return nil, badRequest(err)
	}
	acc, p, k, err := s.operation(ctx, &in.KMSKeyInput, policy.ActionSign, PurposeSign, "sign")
	if err != nil {
		return nil, err
	}
	if k.Protected {
		return s.holdSign(ctx, acc, p, k, digest, in.Body.Scheme, in.Body.Note)
	}
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	sig, scheme, err := Sign(pk, k.ID, k.Algorithm, k.Material, digest, in.Body.Scheme)
	if err != nil {
		return nil, badRequest(err)
	}
	if err := s.record(ctx, acc, p, k, "sign", digest); err != nil {
		return nil, apierr.Internal(err)
	}
	out := &KMSSignOutput{Status: http.StatusOK}
	out.Body.Signature = base64.StdEncoding.EncodeToString(sig)
	out.Body.Algorithm = k.Algorithm
	out.Body.Scheme = scheme
	return out, nil
}

// KMSVerifyInput checks a signature.
type KMSVerifyInput struct {
	KMSKeyInput
	Body struct {
		Digest    string `json:"digest" doc:"SHA-256 digest in hexadecimal"`
		Signature string `json:"signature" doc:"Base64"`
		Scheme    string `json:"scheme,omitempty" enum:"pkcs1v15,pss"`
	}
}

// KMSVerifyOutput says whether the signature is valid.
type KMSVerifyOutput struct {
	Body struct {
		Valid bool `json:"valid"`
	}
}

func (s *Service) verify(ctx context.Context, in *KMSVerifyInput) (*KMSVerifyOutput, error) {
	digest, err := ParseDigest(in.Body.Digest)
	if err != nil {
		return nil, badRequest(err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.Body.Signature))
	if err != nil {
		return nil, apierr.Invalid(apierr.Field("body.signature", CodeInvalidSig, "signature must be Base64"))
	}
	acc, p, k, err := s.operation(ctx, &in.KMSKeyInput, policy.ActionSign, PurposeSign, "verify")
	if err != nil {
		return nil, err
	}
	ok, err := Verify(k.Algorithm, k.PublicKey, digest, sig, in.Body.Scheme)
	if err != nil {
		return nil, badRequest(err)
	}
	if err := s.record(ctx, acc, p, k, "verify", digest); err != nil {
		return nil, apierr.Internal(err)
	}
	out := &KMSVerifyOutput{}
	out.Body.Valid = ok
	return out, nil
}

// KMSEncryptInput encrypts data.
type KMSEncryptInput struct {
	KMSKeyInput
	Body struct {
		Plaintext string `json:"plaintext" doc:"Base64, at most 64 KiB decoded"`
		Context   string `json:"context,omitempty" maxLength:"256" doc:"Must be given again to decrypt"`
	}
}

// KMSEncryptOutput is a ciphertext.
type KMSEncryptOutput struct {
	Body struct {
		Ciphertext string `json:"ciphertext" doc:"envark:v1:… ; only this key decrypts it"`
	}
}

func (s *Service) encrypt(ctx context.Context, in *KMSEncryptInput) (*KMSEncryptOutput, error) {
	pt, err := base64.StdEncoding.DecodeString(in.Body.Plaintext)
	if err != nil {
		return nil, apierr.Invalid(apierr.Field("body.plaintext", "invalid_base64", "plaintext must be Base64"))
	}
	if len(pt) > MaxPlaintext {
		return nil, apierr.Invalid(apierr.Field("body.plaintext", CodeTooLarge, "at most 64 KiB"))
	}
	acc, p, k, err := s.operation(ctx, &in.KMSKeyInput, policy.ActionCrypt, PurposeEncrypt, "encrypt")
	if err != nil {
		return nil, err
	}
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	ct, err := Encrypt(pk, k.ID, k.Material, pt, in.Body.Context)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := s.record(ctx, acc, p, k, "encrypt", nil); err != nil {
		return nil, apierr.Internal(err)
	}
	out := &KMSEncryptOutput{}
	out.Body.Ciphertext = ct
	return out, nil
}

// KMSDecryptInput decrypts a ciphertext.
type KMSDecryptInput struct {
	KMSKeyInput
	Body struct {
		Ciphertext string `json:"ciphertext"`
		Context    string `json:"context,omitempty" maxLength:"256"`
	}
}

// KMSDecryptOutput is the plaintext.
type KMSDecryptOutput struct {
	Body struct {
		Plaintext string `json:"plaintext" doc:"Base64"`
	}
}

func (s *Service) decrypt(ctx context.Context, in *KMSDecryptInput) (*KMSDecryptOutput, error) {
	acc, p, k, err := s.operation(ctx, &in.KMSKeyInput, policy.ActionCrypt, PurposeEncrypt, "decrypt")
	if err != nil {
		return nil, err
	}
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	pt, err := Decrypt(pk, k.ID, k.Material, in.Body.Ciphertext, in.Body.Context)
	if err != nil {
		return nil, badRequest(err)
	}
	if err := s.record(ctx, acc, p, k, "decrypt", nil); err != nil {
		return nil, apierr.Internal(err)
	}
	out := &KMSDecryptOutput{}
	out.Body.Plaintext = base64.StdEncoding.EncodeToString(pt)
	return out, nil
}

// Visible reports whether the caller sees the KMS key in lists.
func Visible(acc *policy.Access, project uuid.UUID, name string) bool {
	return visible(acc, project, name)
}
