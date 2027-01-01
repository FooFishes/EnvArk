// Package databases serves database connections of projects, automatic
// rotation of database passwords and dynamic credentials (自动轮换与动态凭据).
//
// A connection names a PostgreSQL or Redis database and the administrator
// account EnvArk uses. A rotation changes the password of one account on a
// schedule and saves it as the next version of a single-line key. Dynamic
// credentials are temporary accounts that are dropped when they expire.
// Package dbcred does the work inside the databases.
package databases

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

// SettingsItem is 同步与轮换 › 数据库: view shows the connections, rotations
// and dynamic credentials of every project; edit manages connections and
// rotations everywhere and takes back anyone's credentials. Requesting
// credentials always takes a path policy.
const SettingsItem = "sync.databases"

// Error codes; the console shows its own text for each. Failures inside the
// database use the reasons of package providers.
const (
	CodeInvalidName      = "invalid_database_name"
	CodeInvalidSetting   = "invalid_setting"
	CodeRequired         = "required"
	CodeInUse            = "database_in_use"
	CodeNoGrant          = "no_dynamic_grant"
	CodeRotationExists   = "rotation_exists"
	CodeKeyNotWritable   = "key_not_writable"
	CodeBusy             = "rotation_busy"
	CodeProjectNotFound  = "project_not_found"
	CodeDatabaseNotFound = "database_not_found"
	CodeGatewayNotFound  = "gateway_not_found"
	// CodeSaveFailed: the database has the new password but saving it to the
	// key failed; the next attempt saves the same password.
	CodeSaveFailed = "save_failed"
)

// Timing and sizes.
const (
	// CredentialTTL is how long a temporary account lives.
	CredentialTTL = time.Hour
	// RotationRetry is how long a failed rotation waits.
	RotationRetry = time.Hour
	// DropRetry is how long a failed drop of a temporary account waits.
	DropRetry = 5 * time.Minute
	// PasswordLength of generated passwords.
	PasswordLength = 32
	// DefaultPeriod of a rotation, in days.
	DefaultPeriod = 30
	lease         = 10 * time.Minute
	poll          = 15 * time.Second
	callTimeout   = 30 * time.Second
)

// Service serves the endpoints and runs rotations and drops.
type Service struct {
	DB      *db.DB
	Keys    *seal.Keyring
	Access  *policy.Loader
	Secrets *secrets.Service
	Log     *slog.Logger
	// Dialer returns how to reach a database through its gateway; nil, or
	// a nil result, dials directly.
	Dialer func(ctx context.Context, d gen.Database) dbcred.Dialer
	// LocalGateways lists the gateways connected to this replica, whose
	// databases this replica's worker takes.
	LocalGateways func() []uuid.UUID
	// Now is replaced by tests.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Permissions.

func isMachine(acc *policy.Access) bool { return acc.Principal.Machine != nil }

func canView(acc *policy.Access, project uuid.UUID, name string) bool {
	return acc.CanIn(project, SettingsItem, policy.View) || acc.Paths.SeesNamed(policy.KindDB, project, name)
}

func canManage(acc *policy.Access, project uuid.UUID, name string) bool {
	return !isMachine(acc) && (acc.CanIn(project, SettingsItem, policy.Edit) || acc.Paths.CanNamed(policy.KindDB, project, name, policy.ActionManage))
}

func canCreate(acc *policy.Access, project uuid.UUID) bool {
	return !isMachine(acc) && (acc.CanIn(project, SettingsItem, policy.Edit) || acc.Paths.CanAllNamed(policy.KindDB, project, policy.ActionManage))
}

func canRequest(acc *policy.Access, project uuid.UUID, name string) bool {
	return acc.Paths.CanNamed(policy.KindDB, project, name, policy.ActionCreds)
}

// seeAdmin reports whether the caller sees the administrator account.
func seeAdmin(acc *policy.Access, project uuid.UUID, name string) bool {
	return acc.CanIn(project, SettingsItem, policy.View) || canManage(acc, project, name)
}

// project finds a project the caller sees.
func (s *Service) project(ctx context.Context, acc *policy.Access, name string) (gen.Project, error) {
	p, err := s.DB.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: acc.Org.ID, Name: name})
	if db.IsNotFound(err) {
		return gen.Project{}, apierr.New(404, CodeProjectNotFound, "project not found")
	}
	if err != nil {
		return gen.Project{}, apierr.Internal(err)
	}
	if !acc.Paths.SeesProject(p.ID) && !acc.CanIn(p.ID, SettingsItem, policy.View) && !acc.CanIn(p.ID, "secrets.projects", policy.View) {
		return gen.Project{}, apierr.New(404, CodeProjectNotFound, "project not found")
	}
	return p, nil
}

