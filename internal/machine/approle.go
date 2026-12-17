package machine

import (
	"context"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

// MaxRenewalsLimit caps the renewal limit of an AppRole.
const MaxRenewalsLimit = 100000

// AppRole states.
const (
	StatusActive    = "active"
	StatusExpired   = "expired"
	StatusExhausted = "exhausted"
)

// AppRole is an AppRole without its secret.
type AppRole struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	ClientID        string     `json:"client_id"`
	IPAllowlist     []string   `json:"ip_allowlist" doc:"CIDRs requests must come from"`
	ExpiresAt       time.Time  `json:"expires_at" doc:"Logins and tokens stop working at this time"`
	MaxRenewals     int        `json:"max_renewals" doc:"Token renewals allowed before logins fail"`
	Renewals        int        `json:"renewals" doc:"Token renewals used since the Secret was generated"`
	Status          string     `json:"status" enum:"active,expired,exhausted" doc:"expired: past expires_at; exhausted: no renewals left"`
	SecretCreatedAt time.Time  `json:"secret_created_at"`
	LastAuthAt      *time.Time `json:"last_auth_at,omitempty" doc:"Last login or renewal"`
	PolicyCount     int        `json:"policy_count"`
	CreatedAt       time.Time  `json:"created_at"`
	version.Field
}

// appRoleVersion covers what updateAppRole changes.
func appRoleVersion(m gen.MachineIdentity) string {
	return version.Of(m.Name, m.IpAllowlist, deref(m.ExpiresAt), deref(m.MaxRenewals))
}

func appRoleView(m gen.MachineIdentity, policies int, now time.Time) AppRole {
	v := AppRole{
		ID: m.ID.String(), Name: m.Name, ClientID: deref(m.ClientID), IPAllowlist: m.IpAllowlist,
		ExpiresAt: deref(m.ExpiresAt), MaxRenewals: int(deref(m.MaxRenewals)), Renewals: int(m.Renewals),
		SecretCreatedAt: deref(m.SecretCreatedAt), LastAuthAt: m.LastAuthAt, PolicyCount: policies, CreatedAt: m.CreatedAt,
		Field: version.Field{Version: appRoleVersion(m)},
	}
	if v.IPAllowlist == nil {
		v.IPAllowlist = []string{}
	}
	switch {
	case !now.Before(v.ExpiresAt):
		v.Status = StatusExpired
	case exhausted(m):
		v.Status = StatusExhausted
	default:
		v.Status = StatusActive
	}
	return v
}

// AppRolePath selects an AppRole.
type AppRolePath struct {
	Org     string `path:"org" doc:"Organization slug"`
	AppRole string `path:"approle" doc:"AppRole id"`
}

// AppRoleSettings are the fields an administrator sets.
type AppRoleSettings struct {
	Name        string    `json:"name" maxLength:"63"`
	IPAllowlist []string  `json:"ip_allowlist" maxItems:"50" doc:"CIDRs or single addresses; at least one"`
	ExpiresAt   time.Time `json:"expires_at" doc:"Must be in the future"`
	MaxRenewals int       `json:"max_renewals" doc:"1 to 100000"`
}

// Defaults of a new AppRole.
const (
	defaultAppRoleMonths   = 6
	defaultAppRoleRenewals = 12
)

// NewAppRole are the fields of a new AppRole; the validity and the renewal
// limit have defaults.
type NewAppRole struct {
	Name        string     `json:"name" maxLength:"63"`
	IPAllowlist []string   `json:"ip_allowlist" maxItems:"50" doc:"CIDRs or single addresses; at least one"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty" doc:"Must be in the future; six months from now when left out"`
	MaxRenewals *int       `json:"max_renewals,omitempty" doc:"1 to 100000; 12 when left out"`
}

// settings fills in the defaults.
func (n NewAppRole) settings(now time.Time) AppRoleSettings {
	out := AppRoleSettings{Name: n.Name, IPAllowlist: n.IPAllowlist, ExpiresAt: now.AddDate(0, defaultAppRoleMonths, 0), MaxRenewals: defaultAppRoleRenewals}
	if n.ExpiresAt != nil {
		out.ExpiresAt = *n.ExpiresAt
	}
	if n.MaxRenewals != nil {
		out.MaxRenewals = *n.MaxRenewals
	}
	return out
}

// CreateAppRoleInput creates an AppRole.
type CreateAppRoleInput struct {
	Org  string `path:"org"`
	Body NewAppRole
}

// AppRoleSecretOutput returns an AppRole with its Secret, the only time the Secret is shown.
type AppRoleSecretOutput struct {
	Body struct {
		AppRole AppRole `json:"approle"`
		Secret  string  `json:"secret" doc:"Shown once; only its hash is stored"`
	}
}

