package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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
	// PublicURL is the address envarkd registers with, shown in the command.
	PublicURL string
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
	s.registerTokenRoutes(api)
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

// register issues the certificate of a gateway for a DER request: it
// creates the gateway, or with replace replaces the certificate of that
// gateway. The caller has checked who may register.
func (s *Service) register(ctx context.Context, org uuid.UUID, name string, replace *uuid.UUID, csr []byte, by *uuid.UUID, byName string) (*Registered, error) {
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
	exists := replace != nil
	id := uuid.NewV7()
	if exists {
		id = *replace
	} else if _, err := s.DB.GetGateway(ctx, gen.GetGatewayParams{OrgID: org, Name: name}); err == nil {
		return nil, nameTaken()
	} else if !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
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
			// Registered with a token: recorded as the user who made it.
			ActorName: byName,
			Detail:    map[string]any{"replaced": exists},
		})
	})
	if db.IsUniqueViolation(err, "gateways_name_key") {
		return nil, nameTaken()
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

func nameTaken() error {
	return apierr.Conflict(apierr.CodeNameTaken, "a gateway of this name exists",
		apierr.Field("body.name", apierr.CodeNameTaken, "a gateway of this name exists"))
}

// Registration tokens.

// TokenTTL is how long a registration token can be used.
const TokenTTL = time.Hour

// tokenPrefix starts every registration token.
const tokenPrefix = "egw_"

// CodeInvalidToken refuses a registration token that is unknown, used or expired.
const CodeInvalidToken = "invalid_gateway_token"

func hashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// NewGatewayInput names the gateway to add.
type NewGatewayInput struct {
	Org  string `path:"org" doc:"Organization slug"`
	Body struct {
		Name string `json:"name" maxLength:"63"`
	}
}

// TokenOutput is a registration token, shown once.
type TokenOutput struct {
	Body struct {
		Name      string    `json:"name"`
		Token     string    `json:"token" doc:"One-time registration token for envarkd --gateway; shown once"`
		ExpiresAt time.Time `json:"expires_at"`
		// Server is the public URL of the Web console; empty when not set.
		Server string `json:"server" doc:"Address envarkd registers with; empty when ENVARK_PUBLIC_URL is not set"`
	}
}

// RegisterInput registers a gateway with its token.
type RegisterInput struct {
	Body struct {
		Token string `json:"token" maxLength:"128"`
		CSR   []byte `json:"csr" maxLength:"8192" doc:"DER certificate request of an ECDSA P-256 or P-384 key"`
	}
}

// RegisterOutput is what the gateway keeps.
type RegisterOutput struct {
	Body struct {
		Registered
		Org string `json:"org" doc:"Organization slug"`
	}
}

func (s *Service) registerTokenRoutes(api *httpapi.API) {
	op := func(o huma.Operation) huma.Operation {
		o.Security = httpapi.SessionAuth
		o.Tags = []string{"gateways"}
		return o
	}
	const base = "/orgs/{org}/gateways"
	huma.Register(api.V1, op(huma.Operation{OperationID: "createGateway", Method: http.MethodPost, Path: base, Summary: "Add a gateway: a one-time registration token for envarkd --gateway", DefaultStatus: http.StatusCreated}), s.create)
	huma.Register(api.V1, op(huma.Operation{OperationID: "reregisterGateway", Method: http.MethodPost, Path: base + "/{name}/token", Summary: "A one-time token that registers the gateway again, replacing its certificate", DefaultStatus: http.StatusCreated}), s.reregister)
	// The token is the credential: envarkd has no login here.
	huma.Register(api.V1, huma.Operation{
		OperationID: "registerGateway", Method: http.MethodPost, Path: "/gateways/register", Tags: []string{"gateways"},
		Summary: "Register a gateway with a one-time token and get its certificate",
	}, s.registerWithToken)
}

func (s *Service) issueToken(ctx context.Context, acc *policy.Access, name string, gatewayID *uuid.UUID) (*TokenOutput, error) {
	token := newToken()
	expires := time.Now().Add(TokenTTL)
	by := acc.Principal.UserID
	err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeleteStaleGatewayTokens(ctx); err != nil {
			return err
		}
		if err := q.CreateGatewayToken(ctx, gen.CreateGatewayTokenParams{
			ID: uuid.NewV7(), OrgID: acc.Org.ID, Name: name, GatewayID: gatewayID, TokenHash: hashToken(token),
			ExpiresAt: expires, CreatedBy: &by, CreatedByName: acc.Principal.Username,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionGatewayTokenCreate, ResourceType: "gateway", Resource: name,
			Detail: map[string]any{"replace": gatewayID != nil},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &TokenOutput{}
	out.Body.Name, out.Body.Token, out.Body.ExpiresAt, out.Body.Server = name, token, expires, s.PublicURL
	return out, nil
}

func (s *Service) editor(ctx context.Context, org string) (*policy.Access, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	if !acc.Settings.Can(SettingsItem, policy.Edit) {
		return nil, apierr.Forbidden()
	}
	if !s.Hub.Enabled() {
		return nil, apierr.Conflict(CodePortOff, "this server has no gateway port")
	}
	return acc, nil
}

func (s *Service) create(ctx context.Context, in *NewGatewayInput) (*TokenOutput, error) {
	acc, err := s.editor(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Body.Name)
	if !policy.ValidName(name) {
		return nil, apierr.Invalid(apierr.Field("body.name", CodeInvalidName, "lowercase letters, digits and hyphens"))
	}
	if _, err := s.DB.GetGateway(ctx, gen.GetGatewayParams{OrgID: acc.Org.ID, Name: name}); err == nil {
		return nil, nameTaken()
	} else if !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	return s.issueToken(ctx, acc, name, nil)
}

func (s *Service) reregister(ctx context.Context, in *GatewayInput) (*TokenOutput, error) {
	acc, err := s.editor(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	g, err := s.DB.GetGateway(ctx, gen.GetGatewayParams{OrgID: acc.Org.ID, Name: in.Name})
	if db.IsNotFound(err) {
		return nil, apierr.New(http.StatusNotFound, CodeNotFound, "gateway not found")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.issueToken(ctx, acc, g.Name, &g.ID)
}

func (s *Service) registerWithToken(ctx context.Context, in *RegisterInput) (*RegisterOutput, error) {
	if !s.Hub.Enabled() {
		return nil, apierr.Conflict(CodePortOff, "this server has no gateway port")
	}
	// A bad request does not use up the token.
	if err := checkCSR(in.Body.CSR); err != nil {
		return nil, apierr.Invalid(apierr.Field("body.csr", CodeInvalidCSR, err.Error()))
	}
	t, err := s.DB.UseGatewayToken(ctx, hashToken(strings.TrimSpace(in.Body.Token)))
	if db.IsNotFound(err) {
		return nil, apierr.New(http.StatusUnauthorized, CodeInvalidToken, "the token is unknown, used or expired")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	org, err := s.DB.GetOrgByID(ctx, t.OrgID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	reg, err := s.register(ctx, t.OrgID, t.Name, t.GatewayID, in.Body.CSR, t.CreatedBy, t.CreatedByName)
	if err != nil {
		return nil, err
	}
	out := &RegisterOutput{}
	out.Body.Registered, out.Body.Org = *reg, org.Slug
	return out, nil
}
