package instance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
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
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Custody values.
const (
	CustodyAuto   = "auto"
	CustodyManual = "manual"
)

// Problem codes of unsealing and switching custody.
const (
	CodeNotSealed        = "not_sealed"
	CodeKeyOrShare       = "key_or_share"
	CodeInvalidRootKey   = "invalid_root_key"
	CodeWrongRootKey     = "wrong_root_key"
	CodeInvalidShare     = "invalid_share"
	CodeShareDuplicate   = "share_duplicate"
	CodeShareOtherSet    = "share_other_set"
	CodeCustodyUnchanged = "custody_unchanged"
	CodeInvalidShares    = "invalid_shares"
	CodeSwitchExpired    = "switch_expired"
)

// shareTTL is how long shares entered on the unseal page wait for the rest.
const shareTTL = 10 * time.Minute

// switchTTL is how long a prepared custody switch waits for confirmation.
const switchTTL = 10 * time.Minute

func switchKey(id string) string { return "envark:custody-switch:" + id }

// unsealProgress holds the shares entered so far, in this server's memory
// only.
type unsealProgress struct {
	mu     sync.Mutex
	shares []seal.Share
	// first is when the first of the shares was entered: the rest are due
	// within shareTTL of it.
	first time.Time
}

// taken returns the shares still waiting, dropping them once they are stale.
func (u *unsealProgress) taken(now time.Time) []seal.Share {
	if len(u.shares) > 0 && now.Sub(u.first) > shareTTL {
		u.reset()
	}
	return u.shares
}

// errShareDuplicate means the share was entered already.
var errShareDuplicate = errors.New("share entered already")

// add takes one more share at now. Once the shares make up as many as their
// set needs, it returns them to combine. A share of another set than the
// ones entered, or one entered already, is refused and the others stay.
func (u *unsealProgress) add(part seal.Share, now time.Time) ([]seal.Share, error) {
	taken := u.taken(now)
	for _, p := range taken {
		if p.Set != part.Set {
			return nil, seal.ErrShareSetMismatch
		}
		if p.ID() == part.ID() {
			return nil, errShareDuplicate
		}
	}
	if len(taken) == 0 {
		u.first = now
	}
	u.shares = append(u.shares, part)
	if len(u.shares) < part.Threshold {
		return nil, nil
	}
	return u.shares, nil
}

func (u *unsealProgress) reset() {
	for _, s := range u.shares {
		s.Clear()
	}
	u.shares = nil
}

func registerCustody(api *httpapi.API, s *Service) {
	open := func(op huma.Operation) huma.Operation {
		op.Tags = []string{"instance"}
		return op
	}
	huma.Register(api.V1, open(huma.Operation{
		OperationID: "getUnsealStatus", Method: http.MethodGet, Path: "/unseal",
		Summary:     "Whether this server is sealed, and the shares entered so far",
		Description: "Needs no session: a sealed server serves nothing else but meta. Tells which instance administrator is signed in to the unseal page.",
	}), s.unsealStatus)
	huma.Register(api.V1, open(huma.Operation{
		OperationID: "unseal", Method: http.MethodPost, Path: "/unseal",
		Summary: "Enter the root key, or one of its shares",
		Description: "Needs the unseal page sign-in of an instance administrator. The whole key unseals at once. Shares are kept in this server's memory until enough have been entered; " +
			"wrong shares are only found then, and all entered shares are dropped. Each server of the instance is unsealed on its own.",
	}), s.unsealEnter)
	huma.Register(api.V1, open(huma.Operation{
		OperationID: "resetUnseal", Method: http.MethodDelete, Path: "/unseal",
		Summary:     "Drop the shares entered so far",
		Description: "Needs the unseal page sign-in of an instance administrator.",
	}), s.unsealReset)
	registerUnsealLogin(api, s)

	authed := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"instance"}
		return op
	}
	registerRotation(api, s)
	const p = "/instance/root-key"
	huma.Register(api.V1, authed(huma.Operation{
		OperationID: "getRootKey", Method: http.MethodGet, Path: p,
		Summary: "How the root key is kept",
	}), s.rootKey)
	huma.Register(api.V1, authed(huma.Operation{
		OperationID: "prepareCustodySwitch", Method: http.MethodPost, Path: p + "/switch",
		Summary: "Hand out the root key, or its shares, for a new way of keeping it",
		Description: "Changes nothing yet: confirmCustodySwitch, within ten minutes, makes the switch. " +
			"The root key is not replaced, so what was handed out before keeps working.",
	}), s.prepareSwitch)
	huma.Register(api.V1, authed(huma.Operation{
		OperationID: "confirmCustodySwitch", Method: http.MethodPost, Path: p + "/switch/{switch}",
		Summary: "Switch how the root key is kept, once what prepareCustodySwitch handed out is saved",
	}), s.confirmSwitch)
}