// validate checks the settings and returns them normalized.
func (in *AppRoleSettings) validate(now time.Time, prefix string) (AppRoleSettings, []apierr.FieldError) {
	out := *in
	var fields []apierr.FieldError
	name, f := nameField(in.Name)
	if f != nil {
		f.Location = prefix + "name"
		fields = append(fields, *f)
	}
	out.Name = name
	list, bad := parseAllowlist(in.IPAllowlist)
	for _, i := range bad {
		fields = append(fields, apierr.Field(prefix+"ip_allowlist["+strconv.Itoa(i)+"]", "invalid_cidr", "not a CIDR or IP address"))
	}
	if len(in.IPAllowlist) == 0 {
		fields = append(fields, apierr.Field(prefix+"ip_allowlist", "ip_allowlist_empty", "at least one CIDR"))
	}
	if len(list) > MaxAllowlist {
		fields = append(fields, apierr.Field(prefix+"ip_allowlist", "ip_allowlist_too_long", "at most 50 entries"))
	}
	out.IPAllowlist = list
	if !in.ExpiresAt.After(now) {
		fields = append(fields, apierr.Field(prefix+"expires_at", "expiry_in_past", "must be in the future"))
	}
	if in.MaxRenewals < 1 || in.MaxRenewals > MaxRenewalsLimit {
		fields = append(fields, apierr.Field(prefix+"max_renewals", "invalid_max_renewals", "1 to 100000"))
	}
	return out, fields
}

func (s *Service) createAppRole(ctx context.Context, in *CreateAppRoleInput) (*AppRoleSecretOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.Edit); err != nil {
		return nil, err
	}
	now := time.Now()
	settings := in.Body.settings(now)
	b, fields := settings.validate(now, "body.")
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	id := uuid.NewV7()
	secret := newSecret()
	creator := acc.Principal.UserID
	create := func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateAppRole(ctx, gen.CreateAppRoleParams{
			ID: id, OrgID: acc.Org.ID, Name: b.Name, CreatedBy: &creator,
			ClientID: ptr(newClientID()), SecretHash: hashSecret(secret), IpAllowlist: b.IPAllowlist,
			ExpiresAt: &b.ExpiresAt, MaxRenewals: ptr(int32(b.MaxRenewals)),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionMachineCreate, ResourceType: "machine", Resource: b.Name,
			Detail: map[string]any{"kind": auth.MachineAppRole, "ip_allowlist": b.IPAllowlist, "expires_at": b.ExpiresAt, "max_renewals": b.MaxRenewals},
		})
	}
	err = s.DB.Tx(ctx, create)
	// A Client ID collision is astronomically rare; try once more with a new one.
	if db.IsUniqueViolation(err, "machine_identities_client_id_key") {
		err = s.DB.Tx(ctx, create)
	}
	if db.IsUniqueViolation(err, "machine_identities_name_key") {
		return nil, nameTaken()
	}
	if err != nil {
		return nil, fail(err)
	}
	m, err := s.DB.GetMachineIdentity(ctx, gen.GetMachineIdentityParams{OrgID: acc.Org.ID, ID: id})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &AppRoleSecretOutput{}
	out.Body.AppRole = appRoleView(m, 0, now)
	out.Body.Secret = secret
	return out, nil
}

// AppRoleDetailOutput is an AppRole with its path policies.
type AppRoleDetailOutput struct {
	Body struct {
		AppRole  AppRole         `json:"approle"`
		Policies []MachinePolicy `json:"policies"`
	}
}

func (s *Service) getAppRole(ctx context.Context, in *AppRolePath) (*AppRoleDetailOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.View); err != nil {
		return nil, err
	}
	m, err := s.load(ctx, acc.Org.ID, in.AppRole, auth.MachineAppRole)
	if err != nil {
		return nil, err
	}
	out := &AppRoleDetailOutput{}
	if out.Body.Policies, err = s.policies(ctx, acc.Org.ID, m.ID); err != nil {
		return nil, err
	}
	out.Body.AppRole = appRoleView(m, len(out.Body.Policies), time.Now())
	return out, nil
}

// UpdateAppRoleInput changes an AppRole; omitted fields keep their value.
type UpdateAppRoleInput struct {
	AppRolePath
	Body struct {
		Name        *string    `json:"name,omitempty" maxLength:"63"`
		IPAllowlist []string   `json:"ip_allowlist,omitempty" maxItems:"50"`
		ExpiresAt   *time.Time `json:"expires_at,omitempty"`
		MaxRenewals *int       `json:"max_renewals,omitempty"`
		version.Given
	}
}

// AppRoleOutput returns one AppRole.
type AppRoleOutput struct {
	Body AppRole
}

