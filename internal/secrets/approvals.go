package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/approvals"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// CodeProtected refuses deleting what holds a protected environment.
const CodeProtected = "environment_protected"

// changePayload is the sealed payload of a held batch of changes.
type changePayload struct {
	Changes []Change `json:"changes"`
}

// dryRun runs an operation in a savepoint and rolls it back: a change to a
// protected environment is checked exactly as it would apply, and the keys it
// would write become the items of the request.
func dryRun(ctx context.Context, tx pgx.Tx, q *gen.Queries, sc *scope, kind string, at *time.Time, fn func(q *gen.Queries, w *writer) error) ([]approvals.Item, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	qs := q.WithTx(sp)
	w := newWriter(ctx, qs, sc, sc.env, kind, at)
	w.auditEach = false
	var items []approvals.Item
	w.onWrite = func(op string, cur *keyState, next keyState) {
		it := approvals.Item{Op: op, Folder: next.Folder, Key: next.Key}
		if cur != nil {
			id, v := cur.ID, cur.Version
			it.SecretID, it.FromVersion, it.Folder, it.Key = &id, &v, cur.Folder, cur.Key
			if next.Key != cur.Key && !next.Deleted {
				it.NewKey = &next.Key
			}
		}
		items = append(items, it)
	}
	err = fn(qs, w)
	// Nothing was written: the keys were only checked.
	sc.changes = nil
	if db.IsUniqueViolation(err, "secrets_live_key") {
		return nil, apierr.Conflict(apierr.CodeKeyExists, "a key with this name already exists")
	}
	if err != nil {
		return nil, err
	}
	if len(items) == 0 && kind == "edit" {
		return nil, apierr.New(422, apierr.CodeNothingToApply, "no changes")
	}
	return items, nil
}

