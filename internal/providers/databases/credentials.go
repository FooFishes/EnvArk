package databases

import (
	"context"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
)

// CredentialCan is what the caller may do with a temporary account.
type CredentialCan struct {
	Revoke bool `json:"revoke" doc:"Take the account back before it expires"`
}

// Credential is a temporary account still in the database. Its password is
// only returned when it is created.
type Credential struct {
	ID            string    `json:"id" format:"uuid"`
	Project       string    `json:"project"`
	Database      string    `json:"database"`
	DatabaseKind  string    `json:"database_kind" enum:"postgres,redis"`
	Username      string    `json:"username"`
	Requester     string    `json:"requester"`
	RequesterType string    `json:"requester_type" enum:"user,machine"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	// Status: active until it expires or is taken back; revoking while
	// EnvArk drops the account; failed when dropping it failed and EnvArk
	// tries again.
	Status    string         `json:"status" enum:"active,revoking,failed"`
	RevokedBy string         `json:"revoked_by,omitempty"`
	Error     *RotationError `json:"error,omitempty" doc:"Why dropping the account failed"`
	Can       CredentialCan  `json:"can"`
}

// ListCredentialsInput selects projects; none lists every project.
type ListCredentialsInput struct {
	Org      string   `path:"org" doc:"Organization slug"`
	Projects []string `query:"project" doc:"Only these projects"`
}

// CredentialsOutput lists temporary accounts.
type CredentialsOutput struct {
	Body struct {
		Credentials []Credential `json:"credentials"`
	}
}

// CreateCredentialInput requests a temporary account.
type CreateCredentialInput struct {
	DatabaseInput
}

// NewCredential is a temporary account with its password, shown once.
type NewCredential struct {
	Credential
	Password string `json:"password"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	DBName   string `json:"dbname" doc:"PostgreSQL database to log in to; empty for Redis"`
}

// NewCredentialOutput is a new temporary account.
type NewCredentialOutput struct {
	Body NewCredential
}

// CredentialInput names one temporary account.
type CredentialInput struct {
	Org string `path:"org" doc:"Organization slug"`
	ID  string `path:"id" format:"uuid"`
}

func isRequester(acc *policy.Access, typ string, id uuid.UUID) bool {
	if acc.Principal.Machine != nil {
		return typ == "machine" && acc.Principal.Machine.ID == id
	}
	return typ == "user" && acc.Principal.UserID == id
}

func requesterOf(acc *policy.Access) (string, uuid.UUID) {
	if acc.Principal.Machine != nil {
		return "machine", acc.Principal.Machine.ID
	}
	return "user", acc.Principal.UserID
}

func (s *Service) describeCredential(acc *policy.Access, r gen.ListCredentialsRow) Credential {
	out := Credential{
		ID: r.ID.String(), Project: r.ProjectName, Database: r.DatabaseName, DatabaseKind: r.DatabaseKind,
		Username: r.Username, Requester: r.RequesterName, RequesterType: r.RequesterType,
		CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, Status: "active", RevokedBy: deref(r.RevokedByName),
		Can: CredentialCan{Revoke: isRequester(acc, r.RequesterType, r.RequesterID) || canManage(acc, r.ProjectID, r.DatabaseName)},
	}
	if r.RevokedAt != nil || !r.ExpiresAt.After(s.now()) {
		out.Status, out.Can.Revoke = "revoking", false
	}
	if r.DropErrorCode != nil {
		out.Status = "failed"
		out.Error = &RotationError{Code: *r.DropErrorCode, Detail: deref(r.DropError)}
	}
	return out
}

// seesCredential: the requester sees their own; managers and settings viewers see all.
func seesCredential(acc *policy.Access, r gen.ListCredentialsRow) bool {
	if !acc.Agent().AllowsProject(r.ProjectID) {
		return false
	}
	return isRequester(acc, r.RequesterType, r.RequesterID) || acc.Settings.Can(SettingsItem, policy.View) || canManage(acc, r.ProjectID, r.DatabaseName)
}

