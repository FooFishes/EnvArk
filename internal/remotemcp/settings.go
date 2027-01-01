package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/version"
)

func registerSettings(api *httpapi.API, s *Service) {
	const p = "/instance/mcp"
	tags := []string{"instance"}
	huma.Register(api.V1, huma.Operation{
		OperationID: "getMCPSettings", Method: http.MethodGet, Path: p, Tags: tags, Security: httpapi.SessionAuth,
		Summary: "Whether agents may connect over MCP",
	}, s.getSettings)
	huma.Register(api.V1, huma.Operation{
		OperationID: "updateMCPSettings", Method: http.MethodPut, Path: p, Tags: tags, Security: httpapi.SessionAuth,
		Summary:     "Turn the MCP endpoint on or off",
		Description: "Turned off, every agent loses access at once; authorizations stay and work again when it is turned on.",
	}, s.updateSettings)
}

// MCPSettingsOutput is the state of the endpoint.
type MCPSettingsOutput struct {
	Body struct {
		Enabled  bool   `json:"enabled"`
		Endpoint string `json:"endpoint,omitempty" doc:"The address to add to an agent; absent without a public address"`
		Missing  string `json:"missing,omitempty" enum:"public_url_missing" doc:"What the server lacks to turn it on"`
		version.Field
	}
}

func (s *Service) settingsView(raw json.RawMessage) *MCPSettingsOutput {
	out := &MCPSettingsOutput{}
	out.Body.Enabled = instance.MCPOn(raw)
	out.Body.Version = version.Of(out.Body.Enabled)
	if s.PublicURL == "" {
		out.Body.Missing = identity.CodePublicURLMissing
		out.Body.Enabled = false
	} else {
		out.Body.Endpoint = s.endpoint()
	}
	return out
}

func requireAdmin(ctx context.Context) error {
	if p := auth.FromContext(ctx); p == nil || !p.IsInstanceAdmin {
		return apierr.Forbidden()
	}
	return nil
}

func (s *Service) getSettings(ctx context.Context, _ *struct{}) (*MCPSettingsOutput, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	raw, err := s.DB.GetInstanceSettings(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.settingsView(raw), nil
}

// UpdateMCPSettingsInput turns the endpoint on or off.
type UpdateMCPSettingsInput struct {
	Body struct {
		Enabled bool `json:"enabled"`
		version.Given
	}
}

func (s *Service) updateSettings(ctx context.Context, in *UpdateMCPSettingsInput) (*MCPSettingsOutput, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if in.Body.Enabled {
		if s.PublicURL == "" {
			return nil, apierr.Conflict(identity.CodePublicURLMissing, "set ENVARK_PUBLIC_URL first")
		}
		// It opens a way into the instance from outside; turning it off is
		// what an administrator may have to do in a hurry.
		if err := identity.RequireRecentAuth(ctx); err != nil {
			return nil, err
		}
	}
	var out *MCPSettingsOutput
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		inst, err := q.GetInstanceForUpdate(ctx)
		if err != nil {
			return err
		}
		out = s.settingsView(inst.Settings)
		if err := version.Check(in.Body.Version, out.Body.Version); err != nil {
			return err
		}
		if in.Body.Enabled == instance.MCPOn(inst.Settings) {
			return nil
		}
		b, err := json.Marshal(map[string]bool{"enabled": in.Body.Enabled})
		if err != nil {
			return err
		}
		if err := q.SetInstanceMCP(ctx, b); err != nil {
			return err
		}
		out.Body.Enabled, out.Body.Version = in.Body.Enabled, version.Of(in.Body.Enabled)
		return audit.Record(ctx, q, audit.Event{
			Action: audit.ActionInstanceMCP, ResourceType: "instance", Resource: "mcp", Detail: map[string]any{"enabled": in.Body.Enabled},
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