// UnsealStatus is this server's seal state.
type UnsealStatus struct {
	Sealed    bool   `json:"sealed"`
	Threshold int    `json:"threshold" doc:"Shares that unseal the server; 0 when the root key was kept whole"`
	Provided  int    `json:"provided" doc:"Shares entered so far on this server"`
	Admin     string `json:"admin,omitempty" doc:"The instance administrator signed in to the unseal page, empty when nobody is"`
}

// UnsealCookie carries the unseal page's sign-in.
type UnsealCookie struct {
	Token string `cookie:"envark_unseal"`
}

// UnsealOutput answers the unseal operations.
type UnsealOutput struct{ Body UnsealStatus }

func (s *Service) status(ctx context.Context, admin string) (*UnsealOutput, error) {
	out := &UnsealOutput{}
	out.Body.Sealed = s.Keys.Sealed()
	if !out.Body.Sealed {
		return out, nil
	}
	out.Body.Admin = admin
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if inst.UnsealThreshold != nil {
		out.Body.Threshold = int(*inst.UnsealThreshold)
	}
	s.unseal.mu.Lock()
	// Shares entered so far tell how many their set needs, which may differ
	// from the shares handed out last.
	if taken := s.unseal.taken(time.Now()); len(taken) > 0 {
		out.Body.Provided, out.Body.Threshold = len(taken), taken[0].Threshold
	}
	s.unseal.mu.Unlock()
	return out, nil
}

func (s *Service) unsealStatus(ctx context.Context, in *UnsealCookie) (*UnsealOutput, error) {
	admin := ""
	if s.Keys.Sealed() {
		us, err := s.unsealAdmin(ctx, in.Token)
		if err != nil {
			return nil, err
		}
		if us != nil {
			admin = us.Username
		}
	}
	return s.status(ctx, admin)
}

// UnsealInput carries the root key or a share.
type UnsealInput struct {
	UnsealCookie
	Body struct {
		Key   string `json:"key,omitempty" maxLength:"200" doc:"The whole root key, in Base64 as ENVARK_MASTER_KEY takes it"`
		Share string `json:"share,omitempty" maxLength:"200" doc:"One share, as handed out"`
	}
}

func (s *Service) unsealEnter(ctx context.Context, in *UnsealInput) (*UnsealOutput, error) {
	key, share := strings.TrimSpace(in.Body.Key), strings.TrimSpace(in.Body.Share)
	if (key == "") == (share == "") {
		return nil, apierr.Invalid(apierr.Field("body.key", CodeKeyOrShare, "give the root key or one share"))
	}
	if !s.Keys.Sealed() {
		return nil, apierr.Conflict(CodeNotSealed, "the server is not sealed")
	}
	us, err := s.requireUnsealAdmin(ctx, in.Token)
	if err != nil {
		return nil, err
	}
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if key != "" {
		root, err := crypto.ParseKey(key)
		if err != nil {
			s.refused(ctx, "key", us.Username)
			return nil, apierr.Invalid(apierr.Field("body.key", CodeInvalidRootKey, "not a root key"))
		}
		return s.open(ctx, inst, root, "key", "body.key", us.Username)
	}
	// Shares handed out before a custody switch still unseal: each share
	// carries its set and how many of the set rebuild the key.
	part, err := seal.ParseShare(share)
	if err != nil {
		s.refused(ctx, "shares", us.Username)
		return nil, apierr.Invalid(apierr.Field("body.share", CodeInvalidShare, "not a share"))
	}
	u := &s.unseal
	u.mu.Lock()
	complete, err := u.add(part, time.Now())
	if err != nil || complete == nil {
		u.mu.Unlock()
		if err != nil {
			part.Clear()
		}
		switch {
		case errors.Is(err, seal.ErrShareSetMismatch):
			return nil, apierr.Invalid(apierr.Field("body.share", CodeShareOtherSet, "this share was handed out with another set than the shares entered so far"))
		case err != nil:
			return nil, apierr.Invalid(apierr.Field("body.share", CodeShareDuplicate, "this share was entered already"))
		}
		return s.status(ctx, us.Username)
	}
	root, err := seal.Combine(complete)
	u.reset()
	u.mu.Unlock()
	if err != nil {
		s.refused(ctx, "shares", us.Username)
		return nil, apierr.Invalid(apierr.Field("body.share", CodeWrongRootKey, "the shares do not rebuild this instance's root key"))
	}
	return s.open(ctx, inst, root, "shares", "body.share", us.Username)
}

