package databases

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
	"github.com/FooFishes/EnvArk/internal/version"
)

// RotationError is why the last rotation failed.
type RotationError struct {
	Code   string `json:"code" doc:"A reason of the database (platform_unreachable, platform_denied, platform_not_found, platform_rejected, platform_failed) or save_failed"`
	Detail string `json:"detail" doc:"What the database or the network said"`
}

// RotationCan is what the caller may do with a rotation.
type RotationCan struct {
	Manage bool `json:"manage" doc:"Change the period, rotate now and turn rotation off"`
}

// Rotation is automatic rotation of one account's password into one key.
type Rotation struct {
	ID            string         `json:"id" format:"uuid"`
	Project       string         `json:"project"`
	Database      string         `json:"database"`
	DatabaseKind  string         `json:"database_kind" enum:"postgres,redis"`
	Environment   string         `json:"environment"`
	Folder        string         `json:"folder"`
	Key           string         `json:"key"`
	Username      string         `json:"username" doc:"Account in the database whose password is rotated"`
	PeriodDays    int            `json:"period_days"`
	NextAt        time.Time      `json:"next_at"`
	LastRotatedAt *time.Time     `json:"last_rotated_at,omitempty"`
	Status        string         `json:"status" enum:"success,failure"`
	Error         *RotationError `json:"error,omitempty"`
	CreatedBy     string         `json:"created_by"`
	CreatedAt     time.Time      `json:"created_at"`
	Can           RotationCan    `json:"can"`
	version.Field
}

// ListRotationsInput selects projects; none lists every project.
type ListRotationsInput struct {
	Org      string   `path:"org" doc:"Organization slug"`
	Projects []string `query:"project" doc:"Only these projects"`
}

// RotationsOutput lists rotations.
type RotationsOutput struct {
	Body struct {
		Rotations []Rotation `json:"rotations"`
	}
}

// RotationOutput is one rotation.
type RotationOutput struct {
	Body Rotation
}

// CreateRotationInput turns rotation on for a key of the connection's project.
type CreateRotationInput struct {
	DatabaseInput
	Body struct {
		Username    string `json:"username" maxLength:"128" doc:"Account in the database"`
		Environment string `json:"environment"`
		Folder      string `json:"folder,omitempty" doc:"Default /"`
		Key         string `json:"key"`
		PeriodDays  int    `json:"period_days,omitempty" minimum:"0" maximum:"365" doc:"Default 30"`
	}
}

// RotationInput names one rotation.
type RotationInput struct {
	Org string `path:"org" doc:"Organization slug"`
	ID  string `path:"id" format:"uuid"`
}

// UpdateRotationInput changes the period.
type UpdateRotationInput struct {
	RotationInput
	Body struct {
		PeriodDays int `json:"period_days" minimum:"1" maximum:"365"`
		version.Given
	}
}

