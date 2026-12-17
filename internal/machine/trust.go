package machine

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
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

// MaxBranches caps the branch patterns of a trust rule.
const MaxBranches = 20

// TrustRule is an OIDC federation trust rule.
type TrustRule struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Provider    string     `json:"provider" enum:"github,custom" doc:"github when the issuer is GitHub Actions"`
	Issuer      string     `json:"issuer"`
	Audience    string     `json:"audience" doc:"The token's aud claim must contain it"`
	Repository  string     `json:"repository" doc:"owner/repo the token must come from"`
	Branches    []string   `json:"branches" doc:"Branches the token may come from; a trailing * matches a prefix"`
	Environment string     `json:"environment" doc:"Deployment environment the token must name; empty means any"`
	LastAuthAt  *time.Time `json:"last_auth_at,omitempty" doc:"Last token exchange"`
	PolicyCount int        `json:"policy_count"`
	CreatedAt   time.Time  `json:"created_at"`
	version.Field
}

// trustRuleVersion covers what updateTrustRule changes.
func trustRuleVersion(m gen.MachineIdentity) string {
	r := ruleOf(m)
	return version.Of(m.Name, r.Issuer, r.Audience, r.Repository, r.Branches, r.Environment)
}

func trustRuleView(m gen.MachineIdentity, policies int) TrustRule {
	r := ruleOf(m)
	v := TrustRule{
		ID: m.ID.String(), Name: m.Name, Provider: "custom", Issuer: r.Issuer, Audience: r.Audience,
		Repository: r.Repository, Branches: r.Branches, Environment: r.Environment,
		LastAuthAt: m.LastAuthAt, PolicyCount: policies, CreatedAt: m.CreatedAt,
		Field: version.Field{Version: trustRuleVersion(m)},
	}
	if v.Issuer == GitHubIssuer {
		v.Provider = "github"
	}
	if v.Branches == nil {
		v.Branches = []string{}
	}
	return v
}

// TrustRuleSettings are the fields an administrator sets.
type TrustRuleSettings struct {
	Name        string   `json:"name" maxLength:"63"`
	Issuer      string   `json:"issuer,omitempty" maxLength:"255" doc:"https URL of the OIDC issuer; GitHub Actions (https://token.actions.githubusercontent.com) when left out"`
	Audience    string   `json:"audience" maxLength:"255" doc:"Audience the pipeline requests its token for, e.g. envark"`
	Repository  string   `json:"repository" maxLength:"255" doc:"owner/repo"`
	Branches    []string `json:"branches" maxItems:"20" doc:"At least one; a trailing * matches every branch with that prefix"`
	Environment string   `json:"environment,omitempty" maxLength:"255" doc:"Empty: the environment is not checked"`
}

// conditionsChanged reports whether tokens issued under a should stop
// working under b.
func (a TrustRuleSettings) conditionsChanged(b TrustRuleSettings) bool {
	return a.Issuer != b.Issuer || a.Audience != b.Audience || !strings.EqualFold(a.Repository, b.Repository) ||
		!sameStrings(a.Branches, b.Branches) || !strings.EqualFold(a.Environment, b.Environment)
}

func (in *TrustRuleSettings) validate(prefix string) (TrustRuleSettings, []apierr.FieldError) {
	out := TrustRuleSettings{
		Audience: strings.TrimSpace(in.Audience), Repository: strings.TrimSpace(in.Repository),
		Environment: strings.TrimSpace(in.Environment), Branches: []string{},
	}
	var fields []apierr.FieldError
	name, f := nameField(in.Name)
	if f != nil {
		f.Location = prefix + "name"
		fields = append(fields, *f)
	}
	out.Name = name
	if iss, ok := normalizeIssuer(in.Issuer); ok {
		out.Issuer = iss
	} else {
		fields = append(fields, apierr.Field(prefix+"issuer", "invalid_issuer", "an https URL"))
	}
	if out.Audience == "" || strings.IndexFunc(out.Audience, unicode.IsSpace) >= 0 {
		fields = append(fields, apierr.Field(prefix+"audience", "invalid_audience", "one word without spaces"))
	}
	if !validRepository(out.Repository) {
		fields = append(fields, apierr.Field(prefix+"repository", "invalid_repository", "owner/repo"))
	}
	seen := map[string]bool{}
	for i, b := range in.Branches {
		b = strings.TrimSpace(b)
		if !validBranchPattern(b) {
			fields = append(fields, apierr.Field(prefix+"branches["+strconv.Itoa(i)+"]", "invalid_branch", "a branch name, optionally ending in *"))
			continue
		}
		if !seen[b] {
			seen[b] = true
			out.Branches = append(out.Branches, b)
		}
	}
	if len(in.Branches) == 0 {
		fields = append(fields, apierr.Field(prefix+"branches", "branches_empty", "at least one branch"))
	}
	if len(out.Branches) > MaxBranches {
		fields = append(fields, apierr.Field(prefix+"branches", "invalid_branch", "at most 20 branches"))
	}
	if strings.IndexFunc(out.Environment, unicode.IsControl) >= 0 {
		fields = append(fields, apierr.Field(prefix+"environment", "invalid_environment", "no control characters"))
	}
	return out, fields
}