func (s *Service) listCredentials(ctx context.Context, in *ListCredentialsInput) (*CredentialsOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListCredentials(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &CredentialsOutput{}
	out.Body.Credentials = []Credential{}
	for _, r := range rows {
		if len(in.Projects) > 0 && !slices.Contains(in.Projects, r.ProjectName) {
			continue
		}
		if seesCredential(acc, r) {
			out.Body.Credentials = append(out.Body.Credentials, s.describeCredential(acc, r))
		}
	}
	return out, nil
}

func (s *Service) credential(ctx context.Context, acc *policy.Access, id uuid.UUID) (Credential, error) {
	rows, err := s.DB.ListCredentials(ctx, acc.Org.ID)
	if err != nil {
		return Credential{}, apierr.Internal(err)
	}
	for _, r := range rows {
		if r.ID == id && seesCredential(acc, r) {
			return s.describeCredential(acc, r), nil
		}
	}
	return Credential{}, apierr.NotFound("credential")
}

func (s *Service) createCredential(ctx context.Context, in *CreateCredentialInput) (*NewCredentialOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p, row, err := s.load(ctx, acc, in.Project, in.Name)
	if err != nil {
		return nil, err
	}
	// Requesting uses a single-use grant on the connection.
	if !acc.Paths.UseNamed(policy.KindDB, p.ID, row.Name, policy.ActionCreds) {
		return nil, apierr.Forbidden()
	}
	d := dbRow(row)
	if !hasGrant(d) {
		return nil, apierr.Conflict(CodeNoGrant, "the connection has no permissions for temporary accounts")
	}
	id, user, pw := uuid.NewV7(), dbcred.NewUsername(), dbcred.NewPassword(PasswordLength)
	expires := s.now().Add(CredentialTTL).Truncate(time.Second)
	typ, rid := requesterOf(acc)
	resource := p.Name + "/" + d.Name
	// The row comes first: whatever happens in the database, the worker
	// knows the account and drops it.
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := acc.Claim(ctx, q); err != nil {
			return err
		}
		if err := q.CreateCredential(ctx, gen.CreateCredentialParams{
			ID: id, DatabaseID: d.ID, Username: user, RequesterType: typ, RequesterID: rid,
			RequesterName: acc.Principal.Name(), ExpiresAt: expires,
		}); err != nil {
			return err
		}
		_, err := q.LeaseCredential(ctx, gen.LeaseCredentialParams{ID: id, LeaseSeconds: lease.Seconds()})
		return err
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	e, err := s.engine(ctx, d)
	if err != nil {
		_ = s.DB.RevokeCredential(context.WithoutCancel(ctx), gen.RevokeCredentialParams{ID: id})
		return nil, apierr.Internal(err)
	}
	tctx, cancel := context.WithTimeout(ctx, callTimeout)
	err = e.CreateUser(tctx, user, pw, expires, grantOf(d))
	cancel()
	ev := audit.Event{
		OrgID: &acc.Org.ID, Action: audit.ActionCredentialCreate, ResourceType: "database", Resource: resource,
		Detail: map[string]any{"username": user, "expires_at": expires},
	}
	if err != nil {
		// The account may exist after a timeout: the worker drops it.
		bg := context.WithoutCancel(ctx)
		_ = s.DB.RevokeCredential(bg, gen.RevokeCredentialParams{ID: id})
		_ = s.DB.ReleaseCredential(bg, id)
		ev.Result, ev.Detail["reason"] = audit.ResultFailure, providers.ReasonOf(err)
		_ = audit.Record(bg, s.DB.Queries, ev)
		return nil, dbProblem(err)
	}
	if err := s.DB.ReleaseCredential(ctx, id); err != nil {
		return nil, apierr.Internal(err)
	}
	if err := audit.Record(ctx, s.DB.Queries, ev); err != nil {
		s.Log.WarnContext(ctx, "record credential", "err", err)
	}
	c, err := s.credential(ctx, acc, id)
	if err != nil {
		return nil, err
	}
	return &NewCredentialOutput{Body: NewCredential{Credential: c, Password: pw, Host: d.Host, Port: int(d.Port), DBName: d.DatabaseName}}, nil
}

func (s *Service) revokeCredential(ctx context.Context, in *CredentialInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, apierr.NotFound("credential")
	}
	c, err := s.credential(ctx, acc, id)
	if err != nil {
		return nil, err
	}
	if c.Status != "active" {
		// Already on its way out.
		return nil, nil
	}
	if !c.Can.Revoke {
		return nil, apierr.Forbidden()
	}
	if err := s.DB.RevokeCredential(ctx, gen.RevokeCredentialParams{ID: id, ByName: ptr(acc.Principal.Name())}); err != nil {
		return nil, apierr.Internal(err)
	}
	_ = audit.Record(ctx, s.DB.Queries, audit.Event{
		OrgID: &acc.Org.ID, Action: audit.ActionCredentialRevoke, ResourceType: "database", Resource: c.Project + "/" + c.Database,
		Detail: map[string]any{"username": c.Username, "requester": c.Requester},
	})
	// Drop right away when no worker holds it; otherwise the worker does.
	// A failed drop shows in the list and is tried again.
	if _, err := s.DB.LeaseCredential(ctx, gen.LeaseCredentialParams{ID: id, LeaseSeconds: lease.Seconds()}); err == nil {
		s.drop(ctx, id)
	} else if !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

// drop removes a leased temporary account from the database.
func (s *Service) drop(ctx context.Context, id uuid.UUID) {
	ctx = context.WithoutCancel(ctx)
	r, err := s.DB.GetCredential(ctx, id)
	if err != nil {
		s.Log.WarnContext(ctx, "load credential to drop", "err", err)
		return
	}
	d, err := s.DB.GetDatabaseByID(ctx, r.DatabaseID)
	if err != nil {
		s.Log.WarnContext(ctx, "load database to drop credential", "err", err)
		return
	}
	ev := audit.Event{
		OrgID: &r.OrgID, Action: audit.ActionCredentialDrop, ResourceType: "database", Resource: r.ProjectName + "/" + r.DatabaseName,
		Detail: map[string]any{"username": r.Username, "requester": r.RequesterName},
	}
	err = func() error {
		e, err := s.engine(ctx, dbByID(d))
		if err != nil {
			return err
		}
		tctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		return e.DropUser(tctx, r.Username, grantOf(dbByID(d)))
	}()
	if err != nil {
		_ = s.DB.CredentialDropFailed(ctx, gen.CredentialDropFailedParams{
			ID: id, Code: ptr(providers.ReasonOf(err)), Error: ptr(providers.DetailOf(err)), NextAt: ptr(s.now().Add(DropRetry)),
		})
		ev.Result, ev.Detail["reason"] = audit.ResultFailure, providers.ReasonOf(err)
	} else if err := s.DB.CredentialDropped(ctx, id); err != nil {
		s.Log.WarnContext(ctx, "mark credential dropped", "err", err)
		return
	}
	if err := audit.Record(ctx, s.DB.Queries, ev); err != nil {
		s.Log.WarnContext(ctx, "record credential drop", "err", err)
	}
}