func describeRotation(acc *policy.Access, r gen.ListRotationsRow) Rotation {
	out := Rotation{
		ID: r.ID.String(), Project: r.ProjectName, Database: r.DatabaseName, DatabaseKind: r.DatabaseKind,
		Environment: r.Environment, Folder: r.Folder, Key: r.Key, Username: r.Username, PeriodDays: int(r.PeriodDays),
		NextAt: r.NextAt, LastRotatedAt: r.LastRotatedAt, Status: "success", CreatedBy: r.CreatedByName, CreatedAt: r.CreatedAt,
		Field: version.Field{Version: version.Of(r.PeriodDays)},
		Can:   RotationCan{Manage: canManage(acc, r.ProjectID, r.DatabaseName)},
	}
	if r.LastStatus != nil && *r.LastStatus == "failure" {
		out.Status = "failure"
		out.Error = &RotationError{Code: deref(r.LastErrorCode), Detail: deref(r.LastError)}
	}
	return out
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Service) listRotations(ctx context.Context, in *ListRotationsInput) (*RotationsOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.ListRotations(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &RotationsOutput{}
	out.Body.Rotations = []Rotation{}
	for _, r := range rows {
		if len(in.Projects) > 0 && !slices.Contains(in.Projects, r.ProjectName) {
			continue
		}
		if !canView(acc, r.ProjectID, r.DatabaseName) {
			continue
		}
		out.Body.Rotations = append(out.Body.Rotations, describeRotation(acc, r))
	}
	return out, nil
}

// rotation reads one rotation as listed, or 404 when the caller does not see it.
func (s *Service) rotation(ctx context.Context, acc *policy.Access, id uuid.UUID) (Rotation, error) {
	rows, err := s.DB.ListRotations(ctx, acc.Org.ID)
	if err != nil {
		return Rotation{}, apierr.Internal(err)
	}
	for _, r := range rows {
		if r.ID == id && canView(acc, r.ProjectID, r.DatabaseName) {
			return describeRotation(acc, r), nil
		}
	}
	return Rotation{}, apierr.NotFound("rotation")
}

func (s *Service) createRotation(ctx context.Context, in *CreateRotationInput) (*RotationOutput, error) {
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
	user := strings.TrimSpace(in.Body.Username)
	var fields []apierr.FieldError
	if user == "" {
		fields = append(fields, apierr.Field("body.username", CodeRequired, "username is required"))
	}
	period := in.Body.PeriodDays
	if period == 0 {
		period = DefaultPeriod
	}
	folder := in.Body.Folder
	if folder == "" {
		folder = "/"
	}
	if strings.TrimSpace(in.Body.Key) == "" {
		fields = append(fields, apierr.Field("body.key", CodeRequired, "key is required"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	key, err := s.Secrets.FindRotationKey(ctx, p.ID, in.Body.Environment, folder, in.Body.Key)
	if err != nil {
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return nil, prob
		}
		return nil, apierr.Internal(err)
	}
	if !acc.Paths.CanLasting(p.ID, key.Environment, key.Folder, key.Key, policy.ActionWrite) {
		return nil, apierr.New(http.StatusForbidden, CodeKeyNotWritable, "no write permission on the key")
	}
	if _, err := s.DB.GetRotationBySecret(ctx, key.SecretID); err == nil {
		return nil, apierr.Conflict(CodeRotationExists, "automatic rotation is already on for this key")
	} else if !db.IsNotFound(err) {
		return nil, apierr.Internal(err)
	}

	// The rotation row comes first with the new password pending, so a
	// password set in the database is never lost: if saving it to the key
	// fails, the worker saves it later.
	pk, err := s.Keys.UnwrapProjectKey(p.ID, p.MasterKey)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	id := uuid.NewV7()
	pw := dbcred.NewPassword(PasswordLength)
	now := s.now()
	creator := acc.Principal.UserID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateRotation(ctx, gen.CreateRotationParams{
			ID: id, DatabaseID: d.ID, SecretID: key.SecretID, Username: user, PeriodDays: int32(period),
			// Due now with a lease: the worker leaves it alone while this
			// request rotates, and takes over if the request dies.
			NextAt: now, CreatedBy: &creator, CreatedByName: acc.Principal.Name(),
		}); err != nil {
			return err
		}
		if _, err := q.LeaseRotation(ctx, gen.LeaseRotationParams{ID: id, LeaseSeconds: lease.Seconds()}); err != nil {
			return err
		}
		return q.SetRotationPending(ctx, gen.SetRotationPendingParams{ID: id, PendingPassword: crypto.Seal(pk, []byte(pw), pendingAAD(id))})
	})
	if db.IsUniqueViolation(err, "db_rotations_secret_key") {
		return nil, apierr.Conflict(CodeRotationExists, "automatic rotation is already on for this key")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	resource := p.Name + "/" + d.Name
	e, err := s.engine(ctx, dbRow(d))
	if err != nil {
		_ = s.DB.DeleteRotation(context.WithoutCancel(ctx), id)
		return nil, apierr.Internal(err)
	}
	tctx, cancel := context.WithTimeout(ctx, callTimeout)
	err = e.SetPassword(tctx, user, pw)
	cancel()
	if err != nil {
		// Nothing changed in the database that EnvArk needs to keep.
		_ = s.DB.DeleteRotation(context.WithoutCancel(ctx), id)
		s.recordRotate(ctx, acc.Org.ID, resource, key.Environment, key.Folder, key.Key, user, err)
		return nil, dbProblem(err)
	}
	if err := s.DB.MarkRotationPendingSet(context.WithoutCancel(ctx), id); err != nil {
		s.Log.ErrorContext(ctx, "record the password set in the database", "err", err)
	}
	if err := s.save(ctx, id, key.SecretID, pw); err != nil {
		s.recordRotate(ctx, acc.Org.ID, resource, key.Environment, key.Folder, key.Key, user, err)
		return nil, apierr.Internal(err)
	}
	s.recordRotate(ctx, acc.Org.ID, resource, key.Environment, key.Folder, key.Key, user, nil)
	_ = audit.Record(ctx, s.DB.Queries, audit.Event{
		OrgID: &acc.Org.ID, Action: audit.ActionRotationCreate, ResourceType: "database", Resource: resource,
		Detail: map[string]any{"username": user, "environment": key.Environment, "folder": key.Folder, "key": key.Key, "period_days": period},
	})
	r, err := s.rotation(ctx, acc, id)
	if err != nil {
		return nil, err
	}
	return &RotationOutput{Body: r}, nil
}

// save writes the password to the key and marks the rotation done.
func (s *Service) save(ctx context.Context, id, secretID uuid.UUID, pw string) error {
	if err := s.Secrets.WriteRotated(ctx, secretID, []byte(pw)); err != nil {
		_ = s.DB.FailRotation(context.WithoutCancel(ctx), gen.FailRotationParams{
			ID: id, Code: ptr(CodeSaveFailed), Error: ptr(err.Error()), NextAt: s.now().Add(time.Minute),
		})
		return err
	}
	return s.DB.FinishRotation(ctx, id)
}

func ptr[T any](v T) *T { return &v }

func (s *Service) recordRotate(ctx context.Context, org uuid.UUID, resource, env, folder, key, user string, err error) {
	ev := audit.Event{
		OrgID: &org, Action: audit.ActionRotate, ResourceType: "database", Resource: resource,
		Detail: map[string]any{"username": user, "environment": env, "folder": folder, "key": key},
	}
	if err != nil {
		ev.Result = audit.ResultFailure
		ev.Detail["reason"] = providers.ReasonOf(err)
	}
	if e := audit.Record(context.WithoutCancel(ctx), s.DB.Queries, ev); e != nil {
		s.Log.WarnContext(ctx, "record rotation", "err", e)
	}
}

// loadRotation finds a rotation the caller may manage.
func (s *Service) loadRotation(ctx context.Context, acc *policy.Access, raw string) (gen.GetRotationRow, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return gen.GetRotationRow{}, apierr.NotFound("rotation")
	}
	r, err := s.DB.GetRotation(ctx, id)
	if db.IsNotFound(err) {
		return r, apierr.NotFound("rotation")
	}
	if err != nil {
		return r, apierr.Internal(err)
	}
	if r.OrgID != acc.Org.ID || !canView(acc, r.ProjectID, r.DatabaseName) {
		return r, apierr.NotFound("rotation")
	}
	if !canManage(acc, r.ProjectID, r.DatabaseName) {
		return r, apierr.Forbidden()
	}
	return r, nil
}

func (s *Service) updateRotation(ctx context.Context, in *UpdateRotationInput) (*RotationOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	r, err := s.loadRotation(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	if err := version.Check(in.Body.Version, version.Of(r.PeriodDays)); err != nil {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.UpdateRotationPeriod(ctx, gen.UpdateRotationPeriodParams{ID: r.ID, PeriodDays: int32(in.Body.PeriodDays)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionRotationUpdate, ResourceType: "database", Resource: r.ProjectName + "/" + r.DatabaseName,
			Detail: map[string]any{"username": r.Username, "period_days": in.Body.PeriodDays},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out, err := s.rotation(ctx, acc, r.ID)
	if err != nil {
		return nil, err
	}
	return &RotationOutput{Body: out}, nil
}

func (s *Service) deleteRotation(ctx context.Context, in *RotationInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	r, err := s.loadRotation(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	if r.PendingPassword != nil {
		// The database has a password the key does not: turning rotation
		// off now would lose it. Rotate now saves it first.
		return nil, apierr.Conflict(CodeSaveFailed, "the last password is not saved to the key yet; rotate now first")
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.DeleteRotation(ctx, r.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionRotationDelete, ResourceType: "database", Resource: r.ProjectName + "/" + r.DatabaseName,
			Detail: map[string]any{"username": r.Username},
		})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}

func (s *Service) runRotation(ctx context.Context, in *RotationInput) (*RotationOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	r, err := s.loadRotation(ctx, acc, in.ID)
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.LeaseRotation(ctx, gen.LeaseRotationParams{ID: r.ID, LeaseSeconds: lease.Seconds()}); err != nil {
		if db.IsNotFound(err) {
			return nil, apierr.Conflict(CodeBusy, "the rotation is running")
		}
		return nil, apierr.Internal(err)
	}
	if err := s.rotate(ctx, r.ID); err != nil {
		var prob *apierr.Problem
		switch {
		case isDBFailure(err):
			return nil, dbProblem(err)
		case errors.As(err, &prob):
			return nil, prob
		}
		return nil, apierr.Internal(err)
	}
	out, err := s.rotation(ctx, acc, r.ID)
	if err != nil {
		return nil, err
	}
	return &RotationOutput{Body: out}, nil
}

func isDBFailure(err error) bool {
	var pe *providers.Error
	return errors.As(err, &pe)
}

// rotate changes the password of a leased rotation and saves it. A pending
// password from an attempt that did not finish is set again and saved, so
// the key always ends up with what the database has; once the database
// accepted it, a retry only saves it and does not reach the database.
func (s *Service) rotate(ctx context.Context, id uuid.UUID) error {
	r, err := s.DB.GetRotation(ctx, id)
	if err != nil {
		return err
	}
	d, err := s.DB.GetDatabaseByID(ctx, r.DatabaseID)
	if err != nil {
		return err
	}
	loc, err := s.DB.ResolveSecretLocation(ctx, r.SecretID)
	if err != nil {
		return err
	}
	resource := d.ProjectName + "/" + d.Name
	pk, err := s.projectKey(ctx, d.ProjectID)
	if err != nil {
		return err
	}
	var pw string
	if r.PendingPassword != nil {
		b, err := crypto.Open(pk, r.PendingPassword, pendingAAD(r.ID))
		if err != nil {
			return err
		}
		pw = string(b)
	} else {
		pw = dbcred.NewPassword(PasswordLength)
		if err := s.DB.SetRotationPending(ctx, gen.SetRotationPendingParams{ID: r.ID, PendingPassword: crypto.Seal(pk, []byte(pw), pendingAAD(r.ID))}); err != nil {
			return err
		}
	}
	if !(r.PendingPassword != nil && r.PendingSet) {
		if err := s.setPassword(ctx, d, r.ID, r.Username, pw); err != nil {
			now := s.now()
			_ = s.DB.FailRotation(context.WithoutCancel(ctx), gen.FailRotationParams{
				ID: r.ID, Code: ptr(providers.ReasonOf(err)), Error: ptr(providers.DetailOf(err)), NextAt: now.Add(RotationRetry),
			})
			s.recordRotate(ctx, d.OrgID, resource, loc.EnvironmentName, loc.FolderPath, loc.Key, r.Username, err)
			return err
		}
	}
	if err := s.save(ctx, r.ID, r.SecretID, pw); err != nil {
		s.recordRotate(ctx, d.OrgID, resource, loc.EnvironmentName, loc.FolderPath, loc.Key, r.Username, err)
		return err
	}
	s.recordRotate(ctx, d.OrgID, resource, loc.EnvironmentName, loc.FolderPath, loc.Key, r.Username, nil)
	return nil
}

// setPassword sets pw in the database and records that the database has it.
func (s *Service) setPassword(ctx context.Context, d gen.GetDatabaseByIDRow, id uuid.UUID, user, pw string) error {
	e, err := s.engine(ctx, dbByID(d))
	if err != nil {
		return err
	}
	tctx, cancel := context.WithTimeout(ctx, callTimeout)
	err = e.SetPassword(tctx, user, pw)
	cancel()
	if err != nil {
		return err
	}
	return s.DB.MarkRotationPendingSet(context.WithoutCancel(ctx), id)
}
