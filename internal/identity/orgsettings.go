package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Organization setting defaults.
const DefaultFileSizeLimit = 1 << 20

// DefaultExpiryReminders are days before certificate expiry.
var DefaultExpiryReminders = []int{30, 14, 7, 1}

// OrgSettings is the stored form of organization settings. Absent fields use defaults.
type OrgSettings struct {
	FileSizeLimit   *int  `json:"file_size_limit,omitempty"`
	ExpiryReminders []int `json:"expiry_reminders,omitempty"`
	// ExpiryWebhooks receive certificate expiry reminders.
	ExpiryWebhooks []StoredWebhook `json:"expiry_webhooks,omitempty"`
}

// ParseOrgSettings reads the stored settings.
func ParseOrgSettings(raw json.RawMessage) OrgSettings {
	var st OrgSettings
	_ = json.Unmarshal(raw, &st)
	return st
}

func registerOrgSettings(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "getOrgSettings", Method: http.MethodGet, Path: "/orgs/{org}/settings",
		Summary: "Organization limits and defaults", Tags: []string{"orgs"}, Security: httpapi.SessionAuth,
	}, s.getOrgSettings)
	huma.Register(api.V1, huma.Operation{
		OperationID: "updateOrgSettings", Method: http.MethodPatch, Path: "/orgs/{org}/settings",
		Summary: "Change organization limits and defaults", Tags: []string{"orgs"}, Security: httpapi.SessionAuth,
	}, s.updateOrgSettings)
	registerWebhookTest(api, s)
}

// IntSetting is a numeric setting with its default.
type IntSetting struct {
	Value    int  `json:"value"`
	Default  int  `json:"default"`
	Editable bool `json:"editable"`
	// Max and Limited are set for organization settings the instance caps.
	Max     int  `json:"max,omitempty" doc:"Largest value the instance allows"`
	Limited bool `json:"limited,omitempty" doc:"The organization set more than the instance allows, and the instance maximum applies"`
}

// IntListSetting is a list setting with its default.
type IntListSetting struct {
	Value    []int `json:"value"`
	Default  []int `json:"default"`
	Editable bool  `json:"editable"`
}

// OrgSettingsOutput lists the settings the caller can view; others are null.
type OrgSettingsOutput struct {
	Body struct {
		FileSizeLimit   *IntSetting         `json:"file_size_limit,omitempty" doc:"Largest file value in bytes (secrets group)"`
		ExpiryReminders *IntListSetting     `json:"expiry_reminders,omitempty" doc:"Days before certificate expiry to send reminders (certificates group)"`
		ExpiryWebhooks  *WebhookListSetting `json:"expiry_webhooks,omitempty" doc:"Webhooks that receive certificate expiry reminders (certificates group, same item as expiry_reminders)"`
		version.Field
	}
}

// settingsOutput shows the organization settings; defaults and the file size
// maximum come from the instance limits.
func (s *Service) settingsOutput(acc *policy.Access, l InstanceLimits) *OrgSettingsOutput {
	st := ParseOrgSettings(acc.Org.Settings)
	out := &OrgSettingsOutput{}
	out.Body.Version = version.Of(st)
	if acc.Settings.Can("secrets.file_size_limit", policy.View) {
		v, limited := l.FileSizeLimit(st)
		out.Body.FileSizeLimit = &IntSetting{
			Value: v, Default: l.FileSizeDefaultValue(), Editable: acc.Settings.Can("secrets.file_size_limit", policy.Edit),
			Max: l.FileSizeMaxValue(), Limited: limited,
		}
	}
	if acc.Settings.Can("certificates.expiry_reminders", policy.View) {
		out.Body.ExpiryReminders = &IntListSetting{
			Value: l.ExpiryRemindersFor(st), Default: l.ExpiryRemindersValue(), Editable: acc.Settings.Can("certificates.expiry_reminders", policy.Edit),
		}
		out.Body.ExpiryWebhooks = webhookSetting(st, acc.Settings.Can("certificates.expiry_reminders", policy.Edit))
	}
	return out
}

func (s *Service) getOrgSettings(ctx context.Context, in *OrgPath) (*OrgSettingsOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	l, err := LoadInstanceLimits(ctx, s.DB.Queries)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.settingsOutput(acc, l), nil
}

// UpdateOrgSettingsInput changes settings. Names listed in reset return to their defaults.
type UpdateOrgSettingsInput struct {
	OrgPath
	Body struct {
		FileSizeLimit   *int           `json:"file_size_limit,omitempty" minimum:"1024" maximum:"104857600"`
		ExpiryReminders []int          `json:"expiry_reminders,omitempty" maxItems:"10"`
		ExpiryWebhooks  []WebhookInput `json:"expiry_webhooks,omitempty" doc:"Replaces every webhook; send an empty list to remove all. More than 10 fail with too_many."`
		Reset           []string       `json:"reset,omitempty" enum:"file_size_limit,expiry_reminders,expiry_webhooks"`
		version.Given
	}
}

func (s *Service) updateOrgSettings(ctx context.Context, in *UpdateOrgSettingsInput) (*OrgSettingsOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	st := ParseOrgSettings(acc.Org.Settings)
	if err := version.Check(in.Body.Version, version.Of(st)); err != nil {
		return nil, err
	}
	l, err := LoadInstanceLimits(ctx, s.DB.Queries)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	changed := []string{}
	if in.Body.FileSizeLimit != nil || slices.Contains(in.Body.Reset, "file_size_limit") {
		if err := acc.Require("secrets.file_size_limit", policy.Edit); err != nil {
			return nil, err
		}
		if in.Body.FileSizeLimit != nil && *in.Body.FileSizeLimit > l.FileSizeMaxValue() {
			return nil, apierr.Invalid(apierr.Field("body.file_size_limit", "above_instance_max", "larger than the instance allows"))
		}
		st.FileSizeLimit = in.Body.FileSizeLimit
		if slices.Contains(in.Body.Reset, "file_size_limit") {
			st.FileSizeLimit = nil
		}
		changed = append(changed, "file_size_limit")
	}
	if in.Body.ExpiryReminders != nil || slices.Contains(in.Body.Reset, "expiry_reminders") {
		if err := acc.Require("certificates.expiry_reminders", policy.Edit); err != nil {
			return nil, err
		}
		days, err := normalizeReminders(in.Body.ExpiryReminders, "body.expiry_reminders")
		if err != nil {
			return nil, err
		}
		st.ExpiryReminders = days
		if slices.Contains(in.Body.Reset, "expiry_reminders") {
			st.ExpiryReminders = nil
		}
		changed = append(changed, "expiry_reminders")
	}
	if in.Body.ExpiryWebhooks != nil || slices.Contains(in.Body.Reset, "expiry_webhooks") {
		if err := acc.Require("certificates.expiry_reminders", policy.Edit); err != nil {
			return nil, err
		}
		hooks, err := s.applyWebhooks(acc.Org, st.ExpiryWebhooks, in.Body.ExpiryWebhooks)
		if err != nil {
			return nil, err
		}
		st.ExpiryWebhooks = hooks
		if slices.Contains(in.Body.Reset, "expiry_webhooks") {
			st.ExpiryWebhooks = nil
		}
		changed = append(changed, "expiry_webhooks")
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.UpdateOrgSettings(ctx, gen.UpdateOrgSettingsParams{ID: acc.Org.ID, Settings: raw}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionSettingsUpdate, ResourceType: "org", Resource: acc.Org.Name, Detail: map[string]any{"settings": changed}})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	acc.Org.Settings = raw
	return s.settingsOutput(acc, l), nil
}