// open unseals the server with root, once the instance accepts it.
func (s *Service) open(ctx context.Context, inst gen.Instance, root crypto.Key, method, field, admin string) (*UnsealOutput, error) {
	if !seal.VerifyCheckValue(root, inst.RootKeyCheck) {
		s.refused(ctx, method, admin)
		return nil, apierr.Invalid(apierr.Field(field, CodeWrongRootKey, "not this instance's root key"))
	}
	s.Keys.Unseal(root)
	s.Log.Info("unsealed", "method", method)
	s.recordUnseal(ctx, audit.Event{
		Action: audit.ActionInstanceUnseal, ResourceType: "instance", Resource: inst.Fingerprint, Detail: map[string]any{"method": method},
		ActorName: admin,
	})
	return s.status(ctx, admin)
}

// refused records a root key or a set of shares that did not unseal.
// method is key, shares or login; admin is the instance administrator
// signed in to the unseal page, or the username tried at login.
func (s *Service) refused(ctx context.Context, method, admin string) {
	s.recordUnseal(ctx, audit.Event{
		Action: audit.ActionInstanceUnseal, ResourceType: "instance", Resource: "unseal",
		Detail: map[string]any{"method": method}, Result: audit.ResultFailure, ActorName: admin,
	})
}

func (s *Service) unsealReset(ctx context.Context, in *UnsealCookie) (*UnsealOutput, error) {
	us, err := s.requireUnsealAdmin(ctx, in.Token)
	if err != nil {
		return nil, err
	}
	s.unseal.mu.Lock()
	s.unseal.reset()
	s.unseal.mu.Unlock()
	return s.status(ctx, us.Username)
}

// RootKey tells how the root key is kept; never the key.
type RootKey struct {
	Custody     string `json:"custody" enum:"auto,manual"`
	Source      string `json:"source" enum:"env,file,none" doc:"Where this server read the root key at start: ENVARK_MASTER_KEY, ENVARK_MASTER_KEY_FILE, or none with manual unseal"`
	Fingerprint string `json:"fingerprint"`
	Shares      int    `json:"shares" doc:"Shares handed out; 0 when the root key is kept whole or by automatic custody"`
	Threshold   int    `json:"threshold" doc:"Shares that unseal the server"`
	DeployStale bool   `json:"deploy_stale" doc:"The root key was rotated: the deployment still sets the old one, and the server would not start with it"`
}

// RootKeyOutput answers getRootKey.
type RootKeyOutput struct{ Body RootKey }

// requireInstanceAdmin allows instance administrators only.
func requireInstanceAdmin(ctx context.Context) (*auth.Principal, error) {
	p := auth.FromContext(ctx)
	if p == nil {
		return nil, apierr.Unauthenticated()
	}
	if !p.IsInstanceAdmin {
		return nil, apierr.Forbidden()
	}
	return p, nil
}

func (s *Service) rootKey(ctx context.Context, _ *struct{}) (*RootKeyOutput, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &RootKeyOutput{}
	out.Body = RootKey{Custody: inst.Custody, Source: s.KeySource, Fingerprint: inst.Fingerprint}
	if out.Body.Source == "" {
		out.Body.Source = "none"
	}
	if inst.UnsealShares != nil && inst.UnsealThreshold != nil {
		out.Body.Shares, out.Body.Threshold = int(*inst.UnsealShares), int(*inst.UnsealThreshold)
	}
	if root, err := s.Keys.Root(); err == nil && s.DeployedKey != nil && inst.Custody == CustodyAuto {
		out.Body.DeployStale = !s.DeployedKey.Equal(root)
	}
	return out, nil
}

// SwitchInput asks for a new way of keeping the root key.
type SwitchInput struct {
	Body struct {
		Custody   string `json:"custody" enum:"auto,manual"`
		Shares    int    `json:"shares,omitempty" doc:"With manual unseal: shares to hand out, 2 to 10; omit to keep the root key whole"`
		Threshold int    `json:"threshold,omitempty" doc:"Shares that unseal the server, 2 up to shares"`
	}
}

