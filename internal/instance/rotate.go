package instance

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Codes of root key rotation.
const (
	CodeRotationExpired = "rotation_expired"
	CodeRotationKey     = "rotation_key_mismatch"
	CodeRootKeyChanged  = "root_key_changed"
)

// A rotation waits in Redis between preparing and confirming. It holds the
// check value of the new root key and the new escrow, never the key or the
// recovery code: the console sends the key, or the shares, back on
// confirmation, so the root key does not pass through Redis.
func rotationKey(id string) string { return "envark:root-key-rotation:" + id }

type pendingRotation struct {
	By     uuid.UUID `json:"by"`
	From   []byte    `json:"from"` // check value of the root key being replaced
	Check  []byte    `json:"check"`
	Escrow []byte    `json:"escrow"`
}

func registerRotation(api *httpapi.API, s *Service) {
	authed := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"instance"}
		return op
	}
	const p = "/instance/root-key/rotation"
	huma.Register(api.V1, authed(huma.Operation{
		OperationID: "prepareRootKeyRotation", Method: http.MethodPost, Path: p,
		Summary: "Hand out a new root key, or its shares, and a new recovery kit",
		Description: "Changes nothing yet: confirmRootKeyRotation, within ten minutes and with the key or the shares handed out, makes the switch. " +
			"Needs a recent identity check.",
	}), s.prepareRotation)
	huma.Register(api.V1, authed(huma.Operation{
		OperationID: "confirmRootKeyRotation", Method: http.MethodPost, Path: p + "/{rotation}",
		Summary: "Replace the root key with the one prepareRootKeyRotation handed out",
		Description: "Wraps the system key and the master keys of every organization and project under the new root key in one transaction. " +
			"This server uses the new key at once; the other servers of the instance seal themselves within seconds.",
	}), s.confirmRotation)
}

// RotationOutput hands out the new root key, or its shares, and a recovery kit, once.
type RotationOutput struct {
	Body struct {
		RotationID string   `json:"rotation_id" doc:"Pass to confirmRootKeyRotation"`
		RootKey    string   `json:"root_key,omitempty" doc:"The whole new root key, in Base64 as ENVARK_MASTER_KEY takes it"`
		Shares     []string `json:"shares,omitempty" doc:"With manual unseal by shares: the new shares, as many as before"`
		Threshold  int      `json:"threshold,omitempty"`
		KitName    string   `json:"kit_file_name"`
		Kit        string   `json:"kit" doc:"Text of the new recovery kit file"`
	}
}