// latestChangeset is the newest change of an environment, nil before any.
func latestChangeset(ctx context.Context, q *gen.Queries, env uuid.UUID) (*uuid.UUID, error) {
	id, err := q.LatestChangeset(ctx, env)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// submit stores a held operation on the environment of sc.
func (s *Service) submit(ctx context.Context, q *gen.Queries, sc *scope, kind, note string, items []approvals.Item, fill func(*approvals.Submission)) (approvals.ApprovalRef, error) {
	envID := sc.env.ID
	sub := approvals.Submission{
		Org: sc.acc.Org, Kind: kind, ProjectID: sc.project.ID, EnvID: &envID, Note: note, Principal: sc.acc.Principal, Items: items,
		ResourceType: "environment", Resource: sc.project.Name + "/" + sc.env.Name,
	}
	if fill != nil {
		fill(&sub)
	}
	return approvals.Submit(ctx, q, sub)
}

// scopeOf rebuilds the scope of a request for acc, the submitter's access.
func (s *Service) scopeOf(ctx context.Context, q *gen.Queries, acc *policy.Access, r gen.ApprovalRequest) (*scope, crypto.Key, error) {
	gone := apierr.Conflict(apierr.CodeStale, "the environment no longer exists")
	if r.EnvironmentID == nil {
		return nil, crypto.Key{}, gone
	}
	proj, err := q.GetProjectByID(ctx, r.ProjectID)
	if db.IsNotFound(err) {
		return nil, crypto.Key{}, gone
	}
	if err != nil {
		return nil, crypto.Key{}, err
	}
	env, err := q.GetEnvironmentByID(ctx, *r.EnvironmentID)
	if db.IsNotFound(err) {
		return nil, crypto.Key{}, gone
	}
	if err != nil {
		return nil, crypto.Key{}, err
	}
	pk, err := s.projectKey(proj)
	if err != nil {
		return nil, crypto.Key{}, err
	}
	return &scope{acc: acc, project: proj, env: env}, pk, nil
}

// ApprovalHandler applies approved requests on environments.
func (s *Service) ApprovalHandler() approvals.Handler { return approvalHandler{s} }

// ApprovalValues shows the values approved requests change.
func (s *Service) ApprovalValues() approvals.ValueReader { return approvalHandler{s} }

type approvalHandler struct{ s *Service }

func (h approvalHandler) Execute(ctx context.Context, q *gen.Queries, acc *policy.Access, r gen.ApprovalRequest) (approvals.Outcome, error) {
	s := h.s
	sc, pk, err := s.scopeOf(ctx, q, acc, r)
	if err != nil {
		return approvals.Outcome{}, err
	}
	if err := q.LockEnvironment(ctx, sc.env.ID.String()); err != nil {
		return approvals.Outcome{}, err
	}
	var w *writer
	switch r.Kind {
	case approvals.KindSecretChange:
		plain, err := approvals.OpenPayload(pk, r)
		if err != nil {
			return approvals.Outcome{}, err
		}
		var p changePayload
		if err := json.Unmarshal(plain, &p); err != nil {
			return approvals.Outcome{}, err
		}
		w = newWriter(ctx, q, sc, sc.env, "edit", nil)
		err = s.applyBatch(ctx, q, sc, pk, w, p.Changes)
		if err != nil {
			return approvals.Outcome{}, keyConflict(err)
		}
	case approvals.KindSecretRollback:
		var rb secretRollback
		if err := json.Unmarshal(r.Summary, &rb); err != nil {
			return approvals.Outcome{}, err
		}
		w = newWriter(ctx, q, sc, sc.env, "secret_rollback", nil)
		if _, err := rollbackKey(ctx, q, sc, w, rb); err != nil {
			return approvals.Outcome{}, keyConflict(err)
		}
	case approvals.KindEnvRollback:
		var sm struct {
			At time.Time `json:"at"`
		}
		if err := json.Unmarshal(r.Summary, &sm); err != nil {
			return approvals.Outcome{}, err
		}
		// The rollback was judged against the environment as it was then.
		base, err := latestChangeset(ctx, q, sc.env.ID)
		if err != nil {
			return approvals.Outcome{}, err
		}
		if (base == nil) != (r.BaseChangeset == nil) || (base != nil && *base != *r.BaseChangeset) {
			return approvals.Outcome{}, apierr.Conflict(apierr.CodeStale, "the environment changed since the rollback was submitted")
		}
		at := sm.At
		w = newWriter(ctx, q, sc, sc.env, "rollback", &at)
		if err := rollbackEnv(ctx, q, sc, w, at); err != nil {
			return approvals.Outcome{}, keyConflict(err)
		}
	default:
		return approvals.Outcome{}, apierr.Conflict(approvals.CodeKindUnsupported, "unknown request kind")
	}
	result := map[string]any{"changed": w.count}
	if w.started {
		result["changeset_id"] = w.changesetID.String()
	}
	notify := context.WithoutCancel(ctx)
	return approvals.Outcome{Result: result, AfterCommit: func() { s.notifyChanges(notify, sc) }}, nil
}

// keyConflict turns a name clash found while writing into a problem.
func keyConflict(err error) error {
	if db.IsUniqueViolation(err, "secrets_live_key") {
		return apierr.Conflict(apierr.CodeKeyExists, "a key with this name already exists")
	}
	return err
}

func (h approvalHandler) Values(ctx context.Context, acc *policy.Access, r gen.ApprovalRequest, items []gen.ApprovalRequestItem) ([]approvals.ApprovalItemValues, error) {
	s := h.s
	q := s.DB.Queries
	proj, err := q.GetProjectByID(ctx, r.ProjectID)
	if err != nil {
		return nil, err
	}
	if r.EnvironmentID == nil {
		return []approvals.ApprovalItemValues{}, nil
	}
	env, err := q.GetEnvironmentByID(ctx, *r.EnvironmentID)
	if db.IsNotFound(err) {
		return []approvals.ApprovalItemValues{}, nil
	}
	if err != nil {
		return nil, err
	}
	pk, err := s.projectKey(proj)
	if err != nil {
		return nil, err
	}
	// The values a held change would write, by key.
	var changes []Change
	if r.Kind == approvals.KindSecretChange {
		plain, err := approvals.OpenPayload(pk, r)
		if err != nil {
			return nil, err
		}
		var p changePayload
		if err := json.Unmarshal(plain, &p); err != nil {
			return nil, err
		}
		changes = p.Changes
	}
	var rb secretRollback
	if r.Kind == approvals.KindSecretRollback {
		if err := json.Unmarshal(r.Summary, &rb); err != nil {
			return nil, err
		}
	}
	out := []approvals.ApprovalItemValues{}
	var reads []audit.Event
	for _, it := range items {
		// Single-use grants do not show values in requests.
		if !acc.Paths.CanLasting(proj.ID, env.Name, it.Folder, it.Key, policy.ActionRead) {
			continue
		}
		iv := approvals.ApprovalItemValues{Position: int(it.Position)}
		if it.SecretID != nil && it.FromVersion != nil {
			v, err := versionValue(ctx, q, pk, *it.SecretID, *it.FromVersion)
			if err != nil {
				return nil, err
			}
			iv.Before = v
		}
		switch {
		case it.Op == "delete":
		case r.Kind == approvals.KindSecretChange:
			iv.After, err = s.changeValue(ctx, q, acc.Org.ID, changes, it, iv.Before)
			if err != nil {
				return nil, err
			}
		case r.Kind == approvals.KindSecretRollback && it.SecretID != nil:
			if iv.After, err = versionValue(ctx, q, pk, *it.SecretID, int32(rb.Version)); err != nil {
				return nil, err
			}
		}
		out = append(out, iv)
		reads = append(reads, audit.Event{
			OrgID: &acc.Org.ID, Action: audit.ActionSecretRead, ResourceType: "secret",
			Resource: resourceName(proj.Name, env.Name, it.Folder, it.Key), Detail: map[string]any{"request": r.Number},
		})
	}
	// A value is never returned without its audit record.
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		for _, e := range reads {
			if err := audit.Record(ctx, q, e); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// versionValue shows one stored version of a key; files by name and size only.
func versionValue(ctx context.Context, q *gen.Queries, pk crypto.Key, id uuid.UUID, version int32) (*approvals.ApprovalValue, error) {
	v, err := q.GetSecretVersion(ctx, gen.GetSecretVersionParams{SecretID: id, Version: version})
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &approvals.ApprovalValue{ValueType: v.ValueType, FileName: v.FileName, Size: int(v.Size), RefLabel: v.RefLabel}
	if v.RefLabel != nil || v.ValueType == TypeFile || v.Ciphertext == nil {
		return out, nil
	}
	plain, err := decryptValue(pk, id, v.Ciphertext, v.DataKey)
	if err != nil {
		return nil, err
	}
	out.Value = ptr(string(plain))
	return out, nil
}

// changeValue is the value a held change writes to the key of item.
func (s *Service) changeValue(ctx context.Context, q *gen.Queries, org uuid.UUID, changes []Change, it gen.ApprovalRequestItem, before *approvals.ApprovalValue) (*approvals.ApprovalValue, error) {
	var c *Change
	for i := range changes {
		ch := &changes[i]
		if (it.SecretID != nil && ch.SecretID == it.SecretID.String()) ||
			(it.SecretID == nil && ch.Op == "create" && ch.Folder == it.Folder && ch.Key == it.Key) {
			c = ch
			break
		}
	}
	if c == nil {
		return nil, nil
	}
	switch {
	case c.Localize && before != nil && before.RefLabel != nil:
		var src *uuid.UUID
		if it.SecretID != nil {
			cur, err := q.GetSecret(ctx, *it.SecretID)
			if err == nil {
				src = cur.RefSecretID
			}
		}
		val, err := s.readSource(ctx, q, org, src)
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return &approvals.ApprovalValue{ValueType: TypeText}, nil
		}
		if err != nil {
			return nil, err
		}
		v := &approvals.ApprovalValue{ValueType: val.valueType, FileName: val.fileName, Size: len(val.plain)}
		if val.valueType != TypeFile {
			v.Value = ptr(string(val.plain))
		}
		return v, nil
	case c.RefSecretID != "":
		label := c.RefSecretID
		if id, err := uuid.Parse(c.RefSecretID); err == nil {
			if loc, err := q.ResolveSecretLocation(ctx, id); err == nil && loc.OrgID == org {
				label = loc.ProjectName + "." + loc.EnvironmentName + "." + loc.Key
			}
		}
		return &approvals.ApprovalValue{ValueType: TypeText, RefLabel: &label}, nil
	case c.ValueType == TypeText && refPattern.MatchString(c.Value):
		m := refPattern.FindStringSubmatch(c.Value)
		label := m[1] + "." + m[2] + "." + m[3]
		return &approvals.ApprovalValue{ValueType: TypeText, RefLabel: &label}, nil
	case c.ValueType == TypeFile:
		name := c.FileName
		return &approvals.ApprovalValue{ValueType: TypeFile, FileName: &name, Size: len(c.File)}, nil
	case c.ValueType != "":
		return &approvals.ApprovalValue{ValueType: c.ValueType, Value: ptr(c.Value), Size: len(c.Value)}, nil
	}
	// A rename keeps the value.
	return before, nil
}

// pendingRequests maps the keys of an environment that have a change waiting
// for approval to the number of the request.
func (s *Service) pendingRequests(ctx context.Context, env uuid.UUID) (map[string]int, error) {
	rows, err := s.DB.ListPendingSecretItems(ctx, &env)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		if _, ok := out[r.SecretID.String()]; !ok {
			out[r.SecretID.String()] = int(r.Number)
		}
	}
	return out, nil
}