// load finds a connection the caller sees.
func (s *Service) load(ctx context.Context, acc *policy.Access, project, name string) (gen.Project, gen.GetDatabaseRow, error) {
	p, err := s.project(ctx, acc, project)
	if err != nil {
		return p, gen.GetDatabaseRow{}, err
	}
	d, err := s.DB.GetDatabase(ctx, gen.GetDatabaseParams{ProjectID: p.ID, Name: name})
	if db.IsNotFound(err) || (err == nil && !canView(acc, p.ID, d.Name) && !canRequest(acc, p.ID, d.Name)) {
		return p, d, apierr.New(404, CodeDatabaseNotFound, "database connection not found")
	}
	if err != nil {
		return p, d, apierr.Internal(err)
	}
	return p, d, nil
}

// Sealing. Secrets are sealed with the project key and bound to their row.

func passwordAAD(id uuid.UUID) []byte { return []byte("envark/db-password/v1:" + id.String()) }
func pendingAAD(id uuid.UUID) []byte  { return []byte("envark/db-rotation-pending/v1:" + id.String()) }

func (s *Service) projectKey(ctx context.Context, projectID uuid.UUID) (crypto.Key, error) {
	p, err := s.DB.GetProjectByID(ctx, projectID)
	if err != nil {
		return crypto.Key{}, err
	}
	return s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
}

func sealPassword(pk crypto.Key, id uuid.UUID, pw string) []byte {
	if pw == "" {
		return nil
	}
	return crypto.Seal(pk, []byte(pw), passwordAAD(id))
}

func openPassword(pk crypto.Key, id uuid.UUID, sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	b, err := crypto.Open(pk, sealed, passwordAAD(id))
	return string(b), err
}

// engine opens the account manager of a stored connection.
func (s *Service) engine(ctx context.Context, d gen.Database) (dbcred.Engine, error) {
	pk, err := s.projectKey(ctx, d.ProjectID)
	if err != nil {
		return nil, err
	}
	pw, err := openPassword(pk, d.ID, d.Password)
	if err != nil {
		return nil, err
	}
	return dbcred.Open(configOf(d, pw), s.dialer(ctx, d))
}

func (s *Service) localGateways() []uuid.UUID {
	if s.LocalGateways == nil {
		return []uuid.UUID{}
	}
	return s.LocalGateways()
}

func (s *Service) dialer(ctx context.Context, d gen.Database) dbcred.Dialer {
	if d.GatewayID == nil {
		return nil
	}
	if s.Dialer == nil {
		// A database behind a gateway is never dialed directly.
		return func(context.Context, string, string) (net.Conn, error) {
			return nil, providers.Fail(providers.ReasonUnreachable, errors.New("the gateway port of this server is off"))
		}
	}
	return s.Dialer(ctx, d)
}

func configOf(d gen.Database, password string) dbcred.Config {
	return dbcred.Config{
		Kind: d.Kind, Host: d.Host, Port: int(d.Port), Database: d.DatabaseName,
		Username: d.Username, Password: password, TLS: d.Tls,
	}
}

func grantOf(d gen.Database) dbcred.Grant { return dbcred.Grant{Roles: d.GrantRoles, ACL: d.GrantAcl} }

func hasGrant(d gen.Database) bool {
	if d.Kind == dbcred.Redis {
		return strings.TrimSpace(d.GrantAcl) != ""
	}
	return len(d.GrantRoles) > 0
}

func dbRow(r gen.GetDatabaseRow) gen.Database {
	return gen.Database{
		ID: r.ID, OrgID: r.OrgID, ProjectID: r.ProjectID, Name: r.Name, Kind: r.Kind, Host: r.Host, Port: r.Port,
		DatabaseName: r.DatabaseName, Username: r.Username, Password: r.Password, Tls: r.Tls, GrantRoles: r.GrantRoles,
		GrantAcl: r.GrantAcl, CreatedBy: r.CreatedBy, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func dbByID(r gen.GetDatabaseByIDRow) gen.Database { return dbRow(gen.GetDatabaseRow(r)) }
