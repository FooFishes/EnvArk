package gateway

import (
	"context"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// SettingsItem is 同步与轮换 › 内网网关: view shows where gateways run, edit
// registers and deletes them.
const SettingsItem = "sync.gateways"

// Error codes.
const (
	CodeInvalidName = "invalid_gateway_name"
	CodeInvalidCSR  = "invalid_csr"
	CodeInUse       = "gateway_in_use"
	CodeNotFound    = "gateway_not_found"
	CodePortOff     = "gateway_port_off"
)

// Service serves the gateway endpoints.
type Service struct {
	DB     *db.DB
	Access *policy.Loader
	Hub    *Hub
}

// Gateway is one registered gateway.
type Gateway struct {
	Name   string `json:"name"`
	Online bool   `json:"online"`
	// ConnectedAt is when the current connection started, or when the last
	// one did while offline.
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	// Where it runs; for callers who view 内网网关.
	Address   string     `json:"address,omitempty" doc:"Address the gateway last connected from"`
	Hostname  string     `json:"hostname,omitempty"`
	Version   string     `json:"version,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"When the gateway's certificate expires; renewed while connected"`
	Databases int        `json:"databases" doc:"Database connections reached through the gateway"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	Can       GatewayCan `json:"can"`
}

// GatewayCan is what the caller may do with a gateway.
type GatewayCan struct {
	Delete bool `json:"delete"`
}

// GatewaysOutput lists the gateways of an organization.
type GatewaysOutput struct {
	Body struct {
		// Enabled is false when this server has no gateway port.
		Enabled  bool      `json:"enabled"`
		Gateways []Gateway `json:"gateways"`
	}
}

// OrgInput names an organization.
type OrgInput struct {
	Org string `path:"org" doc:"Organization slug"`
}

// GatewayInput names one gateway.
type GatewayInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Name string `path:"name"`
}

// Register adds the operations to api.
func (s *Service) Register(api *httpapi.API) {
	op := func(o huma.Operation) huma.Operation {
		o.Security = httpapi.SessionAuth
		o.Tags = []string{"gateways"}
		return o
	}
	const base = "/orgs/{org}/gateways"
	huma.Register(api.V1, op(huma.Operation{OperationID: "listGateways", Method: http.MethodGet, Path: base, Summary: "List the gateways of the organization"}), s.list)
	huma.Register(api.V1, op(huma.Operation{OperationID: "deleteGateway", Method: http.MethodDelete, Path: base + "/{name}", Summary: "Delete a gateway: its certificate stops working and it disconnects", DefaultStatus: http.StatusNoContent}), s.delete)
}

func (s *Service) list(ctx context.Context, in *OrgInput) (*GatewaysOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListGateways(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// Everyone in the organization sees the names, to pick a gateway for a
	// database connection; where gateways run takes 内网网关.
	view := acc.Settings.Can(SettingsItem, policy.View)
	edit := acc.Settings.Can(SettingsItem, policy.Edit)
	out := &GatewaysOutput{}
	out.Body.Enabled = s.Hub.Enabled()
	out.Body.Gateways = []Gateway{}
	for _, r := range rows {
		g := Gateway{Name: r.Name, Databases: int(r.Databases), CreatedBy: r.CreatedByName, CreatedAt: r.CreatedAt}
		// Connected here, or to another replica that keeps it marked online.
		if online, since := s.Hub.Online(r.ID); online {
			g.Online, g.ConnectedAt = true, &since
		} else {
			g.Online = r.OnlineUntil != nil && r.OnlineUntil.After(time.Now())
			g.ConnectedAt = r.LastConnectedAt
		}
		if view {
			g.Address, g.Hostname, g.Version = r.LastAddress, r.Hostname, r.Version
			exp := r.NotAfter
			g.ExpiresAt = &exp
		}
		g.Can.Delete = edit
		out.Body.Gateways = append(out.Body.Gateways, g)
	}
	return out, nil
}

func (s *Service) delete(ctx context.Context, in *GatewayInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if !acc.Settings.Can(SettingsItem, policy.Edit) {
		return nil, apierr.Forbidden()
	}
	g, err := s.DB.GetGateway(ctx, gen.GetGatewayParams{OrgID: acc.Org.ID, Name: in.Name})
	if db.IsNotFound(err) {
		return nil, apierr.New(http.StatusNotFound, CodeNotFound, "gateway not found")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		n, err := q.CountGatewayDatabases(ctx, &g.ID)
		if err != nil {
			return err
		}
		if n > 0 {
			return apierr.Conflict(CodeInUse, "database connections are reached through this gateway")
		}
		if err := q.DeleteGateway(ctx, g.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionGatewayDelete, ResourceType: "gateway", Resource: g.Name,
		})
	})
	if db.IsForeignKeyViolation(err) {
		return nil, apierr.Conflict(CodeInUse, "database connections are reached through this gateway")
	}
	if err != nil {
		if p, ok := err.(*apierr.Problem); ok {
			return nil, p
		}
		return nil, apierr.Internal(err)
	}
	s.Hub.Drop(g.ID)
	return nil, nil
}

// Registered is what a gateway receives when it registers.
type Registered struct {
	Name string `json:"name"`
	// Addr is host:port of the gateway port.
	Addr string `json:"addr"`
	// CA is the DER certificate of the gateway CA, Cert the gateway's own.
	CA   []byte `json:"ca"`
	Cert []byte `json:"cert"`
}

// register issues the certificate of a gateway for a DER request, creating
// the gateway or replacing the certificate of one of the same name. The
// caller has checked who may register.
func (s *Service) register(ctx context.Context, org uuid.UUID, name string, csr []byte, by *uuid.UUID, byName string) (*Registered, error) {
	if !s.Hub.Enabled() {
		return nil, apierr.Conflict(CodePortOff, "this server has no gateway port")
	}
	name = strings.TrimSpace(name)
	if !policy.ValidName(name) {
		return nil, apierr.Invalid(apierr.Field("body.name", CodeInvalidName, "lowercase letters, digits and hyphens"))
	}
	ca, err := s.Hub.authority(ctx)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	cur, err := s.DB.GetGateway(ctx, gen.GetGatewayParams{OrgID: org, Name: name})
	exists := err == nil
	if err != nil && !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	id := uuid.NewV7()
	if exists {
		id = cur.ID
	}
	der, serial, notAfter, err := ca.signGateway(csr, id, time.Now())
	if err != nil {
		return nil, apierr.Invalid(apierr.Field("body.csr", CodeInvalidCSR, err.Error()))
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if exists {
			if err := q.ReenrollGateway(ctx, gen.ReenrollGatewayParams{ID: id, Serial: serial, NotAfter: notAfter}); err != nil {
				return err
			}
		} else if err := q.CreateGateway(ctx, gen.CreateGatewayParams{
			ID: id, OrgID: org, Name: name, Serial: serial, NotAfter: notAfter, CreatedBy: by, CreatedByName: byName,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &org, Action: audit.ActionGatewayRegister, ResourceType: "gateway", Resource: name,
			Detail: map[string]any{"replaced": exists},
		})
	})
	if db.IsUniqueViolation(err, "gateways_name_key") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "registered at the same time; try again")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// A replaced certificate ends the connections of the old one.
	if exists {
		s.Hub.Drop(id)
	}
	return &Registered{Name: name, Addr: s.Hub.PublicAddr, CA: ca.cert.Raw, Cert: der}, nil
}
