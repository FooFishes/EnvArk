package databases

import (
	"context"
	"net/http"
	"slices"
	"strconv"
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
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
	"github.com/FooFishes/EnvArk/internal/version"
)

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	reg := func(op huma.Operation) huma.Operation {
		op.Security = httpapi.SessionAuth
		op.Tags = []string{"databases"}
		return op
	}
	// Operations machine identities and the command line call too.
	use := func(op huma.Operation) huma.Operation {
		op = reg(op)
		op.Security = httpapi.SessionOrMachineAuth
		return op
	}
	const list = "/orgs/{org}/databases"
	const d = "/orgs/{org}/projects/{project}/databases"
	huma.Register(api.V1, use(huma.Operation{OperationID: "listDatabases", Method: http.MethodGet, Path: list, Summary: "List the database connections of some or all projects"}), s.list)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createDatabase", Method: http.MethodPost, Path: d, Summary: "Add a database connection to a project", DefaultStatus: http.StatusCreated}), s.create)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "testDatabase", Method: http.MethodPost, Path: d + "/test", Summary: "Log in with the administrator account and check it may manage accounts, without saving", DefaultStatus: http.StatusNoContent}), s.test)
	huma.Register(api.V1, use(huma.Operation{OperationID: "getDatabase", Method: http.MethodGet, Path: d + "/{name}", Summary: "Get a database connection"}), s.get)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateDatabase", Method: http.MethodPatch, Path: d + "/{name}", Summary: "Change a database connection", Description: "An empty password keeps the stored one. The name and kind cannot change."}), s.update)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteDatabase", Method: http.MethodDelete, Path: d + "/{name}", Summary: "Delete a database connection", Description: "Refused while rotations use it or temporary accounts are still in the database.", DefaultStatus: http.StatusNoContent}), s.delete)

	huma.Register(api.V1, reg(huma.Operation{OperationID: "listRotations", Method: http.MethodGet, Path: list + "/rotations", Summary: "List automatic rotations"}), s.listRotations)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "createRotation", Method: http.MethodPost, Path: d + "/{name}/rotations", Summary: "Turn automatic rotation on for a key", Description: "Rotates once right away; nothing is saved when that fails.", DefaultStatus: http.StatusCreated}), s.createRotation)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "updateRotation", Method: http.MethodPatch, Path: list + "/rotations/{id}", Summary: "Change the period of a rotation"}), s.updateRotation)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "deleteRotation", Method: http.MethodDelete, Path: list + "/rotations/{id}", Summary: "Turn automatic rotation off; the key keeps its last value", DefaultStatus: http.StatusNoContent}), s.deleteRotation)
	huma.Register(api.V1, reg(huma.Operation{OperationID: "runRotation", Method: http.MethodPost, Path: list + "/rotations/{id}/run", Summary: "Rotate now (立即轮换)"}), s.runRotation)

	huma.Register(api.V1, use(huma.Operation{OperationID: "listCredentials", Method: http.MethodGet, Path: list + "/credentials", Summary: "List temporary accounts not dropped yet"}), s.listCredentials)
	huma.Register(api.V1, use(huma.Operation{OperationID: "createCredential", Method: http.MethodPost, Path: d + "/{name}/credentials", Summary: "Request dynamic credentials: a temporary account", Description: "The password is returned once.", DefaultStatus: http.StatusCreated}), s.createCredential)
	huma.Register(api.V1, use(huma.Operation{OperationID: "revokeCredential", Method: http.MethodDelete, Path: list + "/credentials/{id}", Summary: "Take a temporary account back before it expires", Description: "The account is dropped right away; a failed drop is listed and tried again.", DefaultStatus: http.StatusNoContent}), s.revokeCredential)
}

// DatabaseCan is what the caller may do with a connection.
type DatabaseCan struct {
	Manage  bool `json:"manage" doc:"Change and delete the connection, turn rotation on and off"`
	Request bool `json:"request" doc:"Request dynamic credentials"`
}

// Database is a database connection. The administrator password is never returned.
type Database struct {
	Project  string `json:"project"`
	Name     string `json:"name"`
	Kind     string `json:"kind" enum:"postgres,redis"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database" doc:"PostgreSQL database the administrator logs in to; empty for Redis"`
	// Username is empty for callers who may only request credentials.
	Username        string      `json:"username" doc:"Administrator account; empty when the caller may only request credentials"`
	TLS             string      `json:"tls" enum:"disable,require,verify-full"`
	Gateway         string      `json:"gateway" doc:"Gateway the database is reached through; empty dials directly"`
	GrantRoles      []string    `json:"grant_roles" doc:"PostgreSQL roles temporary accounts join"`
	GrantACL        string      `json:"grant_acl" doc:"Redis ACL rules of temporary accounts"`
	Dynamic         bool        `json:"dynamic" doc:"Temporary account permissions are set, so credentials can be requested"`
	Rotations       int         `json:"rotations"`
	LiveCredentials int         `json:"live_credentials" doc:"Temporary accounts still in the database"`
	CreatedBy       string      `json:"created_by"`
	CreatedAt       time.Time   `json:"created_at"`
	Can             DatabaseCan `json:"can"`
	version.Field
}