func (s *Service) updateAppRole(ctx context.Context, in *UpdateAppRoleInput) (*AppRoleOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.Edit); err != nil {
		return nil, err
	}
	m, err := s.load(ctx, acc.Org.ID, in.AppRole, auth.MachineAppRole)
	if err != nil {
		return nil, err
	}
	if err := version.Check(in.Body.Version, appRoleVersion(m)); err != nil {
		return nil, err
	}
	cur := AppRoleSettings{Name: m.Name, IPAllowlist: m.IpAllowlist, ExpiresAt: deref(m.ExpiresAt), MaxRenewals: int(deref(m.MaxRenewals))}
	next := cur
	if in.Body.Name != nil {
		next.Name = *in.Body.Name
	}
	if in.Body.IPAllowlist != nil {
		next.IPAllowlist = in.Body.IPAllowlist
	}
	if in.Body.ExpiresAt != nil {
		next.ExpiresAt = *in.Body.ExpiresAt
	}
	if in.Body.MaxRenewals != nil {
		next.MaxRenewals = *in.Body.MaxRenewals
	}
	now := time.Now()
	b, fields := next.validate(now, "body.")
	// An expiry already in the past may stay as it is while other fields change.
	if in.Body.ExpiresAt == nil {
		fields = withoutField(fields, "body.expires_at")
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	changed := []string{}
	if b.Name != cur.Name {
		changed = append(changed, "name")
	}
	if !sameStrings(b.IPAllowlist, cur.IPAllowlist) {
		changed = append(changed, "ip_allowlist")
	}
	if !b.ExpiresAt.Equal(cur.ExpiresAt) {
		changed = append(changed, "expires_at")
	}
	if b.MaxRenewals != cur.MaxRenewals {
		changed = append(changed, "max_renewals")
	}
	if len(changed) > 0 {
		err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
			if err := q.UpdateAppRole(ctx, gen.UpdateAppRoleParams{
				OrgID: acc.Org.ID, ID: m.ID, Name: b.Name, IpAllowlist: b.IPAllowlist,
				ExpiresAt: &b.ExpiresAt, MaxRenewals: ptr(int32(b.MaxRenewals)),
			}); err != nil {
				return err
			}
			detail := map[string]any{"kind": auth.MachineAppRole, "fields": changed}
			if b.Name != cur.Name {
				detail["previous_name"] = cur.Name
			}
			return audit.Record(ctx, q, audit.Event{
				OrgID: &acc.Org.ID, Action: audit.ActionMachineUpdate, ResourceType: "machine", Resource: b.Name, Detail: detail,
			})
		})
		if db.IsUniqueViolation(err, "machine_identities_name_key") {
			return nil, nameTaken()
		}
		if err != nil {
			return nil, fail(err)
		}
	}
	m, err = s.DB.GetMachineIdentity(ctx, gen.GetMachineIdentityParams{OrgID: acc.Org.ID, ID: m.ID})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	counts, err := s.policyCounts(ctx, acc.Org.ID)
	if err != nil {
		return nil, err
	}
	return &AppRoleOutput{Body: appRoleView(m, counts[m.ID], now)}, nil
}

func withoutField(fields []apierr.FieldError, location string) []apierr.FieldError {
	out := fields[:0]
	for _, f := range fields {
		if f.Location != location {
			out = append(out, f)
		}
	}
	return out
}

func (s *Service) deleteAppRole(ctx context.Context, in *AppRolePath) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.Edit); err != nil {
		return nil, err
	}
	m, err := s.load(ctx, acc.Org.ID, in.AppRole, auth.MachineAppRole)
	if err != nil {
		return nil, err
	}
	return nil, s.delete(ctx, acc, m)
}

// delete removes a machine identity with its path policies. Its access tokens
// stop working because the identity no longer resolves.
func (s *Service) delete(ctx context.Context, acc *policy.Access, m gen.MachineIdentity) error {
	counts, err := s.policyCounts(ctx, acc.Org.ID)
	if err != nil {
		return err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeletePathPoliciesForSubject(ctx, gen.DeletePathPoliciesForSubjectParams{OrgID: acc.Org.ID, SubjectType: "machine", SubjectID: m.ID}); err != nil {
			return err
		}
		if err := q.DeleteMachineIdentity(ctx, gen.DeleteMachineIdentityParams{OrgID: acc.Org.ID, ID: m.ID}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionMachineDelete, ResourceType: "machine", Resource: m.Name,
			Detail: map[string]any{"kind": m.Kind, "policies": counts[m.ID]},
		})
	})
	return fail(err)
}

func (s *Service) regenerateSecret(ctx context.Context, in *AppRolePath) (*AppRoleSecretOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.Edit); err != nil {
		return nil, err
	}
	m, err := s.load(ctx, acc.Org.ID, in.AppRole, auth.MachineAppRole)
	if err != nil {
		return nil, err
	}
	secret := newSecret()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.SetAppRoleSecret(ctx, gen.SetAppRoleSecretParams{OrgID: acc.Org.ID, ID: m.ID, SecretHash: hashSecret(secret)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionMachineSecretRegenerate, ResourceType: "machine", Resource: m.Name,
			Detail: map[string]any{"kind": auth.MachineAppRole},
		})
	})
	if err != nil {
		return nil, fail(err)
	}
	m, err = s.DB.GetMachineIdentity(ctx, gen.GetMachineIdentityParams{OrgID: acc.Org.ID, ID: m.ID})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	counts, err := s.policyCounts(ctx, acc.Org.ID)
	if err != nil {
		return nil, err
	}
	out := &AppRoleSecretOutput{}
	out.Body.AppRole = appRoleView(m, counts[m.ID], time.Now())
	out.Body.Secret = secret
	return out, nil
}
