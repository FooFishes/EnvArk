package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Bounds of the file size limit, wherever it is set.
const (
	MinFileSizeLimit = 1 << 10
	MaxFileSizeLimit = 100 << 20
)

// InstanceLimits are the limits and defaults an instance administrator sets
// for every organization. Absent fields use the built-in values.
type InstanceLimits struct {
	FileSizeDefault *int  `json:"file_size_default,omitempty"`
	FileSizeMax     *int  `json:"file_size_max,omitempty"`
	ExpiryReminders []int `json:"expiry_reminders,omitempty"`
}

// ParseInstanceLimits reads the limits from the instance settings.
func ParseInstanceLimits(settings json.RawMessage) InstanceLimits {
	var all struct {
		Limits InstanceLimits `json:"limits"`
	}
	_ = json.Unmarshal(settings, &all)
	return all.Limits
}

// LoadInstanceLimits reads the instance limits; before setup they are the built-in values.
func LoadInstanceLimits(ctx context.Context, q *gen.Queries) (InstanceLimits, error) {
	raw, err := q.GetInstanceSettings(ctx)
	if db.IsNotFound(err) {
		return InstanceLimits{}, nil
	}
	if err != nil {
		return InstanceLimits{}, err
	}
	return ParseInstanceLimits(raw), nil
}

// FileSizeMaxValue is the largest file size limit an organization may set.
func (l InstanceLimits) FileSizeMaxValue() int {
	if l.FileSizeMax != nil {
		return *l.FileSizeMax
	}
	return MaxFileSizeLimit
}

// FileSizeDefaultValue is the file size limit of organizations that set none.
func (l InstanceLimits) FileSizeDefaultValue() int {
	v := DefaultFileSizeLimit
	if l.FileSizeDefault != nil {
		v = *l.FileSizeDefault
	}
	return min(v, l.FileSizeMaxValue())
}

// ExpiryRemindersValue are the reminder points of organizations that set none.
func (l InstanceLimits) ExpiryRemindersValue() []int {
	if len(l.ExpiryReminders) > 0 {
		return l.ExpiryReminders
	}
	return DefaultExpiryReminders
}

// FileSizeLimit is the file size limit that applies to an organization.
// limited reports that the organization set more than the instance allows,
// and the instance maximum applies instead.
func (l InstanceLimits) FileSizeLimit(org OrgSettings) (limit int, limited bool) {
	if org.FileSizeLimit == nil {
		return l.FileSizeDefaultValue(), false
	}
	if mx := l.FileSizeMaxValue(); *org.FileSizeLimit > mx {
		return mx, true
	}
	return *org.FileSizeLimit, false
}

// ExpiryRemindersFor are the reminder points that apply to an organization.
func (l InstanceLimits) ExpiryRemindersFor(org OrgSettings) []int {
	if len(org.ExpiryReminders) > 0 {
		return org.ExpiryReminders
	}
	return l.ExpiryRemindersValue()
}

// normalizeReminders checks reminder days and sorts them, largest first.
func normalizeReminders(days []int, loc string) ([]int, error) {
	days = slices.Clone(days)
	for i, d := range days {
		if d < 1 || d > 365 {
			return nil, apierr.Invalid(apierr.Field(loc+"["+strconv.Itoa(i)+"]", "out_of_range", "1 to 365 days"))
		}
	}
	slices.Sort(days)
	slices.Reverse(days)
	return slices.Compact(days), nil
}

func registerInstanceLimits(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"instance"}
		return op
	}
	const p = "/instance/limits"
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "getInstanceLimits", Method: http.MethodGet, Path: p,
		Summary: "Limits and defaults for every organization",
	}), s.getInstanceLimits)
	huma.Register(api.V1, reg(huma.Operation{
		OperationID: "updateInstanceLimits", Method: http.MethodPatch, Path: p,
		Summary:     "Change the limits and defaults for every organization",
		Description: "Organizations that set a larger file size limit than file_size_max are held to file_size_max.",
	}), s.updateInstanceLimits)
}