// databaseVersion covers what update changes and shows; the password is
// never shown, and an empty one keeps what is stored.
func databaseVersion(host string, port int32, database, username, tls string, roles []string, acl string, gateway *uuid.UUID) string {
	return version.Of(host, port, database, username, tls, roles, acl, gateway)
}

// DatabaseSettings are the settings of a connection as the form sends them.
type DatabaseSettings struct {
	Host       string   `json:"host" maxLength:"253"`
	Port       int      `json:"port,omitempty" minimum:"0" maximum:"65535" doc:"0 means the default port of the kind"`
	Database   string   `json:"database,omitempty" maxLength:"63" doc:"PostgreSQL only, required there"`
	Username   string   `json:"username,omitempty" maxLength:"128" doc:"Required for PostgreSQL; empty for Redis with requirepass only"`
	Password   string   `json:"password,omitempty" maxLength:"1024" doc:"Write-only; empty keeps the stored password when changing"`
	TLS        string   `json:"tls,omitempty" enum:"disable,require,verify-full" doc:"Default disable"`
	GrantRoles []string `json:"grant_roles,omitempty" maxItems:"20" doc:"PostgreSQL only"`
	GrantACL   string   `json:"grant_acl,omitempty" maxLength:"2000" doc:"Redis only"`
	Gateway    string   `json:"gateway,omitempty" maxLength:"63" doc:"Name of the gateway to reach the database through; empty dials directly"`
}

// ListDatabasesInput selects projects; none lists every project.
type ListDatabasesInput struct {
	Org      string   `path:"org" doc:"Organization slug"`
	Projects []string `query:"project" doc:"Only these projects"`
}

// DatabasesOutput lists connections.
type DatabasesOutput struct {
	Body struct {
		Databases []Database `json:"databases"`
	}
}

// DatabaseInput names one connection.
type DatabaseInput struct {
	Org     string `path:"org" doc:"Organization slug"`
	Project string `path:"project"`
	Name    string `path:"name"`
}

// DatabaseOutput is one connection.
type DatabaseOutput struct {
	Body Database
}

// CreateDatabaseInput adds a connection.
type CreateDatabaseInput struct {
	Org     string `path:"org" doc:"Organization slug"`
	Project string `path:"project"`
	Body    struct {
		Name string `json:"name" maxLength:"63"`
		Kind string `json:"kind" enum:"postgres,redis"`
		DatabaseSettings
	}
}

// TestDatabaseInput checks settings before they are saved. With name, an
// empty password means the stored one.
type TestDatabaseInput struct {
	Org     string `path:"org" doc:"Organization slug"`
	Project string `path:"project"`
	Body    struct {
		Name string `json:"name,omitempty" doc:"Connection being changed"`
		Kind string `json:"kind" enum:"postgres,redis"`
		DatabaseSettings
	}
}

// UpdateDatabaseInput changes a connection.
type UpdateDatabaseInput struct {
	DatabaseInput
	Body struct {
		DatabaseSettings
		version.Given
	}
}

func (s *Service) describe(acc *policy.Access, project, gateway string, d gen.Database, rotations, live int) Database {
	out := Database{
		Project: project, Name: d.Name, Kind: d.Kind, Host: d.Host, Port: int(d.Port), Database: d.DatabaseName,
		TLS: d.Tls, Gateway: gateway, GrantRoles: d.GrantRoles, GrantACL: d.GrantAcl, Dynamic: hasGrant(d),
		Rotations: rotations, LiveCredentials: live, CreatedBy: d.CreatedByName, CreatedAt: d.CreatedAt,
		Can: DatabaseCan{Manage: canManage(acc, d.ProjectID, d.Name), Request: canRequest(acc, d.ProjectID, d.Name)},
	}
	if seeAdmin(acc, d.ProjectID, d.Name) {
		out.Username = d.Username
	}
	if out.GrantRoles == nil {
		out.GrantRoles = []string{}
	}
	out.Version = databaseVersion(d.Host, d.Port, d.DatabaseName, d.Username, d.Tls, d.GrantRoles, d.GrantAcl, d.GatewayID)
	return out
}