func (s *Service) prepareRotation(ctx context.Context, _ *struct{}) (*RotationOutput, error) {
	p, err := requireInstanceAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if !p.RecentlyVerified(time.Now(), auth.ReauthWindow) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeReauthRequired, "confirm your identity first")
	}
	if s.Keys.Sealed() {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "root key not loaded")
	}
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	root, recovery := crypto.NewKey(), crypto.NewKey()
	out := &RotationOutput{}
	if inst.Custody == CustodyManual && inst.UnsealShares != nil && inst.UnsealThreshold != nil {
		if out.Body.Shares, err = seal.Split(root, int(*inst.UnsealShares), int(*inst.UnsealThreshold)); err != nil {
			return nil, apierr.Internal(err)
		}
		out.Body.Threshold = int(*inst.UnsealThreshold)
	} else {
		out.Body.RootKey = root.Base64()
	}
	raw, err := json.Marshal(pendingRotation{
		By: p.UserID, From: inst.RootKeyCheck, Check: seal.CheckValue(root), Escrow: crypto.Seal(recovery, root[:], EscrowAAD),
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	id := uuid.NewV4().String()
	if err := s.Redis.Set(ctx, rotationKey(id), raw, switchTTL).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.RotationID = id
	out.Body.KitName = "envark-recovery-kit.txt"
	out.Body.Kit = RecoveryKitText(i18n.FromContext(ctx), inst.Fingerprint, recovery, time.Now())
	return out, nil
}

// ConfirmRotationInput carries the new root key, or enough of its shares.
type ConfirmRotationInput struct {
	Rotation string `path:"rotation"`
	Body     struct {
		RootKey string   `json:"root_key,omitempty" maxLength:"200" doc:"The new root key as handed out"`
		Shares  []string `json:"shares,omitempty" maxItems:"10" doc:"The new shares as handed out; the threshold is enough"`
	}
}

func (s *Service) confirmRotation(ctx context.Context, in *ConfirmRotationInput) (*RootKeyOutput, error) {
	p, err := requireInstanceAdmin(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := s.Redis.Get(ctx, rotationKey(in.Rotation)).Bytes()
	expired := apierr.Conflict(CodeRotationExpired, "prepare the rotation again")
	if err != nil {
		return nil, expired
	}
	var pr pendingRotation
	if json.Unmarshal(raw, &pr) != nil || pr.By != p.UserID {
		return nil, expired
	}
	root, err := rotationRoot(in.Body.RootKey, in.Body.Shares)
	if err != nil || !seal.VerifyCheckValue(root, pr.Check) {
		return nil, apierr.Invalid(apierr.Field("body", CodeRotationKey, "not the root key handed out for this rotation"))
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, tx pgx.Tx) error {
		inst, err := q.GetInstanceForUpdate(ctx)
		if err != nil {
			return err
		}
		from, err := s.Keys.Root()
		if err != nil {
			return apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "root key not loaded")
		}
		// Another rotation committed since this one was prepared, or this
		// server holds a root key the instance replaced.
		if string(inst.RootKeyCheck) != string(pr.From) || !seal.VerifyCheckValue(from, inst.RootKeyCheck) {
			return apierr.Conflict(CodeRootKeyChanged, "the root key changed since the rotation was prepared")
		}
		if err := RewrapRootKeys(ctx, tx, from, root, pr.Escrow); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionInstanceRootKeyRotate, ResourceType: "instance", Resource: inst.Fingerprint,
			Detail: map[string]any{"custody": inst.Custody},
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.Keys.Replace(root)
	s.Redis.Del(ctx, rotationKey(in.Rotation))
	s.Log.InfoContext(ctx, "root key rotated", "by", p.Name())
	return s.rootKey(ctx, nil)
}

func rotationRoot(key string, shares []string) (crypto.Key, error) {
	if key = strings.TrimSpace(key); key != "" {
		return crypto.ParseKey(key)
	}
	if len(shares) == 0 {
		return crypto.Key{}, errors.New("no key")
	}
	parts := make([]seal.Share, 0, len(shares))
	for _, sh := range shares {
		b, err := seal.ParseShare(sh)
		if err != nil {
			return crypto.Key{}, err
		}
		parts = append(parts, b)
	}
	return seal.Combine(parts)
}

// LockRootKey holds off a root key rotation until tx ends, and fails when this
// server holds a root key the instance no longer uses: call it in the
// transaction that stores a key wrapped under the root key, before wrapping.
func LockRootKey(ctx context.Context, q *gen.Queries, keys *seal.Keyring) error {
	kcv, err := q.ShareInstanceKeyCheck(ctx)
	if err != nil {
		return err
	}
	root, err := keys.Root()
	if err != nil {
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "root key not loaded")
	}
	if !seal.VerifyCheckValue(root, kcv) {
		keys.Reseal(root)
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "the root key was rotated: unseal this server with the new root key")
	}
	return nil
}

// WatchRootKey seals this server once another server of the instance rotated
// the root key, so that it neither reads with the old key nor wraps new keys
// under it. It checks every interval until ctx ends.
func WatchRootKey(ctx context.Context, d *db.DB, keys *seal.Keyring, log *slog.Logger, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		root, err := keys.Root()
		if err != nil {
			continue
		}
		inst, err := d.GetInstance(ctx)
		if err != nil {
			continue
		}
		if !seal.VerifyCheckValue(root, inst.RootKeyCheck) {
			keys.Reseal(root)
			log.WarnContext(ctx, "the root key was rotated on another server: this server is sealed until it is unsealed with the new root key or restarted with it")
		}
	}
}