// SwitchOutput hands out what the new custody needs, once.
type SwitchOutput struct {
	Body struct {
		SwitchID string   `json:"switch_id" doc:"Pass to confirmCustodySwitch"`
		RootKey  string   `json:"root_key,omitempty" doc:"The whole root key, in Base64 as ENVARK_MASTER_KEY takes it"`
		Shares   []string `json:"shares,omitempty"`
	}
}

// prepared is a custody switch waiting for confirmation; it holds no key.
type prepared struct {
	Custody   string    `json:"custody"`
	Shares    int       `json:"shares,omitempty"`
	Threshold int       `json:"threshold,omitempty"`
	By        uuid.UUID `json:"by"`
}

func (s *Service) prepareSwitch(ctx context.Context, in *SwitchInput) (*SwitchOutput, error) {
	p, err := requireInstanceAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if !p.RecentlyVerified(time.Now(), auth.ReauthWindow) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeReauthRequired, "confirm your identity first")
	}
	inst, err := s.DB.GetInstance(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	b := in.Body
	if b.Custody == inst.Custody {
		return nil, apierr.Conflict(CodeCustodyUnchanged, "the root key is kept this way already")
	}
	if b.Custody == CustodyAuto && (b.Shares != 0 || b.Threshold != 0) {
		return nil, apierr.Invalid(apierr.Field("body.shares", CodeInvalidShares, "automatic custody hands out no shares"))
	}
	if b.Shares != 0 && (b.Shares < seal.MinShares || b.Shares > seal.MaxShares) {
		return nil, apierr.Invalid(apierr.Field("body.shares", CodeInvalidShares, "2 to 10 shares"))
	}
	if b.Shares != 0 && (b.Threshold < 2 || b.Threshold > b.Shares) {
		return nil, apierr.Invalid(apierr.Field("body.threshold", CodeInvalidShares, "2 up to the number of shares"))
	}
	if b.Shares == 0 && b.Threshold != 0 {
		return nil, apierr.Invalid(apierr.Field("body.threshold", CodeInvalidShares, "a threshold needs shares"))
	}
	root, err := s.Keys.Root()
	if err != nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "root key not loaded")
	}
	out := &SwitchOutput{}
	if b.Shares > 0 {
		if out.Body.Shares, err = seal.Split(root, b.Shares, b.Threshold); err != nil {
			return nil, apierr.Internal(err)
		}
	} else {
		out.Body.RootKey = root.Base64()
	}
	raw, err := json.Marshal(prepared{Custody: b.Custody, Shares: b.Shares, Threshold: b.Threshold, By: p.UserID})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	id := uuid.NewV4().String()
	if err := s.Redis.Set(ctx, switchKey(id), raw, switchTTL).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	out.Body.SwitchID = id
	return out, nil
}

// ConfirmSwitchInput names a prepared switch.
type ConfirmSwitchInput struct {
	Switch string `path:"switch"`
}

func (s *Service) confirmSwitch(ctx context.Context, in *ConfirmSwitchInput) (*RootKeyOutput, error) {
	p, err := requireInstanceAdmin(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := s.Redis.GetDel(ctx, switchKey(in.Switch)).Bytes()
	expired := apierr.Conflict(CodeSwitchExpired, "prepare the switch again")
	if err != nil {
		return nil, expired
	}
	var sw prepared
	if json.Unmarshal(raw, &sw) != nil || sw.By != p.UserID {
		return nil, expired
	}
	var shares, threshold *int16
	if sw.Shares > 0 {
		n, k := int16(sw.Shares), int16(sw.Threshold)
		shares, threshold = &n, &k
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inst, err := q.GetInstance(ctx)
		if err != nil {
			return err
		}
		if inst.Custody == sw.Custody {
			return apierr.Conflict(CodeCustodyUnchanged, "the root key is kept this way already")
		}
		if err := q.SetInstanceCustody(ctx, gen.SetInstanceCustodyParams{Custody: sw.Custody, UnsealShares: shares, UnsealThreshold: threshold}); err != nil {
			return err
		}
		detail := map[string]any{"custody": sw.Custody}
		if sw.Shares > 0 {
			detail["shares"], detail["threshold"] = sw.Shares, sw.Threshold
		}
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionInstanceCustody, ResourceType: "instance", Resource: inst.Fingerprint, Detail: detail,
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	return s.rootKey(ctx, nil)
}