func (s *Service) list(ctx context.Context, in *ListDatabasesInput) (*DatabasesOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListDatabases(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &DatabasesOutput{}
	out.Body.Databases = []Database{}
	for _, r := range rows {
		if len(in.Projects) > 0 && !slices.Contains(in.Projects, r.ProjectName) {
			continue
		}
		if !canView(acc, r.ProjectID, r.Name) && !canRequest(acc, r.ProjectID, r.Name) {
			continue
		}
		d := gen.Database{
			ID: r.ID, OrgID: r.OrgID, ProjectID: r.ProjectID, Name: r.Name, Kind: r.Kind, Host: r.Host, Port: r.Port,
			DatabaseName: r.DatabaseName, Username: r.Username, Tls: r.Tls, GrantRoles: r.GrantRoles, GrantAcl: r.GrantAcl,
			CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		}
		out.Body.Databases = append(out.Body.Databases, s.describe(acc, r.ProjectName, r.GatewayName, d, int(r.Rotations), int(r.LiveCredentials)))
	}
	return out, nil
}

func (s *Service) get(ctx context.Context, in *DatabaseInput) (*DatabaseOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, d, err := s.load(ctx, acc, in.Project, in.Name)
	if err != nil {
		return nil, err
	}
	return s.output(ctx, acc, p.Name, dbRow(d))
}

func (s *Service) output(ctx context.Context, acc *policy.Access, project string, d gen.Database) (*DatabaseOutput, error) {
	deps, err := s.DB.ListDatabaseDependents(ctx, d.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var rot, live int
	for _, x := range deps {
		if x.Kind == "rotation" {
			rot++
		} else {
			live++
		}
	}
	gateway := ""
	if d.GatewayID != nil {
		g, err := s.DB.GetGatewayByID(ctx, *d.GatewayID)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		gateway = g.Name
	}
	return &DatabaseOutput{Body: s.describe(acc, project, gateway, d, rot, live)}, nil
}

// settings validates the settings of a kind and returns them normalized,
// without the password.
func settings(kind string, st DatabaseSettings) (gen.Database, []apierr.FieldError) {
	var fields []apierr.FieldError
	bad := func(field, code, msg string) { fields = append(fields, apierr.Field("body."+field, code, msg)) }
	d := gen.Database{Kind: kind, Host: strings.TrimSpace(st.Host), Port: int32(st.Port), Tls: st.TLS}
	if kind != dbcred.Postgres && kind != dbcred.Redis {
		bad("kind", CodeInvalidSetting, "postgres or redis")
		return d, fields
	}
	switch {
	case d.Host == "":
		bad("host", CodeRequired, "host is required")
	case strings.ContainsAny(d.Host, " /\t") || strings.Contains(d.Host, "://"):
		bad("host", CodeInvalidSetting, "a host name or IP address")
	}
	if d.Port == 0 {
		d.Port = int32(dbcred.DefaultPort(kind))
	}
	if d.Tls == "" {
		d.Tls = dbcred.TLSDisable
	}
	d.Username = strings.TrimSpace(st.Username)
	if kind == dbcred.Postgres {
		d.DatabaseName = strings.TrimSpace(st.Database)
		if d.DatabaseName == "" {
			bad("database", CodeRequired, "database is required")
		}
		if d.Username == "" {
			bad("username", CodeRequired, "username is required")
		}
		if strings.TrimSpace(st.GrantACL) != "" {
			bad("grant_acl", CodeInvalidSetting, "ACL rules are for Redis")
		}
		d.GrantRoles = []string{}
		for i, r := range st.GrantRoles {
			r = strings.TrimSpace(r)
			switch {
			case r == "":
				bad("grant_roles["+strconv.Itoa(i)+"]", CodeRequired, "role name is empty")
			case len(r) > 63:
				bad("grant_roles["+strconv.Itoa(i)+"]", CodeInvalidSetting, "at most 63 characters")
			case !slices.Contains(d.GrantRoles, r):
				d.GrantRoles = append(d.GrantRoles, r)
			}
		}
	} else {
		d.GrantRoles = []string{}
		if len(st.GrantRoles) > 0 {
			bad("grant_roles", CodeInvalidSetting, "roles are for PostgreSQL")
		}
		d.GrantAcl = strings.Join(strings.Fields(st.GrantACL), " ")
		if err := dbcred.CheckACL(d.GrantAcl); err != nil {
			bad("grant_acl", CodeInvalidSetting, err.Error())
		}
	}
	return d, fields
}

func validName(name string) bool { return policy.ValidName(name) }

// gateway finds the gateway a connection names; none dials directly.
func (s *Service) gateway(ctx context.Context, org uuid.UUID, name string) (*uuid.UUID, *apierr.FieldError, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil, nil
	}
	g, err := s.DB.GetGateway(ctx, gen.GetGatewayParams{OrgID: org, Name: name})
	if db.IsNotFound(err) {
		f := apierr.Field("body.gateway", CodeGatewayNotFound, "no gateway of this name")
		return nil, &f, nil
	}
	if err != nil {
		return nil, nil, apierr.Internal(err)
	}
	return &g.ID, nil, nil
}

func (s *Service) create(ctx context.Context, in *CreateDatabaseInput) (*DatabaseOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, err := s.project(ctx, acc, in.Project)
	if err != nil {
		return nil, err
	}
	if !canCreate(acc, p.ID) {
		return nil, apierr.Forbidden()
	}
	d, fields := settings(in.Body.Kind, in.Body.DatabaseSettings)
	if gw, field, err := s.gateway(ctx, acc.Org.ID, in.Body.Gateway); err != nil {
		return nil, err
	} else if field != nil {
		fields = append(fields, *field)
	} else {
		d.GatewayID = gw
	}
	d.Name = strings.TrimSpace(in.Body.Name)
	if !validName(d.Name) {
		fields = append(fields, apierr.Field("body.name", CodeInvalidName, "lowercase letters, digits and hyphens"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	d.ID, d.OrgID, d.ProjectID = uuid.NewV7(), acc.Org.ID, p.ID
	d.Password = sealPassword(pk, d.ID, in.Body.Password)
	creator := acc.Principal.UserID
	d.CreatedBy, d.CreatedByName, d.CreatedAt = &creator, acc.Principal.Name(), s.now()
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateDatabase(ctx, gen.CreateDatabaseParams{
			ID: d.ID, OrgID: d.OrgID, ProjectID: d.ProjectID, Name: d.Name, Kind: d.Kind, Host: d.Host, Port: d.Port,
			DatabaseName: d.DatabaseName, Username: d.Username, Password: d.Password, Tls: d.Tls,
			GrantRoles: d.GrantRoles, GrantAcl: d.GrantAcl, GatewayID: d.GatewayID, CreatedBy: d.CreatedBy, CreatedByName: d.CreatedByName,
		}); err != nil {
			return err
		}
		// The creator may use the connection they added, like the creator of a project.
		if !acc.Paths.CanNamed(policy.KindDB, p.ID, d.Name, policy.ActionCreds) || !acc.Paths.CanNamed(policy.KindDB, p.ID, d.Name, policy.ActionManage) {
			acts := make([]string, len(policy.DBActions))
			for i, a := range policy.DBActions {
				acts[i] = string(a)
			}
			if err := q.CreatePathPolicy(ctx, gen.CreatePathPolicyParams{
				ID: uuid.NewV7(), OrgID: acc.Org.ID, ProjectID: p.ID, SubjectType: "user", SubjectID: creator,
				Scope: policy.DBScope(d.Name), Actions: acts, CreatedBy: &creator,
			}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionDatabaseCreate, ResourceType: "database", Resource: p.Name + "/" + d.Name,
			Detail: map[string]any{"kind": d.Kind, "host": d.Host, "port": d.Port},
		})
	})
	if db.IsUniqueViolation(err, "databases_name_key") {
		return nil, nameTaken()
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	// Reload the caller's access: the new path policy grants the connection.
	if acc, err = s.Access.ForOrg(ctx, in.Org); err != nil {
		return nil, err
	}
	return s.output(ctx, acc, p.Name, d)
}

func nameTaken() error {
	return apierr.Conflict(apierr.CodeNameTaken, "name taken", apierr.Field("body.name", apierr.CodeNameTaken, "name taken"))
}

func (s *Service) test(ctx context.Context, in *TestDatabaseInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, err := s.project(ctx, acc, in.Project)
	if err != nil {
		return nil, err
	}
	d, fields := settings(in.Body.Kind, in.Body.DatabaseSettings)
	if gw, field, err := s.gateway(ctx, acc.Org.ID, in.Body.Gateway); err != nil {
		return nil, err
	} else if field != nil {
		fields = append(fields, *field)
	} else {
		d.GatewayID = gw
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	pw := in.Body.Password
	if in.Body.Name != "" {
		_, cur, err := s.load(ctx, acc, p.Name, in.Body.Name)
		if err != nil {
			return nil, err
		}
		if !canManage(acc, p.ID, cur.Name) {
			return nil, apierr.Forbidden()
		}
		d.ID, d.ProjectID = cur.ID, cur.ProjectID
		if pw == "" {
			pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
			if err != nil {
				return nil, apierr.Internal(err)
			}
			if pw, err = openPassword(pk, cur.ID, cur.Password); err != nil {
				return nil, apierr.Internal(err)
			}
		}
	} else if !canCreate(acc, p.ID) {
		return nil, apierr.Forbidden()
	}
	e, err := dbcred.Open(configOf(d, pw), s.dialer(ctx, d))
	if err != nil {
		return nil, apierr.Internal(err)
	}
	tctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := e.Test(tctx); err != nil {
		return nil, dbProblem(err)
	}
	return nil, nil
}

// dbProblem reports a failure inside the database: 422 with the reason as code.
func dbProblem(err error) error {
	return apierr.New(http.StatusUnprocessableEntity, providers.ReasonOf(err), providers.DetailOf(err))
}

func (s *Service) update(ctx context.Context, in *UpdateDatabaseInput) (*DatabaseOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, cur, err := s.load(ctx, acc, in.Project, in.Name)
	if err != nil {
		return nil, err
	}
	if !canManage(acc, p.ID, cur.Name) {
		return nil, apierr.Forbidden()
	}
	if err := version.Check(in.Body.Version, databaseVersion(cur.Host, cur.Port, cur.DatabaseName, cur.Username, cur.Tls, cur.GrantRoles, cur.GrantAcl, cur.GatewayID)); err != nil {
		return nil, err
	}
	d, fields := settings(cur.Kind, in.Body.DatabaseSettings)
	if gw, field, err := s.gateway(ctx, acc.Org.ID, in.Body.Gateway); err != nil {
		return nil, err
	} else if field != nil {
		fields = append(fields, *field)
	} else {
		d.GatewayID = gw
	}
	d.Name = cur.Name
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	d.ID, d.OrgID, d.ProjectID, d.Password = cur.ID, cur.OrgID, cur.ProjectID, cur.Password
	d.CreatedBy, d.CreatedByName, d.CreatedAt = cur.CreatedBy, cur.CreatedByName, cur.CreatedAt
	if in.Body.Password != "" {
		pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		d.Password = sealPassword(pk, d.ID, in.Body.Password)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.UpdateDatabase(ctx, gen.UpdateDatabaseParams{
			ID: d.ID, Name: d.Name, Host: d.Host, Port: d.Port, DatabaseName: d.DatabaseName, Username: d.Username,
			Password: d.Password, Tls: d.Tls, GrantRoles: d.GrantRoles, GrantAcl: d.GrantAcl, GatewayID: d.GatewayID,
		}); err != nil {
			return err
		}
		detail := map[string]any{"host": d.Host, "port": d.Port, "password_changed": in.Body.Password != ""}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionDatabaseUpdate, ResourceType: "database", Resource: p.Name + "/" + d.Name, Detail: detail,
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.output(ctx, acc, p.Name, d)
}

func (s *Service) delete(ctx context.Context, in *DatabaseInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, d, err := s.load(ctx, acc, in.Project, in.Name)
	if err != nil {
		return nil, err
	}
	if !canManage(acc, p.ID, d.Name) {
		return nil, apierr.Forbidden()
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		deps, err := q.ListDatabaseDependents(ctx, d.ID)
		if err != nil {
			return err
		}
		if len(deps) > 0 {
			var names []string
			for _, x := range deps {
				if x.Kind == "rotation" {
					names = append(names, x.Environment+":"+strings.TrimSuffix(x.Folder, "/")+"/"+x.Key)
				} else {
					names = append(names, x.Username)
				}
			}
			return apierr.Conflict(CodeInUse, "rotations or temporary accounts use the connection: "+strings.Join(names, ", "))
		}
		if err := q.DeleteDroppedCredentials(ctx, d.ID); err != nil {
			return err
		}
		if err := q.DeleteDatabase(ctx, d.ID); err != nil {
			return err
		}
		if err := q.DeleteScopePolicies(ctx, gen.DeleteScopePoliciesParams{ProjectID: p.ID, Scope: policy.DBScope(d.Name)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionDatabaseDelete, ResourceType: "database", Resource: p.Name + "/" + d.Name,
		})
	})
	if err != nil {
		if prob, ok := err.(*apierr.Problem); ok {
			return nil, prob
		}
		// A rotation or credential created meanwhile holds the row.
		if db.IsForeignKeyViolation(err) {
			return nil, apierr.Conflict(CodeInUse, "rotations or temporary accounts use the connection")
		}
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