// InstanceLimitsOutput are the instance limits with their built-in values.
type InstanceLimitsOutput struct {
	Body struct {
		FileSizeDefault IntSetting     `json:"file_size_default" doc:"File size limit, in bytes, of organizations that set none"`
		FileSizeMax     IntSetting     `json:"file_size_max" doc:"Largest file size limit, in bytes, an organization may set"`
		ExpiryReminders IntListSetting `json:"expiry_reminders" doc:"Days before certificate expiry to remind, for organizations that set none"`
		version.Field
	}
}

func instanceLimitsOutput(l InstanceLimits) *InstanceLimitsOutput {
	out := &InstanceLimitsOutput{}
	out.Body.FileSizeDefault = IntSetting{Value: l.FileSizeDefaultValue(), Default: DefaultFileSizeLimit, Editable: true}
	out.Body.FileSizeMax = IntSetting{Value: l.FileSizeMaxValue(), Default: MaxFileSizeLimit, Editable: true}
	out.Body.ExpiryReminders = IntListSetting{Value: l.ExpiryRemindersValue(), Default: DefaultExpiryReminders, Editable: true}
	out.Body.Version = version.Of(l)
	return out
}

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

func (s *Service) getInstanceLimits(ctx context.Context, _ *struct{}) (*InstanceLimitsOutput, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	l, err := LoadInstanceLimits(ctx, s.DB.Queries)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return instanceLimitsOutput(l), nil
}

// UpdateInstanceLimitsInput changes the instance limits. Names listed in reset return to the built-in values.
type UpdateInstanceLimitsInput struct {
	Body struct {
		FileSizeDefault *int     `json:"file_size_default,omitempty" minimum:"1024" maximum:"104857600"`
		FileSizeMax     *int     `json:"file_size_max,omitempty" minimum:"1024" maximum:"104857600"`
		ExpiryReminders []int    `json:"expiry_reminders,omitempty" maxItems:"10"`
		Reset           []string `json:"reset,omitempty" enum:"file_size_default,file_size_max,expiry_reminders"`
		version.Given
	}
}

func (s *Service) updateInstanceLimits(ctx context.Context, in *UpdateInstanceLimitsInput) (*InstanceLimitsOutput, error) {
	if _, err := requireInstanceAdmin(ctx); err != nil {
		return nil, err
	}
	var out *InstanceLimitsOutput
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		raw, err := q.GetInstanceSettings(ctx)
		if err != nil {
			return err
		}
		l := ParseInstanceLimits(raw)
		if err := version.Check(in.Body.Version, version.Of(l)); err != nil {
			return err
		}
		changed := []string{}
		reset := func(name string) bool { return slices.Contains(in.Body.Reset, name) }
		if in.Body.FileSizeDefault != nil || reset("file_size_default") {
			l.FileSizeDefault = in.Body.FileSizeDefault
			if reset("file_size_default") {
				l.FileSizeDefault = nil
			}
			changed = append(changed, "file_size_default")
		}
		if in.Body.FileSizeMax != nil || reset("file_size_max") {
			l.FileSizeMax = in.Body.FileSizeMax
			if reset("file_size_max") {
				l.FileSizeMax = nil
			}
			changed = append(changed, "file_size_max")
		}
		if in.Body.ExpiryReminders != nil || reset("expiry_reminders") {
			days, err := normalizeReminders(in.Body.ExpiryReminders, "body.expiry_reminders")
			if err != nil {
				return err
			}
			l.ExpiryReminders = days
			if reset("expiry_reminders") {
				l.ExpiryReminders = nil
			}
			changed = append(changed, "expiry_reminders")
		}
		// A default above the maximum would never apply.
		if l.FileSizeDefault != nil && *l.FileSizeDefault > l.FileSizeMaxValue() {
			return apierr.Invalid(apierr.Field("body.file_size_default", "above_max", "larger than the largest file size limit"))
		}
		b, err := json.Marshal(l)
		if err != nil {
			return err
		}
		if err := q.SetInstanceLimits(ctx, b); err != nil {
			return err
		}
		out = instanceLimitsOutput(l)
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionInstanceLimits, ResourceType: "instance", Resource: "limits", Detail: map[string]any{"settings": changed},
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}