// CreateTrustRuleInput adds a trust rule.
type CreateTrustRuleInput struct {
	Org  string `path:"org"`
	Body TrustRuleSettings
}

// TrustRuleOutput returns one trust rule.
type TrustRuleOutput struct {
	Body TrustRule
}

func (s *Service) createTrustRule(ctx context.Context, in *CreateTrustRuleInput) (*TrustRuleOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.Edit); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Body.Issuer) == "" {
		in.Body.Issuer = GitHubIssuer
	}
	b, fields := in.Body.validate("body.")
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	id := uuid.NewV7()
	creator := acc.Principal.UserID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateTrustRule(ctx, gen.CreateTrustRuleParams{
			ID: id, OrgID: acc.Org.ID, Name: b.Name, CreatedBy: &creator,
			Issuer: &b.Issuer, Audience: &b.Audience, Repository: &b.Repository, Branches: b.Branches, Environment: b.Environment,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionMachineCreate, ResourceType: "machine", Resource: b.Name,
			Detail: ruleDetail(b),
		})
	})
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
	return &TrustRuleOutput{Body: trustRuleView(m, 0)}, nil
}

func ruleDetail(b TrustRuleSettings) map[string]any {
	return map[string]any{
		"kind": auth.MachineOIDC, "issuer": b.Issuer, "audience": b.Audience, "repository": b.Repository,
		"branches": b.Branches, "environment": b.Environment,
	}
}

// TrustRulePath selects a trust rule.
type TrustRulePath struct {
	Org  string `path:"org" doc:"Organization slug"`
	Rule string `path:"rule" doc:"Trust rule id"`
}

// TrustRuleDetailOutput is a trust rule with its path policies.
type TrustRuleDetailOutput struct {
	Body struct {
		TrustRule TrustRule       `json:"trust_rule"`
		Policies  []MachinePolicy `json:"policies"`
	}
}

func (s *Service) getTrustRule(ctx context.Context, in *TrustRulePath) (*TrustRuleDetailOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.View); err != nil {
		return nil, err
	}
	m, err := s.load(ctx, acc.Org.ID, in.Rule, auth.MachineOIDC)
	if err != nil {
		return nil, err
	}
	out := &TrustRuleDetailOutput{}
	if out.Body.Policies, err = s.policies(ctx, acc.Org.ID, m.ID); err != nil {
		return nil, err
	}
	out.Body.TrustRule = trustRuleView(m, len(out.Body.Policies))
	return out, nil
}

// UpdateTrustRuleInput changes a trust rule; omitted fields keep their value.
type UpdateTrustRuleInput struct {
	TrustRulePath
	Body struct {
		Name        *string  `json:"name,omitempty" maxLength:"63"`
		Issuer      *string  `json:"issuer,omitempty" maxLength:"255"`
		Audience    *string  `json:"audience,omitempty" maxLength:"255"`
		Repository  *string  `json:"repository,omitempty" maxLength:"255"`
		Branches    []string `json:"branches,omitempty" maxItems:"20"`
		Environment *string  `json:"environment,omitempty" maxLength:"255" doc:"Empty string removes the condition"`
		version.Given
	}
}

func (s *Service) updateTrustRule(ctx context.Context, in *UpdateTrustRuleInput) (*TrustRuleOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.Edit); err != nil {
		return nil, err
	}
	m, err := s.load(ctx, acc.Org.ID, in.Rule, auth.MachineOIDC)
	if err != nil {
		return nil, err
	}
	if err := version.Check(in.Body.Version, trustRuleVersion(m)); err != nil {
		return nil, err
	}
	r := ruleOf(m)
	cur := TrustRuleSettings{Name: m.Name, Issuer: r.Issuer, Audience: r.Audience, Repository: r.Repository, Branches: r.Branches, Environment: r.Environment}
	next := cur
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&next.Name, in.Body.Name)
	set(&next.Issuer, in.Body.Issuer)
	set(&next.Audience, in.Body.Audience)
	set(&next.Repository, in.Body.Repository)
	set(&next.Environment, in.Body.Environment)
	if in.Body.Branches != nil {
		next.Branches = in.Body.Branches
	}
	b, fields := next.validate("body.")
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	bump := cur.conditionsChanged(b)
	if bump || b.Name != cur.Name || b.Repository != cur.Repository || b.Environment != cur.Environment {
		err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
			if err := q.UpdateTrustRule(ctx, gen.UpdateTrustRuleParams{
				OrgID: acc.Org.ID, ID: m.ID, Name: b.Name, Issuer: &b.Issuer, Audience: &b.Audience,
				Repository: &b.Repository, Branches: b.Branches, Environment: b.Environment, ConditionsChanged: bump,
			}); err != nil {
				return err
			}
			detail := ruleDetail(b)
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
	return &TrustRuleOutput{Body: trustRuleView(m, counts[m.ID])}, nil
}

func (s *Service) deleteTrustRule(ctx context.Context, in *TrustRulePath) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("members.machine", policy.Edit); err != nil {
		return nil, err
	}
	m, err := s.load(ctx, acc.Org.ID, in.Rule, auth.MachineOIDC)
	if err != nil {
		return nil, err
	}
	return nil, s.delete(ctx, acc, m)
}
