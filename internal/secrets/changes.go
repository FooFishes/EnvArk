package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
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

// keyState is the full state of a key at one version.
type keyState struct {
	ID          uuid.UUID
	FolderID    uuid.UUID
	Folder      string
	Key         string
	Version     int32
	ValueType   string
	RefSecretID *uuid.UUID
	RefLabel    *string
	FileName    *string
	Size        int32
	Deleted     bool
	Ciphertext  []byte
	DataKey     []byte
}

func stateFromRow(r secretRow) keyState {
	return keyState{
		ID: r.ID, FolderID: r.FolderID, Folder: r.FolderPath, Key: r.Key, Version: r.Version, ValueType: r.ValueType,
		RefSecretID: r.RefSecretID, RefLabel: r.RefLabel, FileName: r.FileName, Size: r.Size, Deleted: r.DeletedAt != nil,
	}
}

// writer records key changes as one changeset.
type writer struct {
	ctx         context.Context
	q           *gen.Queries
	sc          *scope
	env         gen.Environment
	kind        string
	rollbackTo  *time.Time
	changesetID uuid.UUID
	started     bool
	now         time.Time
	actorID     *uuid.UUID
	actorName   string
	// actorType is user unless the server itself writes (automatic rotation).
	actorType string
	// auditEach records one audit event per key.
	auditEach bool
	count     int
	// folders counts folders an environment rollback brought back.
	folders int
	// onWrite, when set, hears about every key written.
	onWrite func(op string, cur *keyState, next keyState)
}

func newWriter(ctx context.Context, q *gen.Queries, sc *scope, env gen.Environment, kind string, rollbackTo *time.Time) *writer {
	p := sc.acc.Principal
	id := p.UserID
	return &writer{ctx: ctx, q: q, sc: sc, env: env, kind: kind, rollbackTo: rollbackTo, now: time.Now(), actorID: &id, actorName: p.Name(), actorType: "user", auditEach: true}
}

func (w *writer) start() error {
	if w.started {
		return nil
	}
	w.changesetID = uuid.NewV7()
	w.started = true
	return w.q.InsertChangeset(w.ctx, gen.InsertChangesetParams{
		ID: w.changesetID, EnvironmentID: w.env.ID, Kind: w.kind, ActorType: w.actorType, ActorID: w.actorID, ActorName: w.actorName,
		RollbackTo: w.rollbackTo, CreatedAt: w.now,
	})
}

// write stores next as the new state of a key. cur is nil for a new key.
func (w *writer) write(op string, cur *keyState, next keyState) error {
	// Automatic rotation owns the value of its key: nothing else changes,
	// renames, rolls back or deletes it.
	if cur != nil && w.kind != KindRotation {
		if _, err := w.q.GetRotationBySecret(w.ctx, cur.ID); err == nil {
			return apierr.Conflict(apierr.CodeSecretRotated, "automatic rotation is on for "+cur.Key)
		} else if !db.IsNotFound(err) {
			return err
		}
	}
	// Uses of single-use grants commit with the write, or not at all.
	if err := w.sc.acc.Claim(w.ctx, w.q); err != nil {
		return err
	}
	if err := w.start(); err != nil {
		return err
	}
	next.Version = 1
	if cur != nil {
		next.Version = cur.Version + 1
	}
	var deletedAt *time.Time
	if next.Deleted {
		deletedAt = &w.now
		next.Ciphertext, next.DataKey = nil, nil
	}
	if cur == nil {
		if err := w.q.InsertSecret(w.ctx, gen.InsertSecretParams{
			ID: next.ID, EnvironmentID: w.env.ID, FolderID: next.FolderID, Key: next.Key, Version: next.Version, ValueType: next.ValueType,
			RefSecretID: next.RefSecretID, RefLabel: next.RefLabel, FileName: next.FileName, Size: next.Size,
			CreatedAt: w.now, UpdatedBy: w.actorID, UpdatedByName: w.actorName,
		}); err != nil {
			return err
		}
	} else {
		if err := w.q.UpdateSecretState(w.ctx, gen.UpdateSecretStateParams{
			ID: next.ID, Key: next.Key, Version: next.Version, ValueType: next.ValueType, RefSecretID: next.RefSecretID, RefLabel: next.RefLabel,
			FileName: next.FileName, Size: next.Size, DeletedAt: deletedAt, UpdatedAt: w.now, UpdatedBy: w.actorID, UpdatedByName: w.actorName,
		}); err != nil {
			return err
		}
	}
	if err := w.q.InsertSecretVersion(w.ctx, gen.InsertSecretVersionParams{
		SecretID: next.ID, Version: next.Version, ChangesetID: w.changesetID, Op: op, Key: next.Key, ValueType: next.ValueType,
		Ciphertext: next.Ciphertext, DataKey: next.DataKey, RefSecretID: next.RefSecretID, RefLabel: next.RefLabel,
		FileName: next.FileName, Size: next.Size, ActorID: w.actorID, ActorName: w.actorName, CreatedAt: w.now,
	}); err != nil {
		return err
	}
	w.count++
	w.sc.touch(w.env, cur, next)
	if w.onWrite != nil {
		w.onWrite(op, cur, next)
	}
	if !w.auditEach {
		return nil
	}
	action := map[string]string{"create": audit.ActionSecretCreate, "update": audit.ActionSecretUpdate, "delete": audit.ActionSecretDelete, "rollback": audit.ActionSecretRollback}[op]
	detail := map[string]any{"version": next.Version}
	if cur != nil && cur.Key != next.Key {
		detail["renamed_from"] = cur.Key
	}
	return audit.Record(w.ctx, w.q, audit.Event{
		OrgID: &w.sc.acc.Org.ID, Action: action, ResourceType: "secret",
		Resource: resourceName(w.sc.project.Name, w.env.Name, next.Folder, next.Key), Detail: detail,
	})
}

// Change is one item of a batch.
type Change struct {
	Op              string `json:"op" enum:"create,update,delete"`
	SecretID        string `json:"secret_id,omitempty" format:"uuid" doc:"Key to update or delete"`
	ExpectedVersion int    `json:"expected_version,omitempty" doc:"Version the client last saw; the batch fails when the key changed since"`
	Folder          string `json:"folder,omitempty" doc:"Folder of a new key"`
	Key             string `json:"key,omitempty" doc:"Name of a new key, or the new name of an existing key"`
	ValueType       string `json:"value_type,omitempty" enum:"text,multiline,file" doc:"Omit on update to keep the current value"`
	Value           string `json:"value,omitempty" doc:"Text value. A value of the form ${project.env.KEY} is a reference"`
	File            []byte `json:"file,omitempty" doc:"File content"`
	FileName        string `json:"file_name,omitempty"`
	RefSecretID     string `json:"ref_secret_id,omitempty" format:"uuid" doc:"Make the value a reference to this key"`
	Localize        bool   `json:"localize,omitempty" doc:"Replace a reference with the current value of its source"`
}

// ApplyChangesInput is a batch of changes to one environment.
type ApplyChangesInput struct {
	EnvParams
	Body struct {
		Changes []Change `json:"changes" minItems:"1" maxItems:"1000"`
		Note    string   `json:"note,omitempty" maxLength:"500" doc:"Why the change is made; shown to approvers of a protected environment"`
	}
}

// ApplyChangesOutput reports the result: the changes applied, or, in a
// protected environment, the approval request that holds them (202).
type ApplyChangesOutput struct {
	Status int
	Body   struct {
		ChangesetID string                 `json:"changeset_id,omitempty" format:"uuid"`
		Changed     int                    `json:"changed"`
		Approval    *approvals.ApprovalRef `json:"approval,omitempty" doc:"Set when the environment is protected: nothing changed yet"`
	}
}

// batchError collects field errors; conflicts take precedence over validation.
type batchError struct {
	fields   []apierr.FieldError
	conflict bool
}

func (b *batchError) add(i int, field, code, msg string, conflict bool) {
	loc := "body.changes[" + strconv.Itoa(i) + "]"
	if field != "" {
		loc += "." + field
	}
	b.fields = append(b.fields, apierr.Field(loc, code, msg))
	b.conflict = b.conflict || conflict
}

func (b *batchError) err() error {
	if len(b.fields) == 0 {
		return nil
	}
	if b.conflict {
		return apierr.Conflict(apierr.CodeConflict, "some changes conflict with the current state", b.fields...)
	}
	return apierr.Invalid(b.fields...)
}

func (s *Service) applyChanges(ctx context.Context, in *ApplyChangesInput) (*ApplyChangesOutput, error) {
	sc, err := s.loadEnv(ctx, in.EnvParams)
	if err != nil {
		return nil, err
	}
	pk, err := s.projectKey(sc.project)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ApplyChangesOutput{Status: http.StatusOK}
	err = s.DB.Tx(ctx, func(q *gen.Queries, tx pgx.Tx) error {
		if err := q.LockEnvironment(ctx, sc.env.ID.String()); err != nil {
			return err
		}
		if sc.env.Protected {
			items, err := dryRun(ctx, tx, q, sc, "edit", nil, func(q *gen.Queries, w *writer) error {
				return s.applyBatch(ctx, q, sc, pk, w, in.Body.Changes)
			})
			if err != nil {
				return err
			}
			payload, err := json.Marshal(changePayload{Changes: in.Body.Changes})
			if err != nil {
				return err
			}
			ref, err := s.submit(ctx, q, sc, approvals.KindSecretChange, in.Body.Note, items, func(sub *approvals.Submission) {
				sub.Payload, sub.ProjectKey = payload, pk
			})
			if err != nil {
				return err
			}
			out.Status, out.Body.Approval, out.Body.Changed = http.StatusAccepted, &ref, len(items)
			return nil
		}
		w := newWriter(ctx, q, sc, sc.env, "edit", nil)
		if err := s.applyBatch(ctx, q, sc, pk, w, in.Body.Changes); err != nil {
			return err
		}
		out.Body.ChangesetID = w.changesetID.String()
		out.Body.Changed = w.count
		return nil
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if db.IsUniqueViolation(err, "secrets_live_key") {
		return nil, apierr.Conflict(apierr.CodeKeyExists, "a key with this name already exists")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.notifyChanges(ctx, sc)
	return out, nil
}

type planned struct {
	op   string
	cur  *keyState
	next keyState
}

func (s *Service) applyBatch(ctx context.Context, q *gen.Queries, sc *scope, pk crypto.Key, w *writer, changes []Change) error {
	live, err := q.ListLiveSecrets(ctx, sc.env.ID)
	if err != nil {
		return err
	}
	folders, err := q.ListFolders(ctx, sc.env.ID)
	if err != nil {
		return err
	}
	folderIDs := map[string]uuid.UUID{}
	for _, f := range folders {
		folderIDs[f.Path] = f.ID
	}
	byID := map[uuid.UUID]keyState{}
	liveIDs := make([]uuid.UUID, 0, len(live))
	for _, r := range live {
		byID[r.ID] = stateFromRow(secretRow(r))
		liveIDs = append(liveIDs, r.ID)
	}
	rotatedIDs, err := q.RotatedSecretIDs(ctx, liveIDs)
	if err != nil {
		return err
	}
	rotated := map[uuid.UUID]bool{}
	for _, id := range rotatedIDs {
		rotated[id] = true
	}
	paths, proj, env := sc.acc.Paths, sc.project.ID, sc.env.Name
	limit, err := fileSizeLimit(ctx, q, sc.acc.Org)
	if err != nil {
		return err
	}
	be := &batchError{}
	touched := map[uuid.UUID]bool{}
	var plan []planned

	for i, c := range changes {
		switch c.Op {
		case "create":
			if !policy.ValidFolderPath(c.Folder) {
				be.add(i, "folder", "invalid_path", "invalid folder path", false)
				continue
			}
			fid, ok := folderIDs[c.Folder]
			if !ok {
				be.add(i, "folder", apierr.CodeFolderNotFound, "folder not found", false)
				continue
			}
			if !policy.ValidKey(c.Key) {
				be.add(i, "key", "invalid_key", "letters, digits and underscores, not starting with a digit", false)
				continue
			}
			if !paths.UseKey(proj, env, c.Folder, c.Key, policy.ActionWrite) {
				be.add(i, "", apierr.CodeForbidden, "no write permission", false)
				continue
			}
			next := keyState{ID: uuid.NewV7(), FolderID: fid, Folder: c.Folder, Key: c.Key}
			if c.ValueType == "" {
				be.add(i, "value_type", "required", "value type required", false)
				continue
			}
			if field, code, msg := s.fillValue(ctx, q, sc, pk, &next, c, limit); code != "" {
				be.add(i, field, code, msg, false)
				continue
			}
			plan = append(plan, planned{op: "create", next: next})

		case "update", "delete":
			id, err := uuid.Parse(c.SecretID)
			if err != nil {
				be.add(i, "secret_id", "invalid", "invalid id", false)
				continue
			}
			cur, ok := byID[id]
			if !ok {
				be.add(i, "secret_id", apierr.CodeStale, "key no longer exists", true)
				continue
			}
			if touched[id] {
				be.add(i, "secret_id", "duplicate", "key changed twice in one batch", false)
				continue
			}
			touched[id] = true
			// Permission comes before the version check, so a member who may
			// not change the key learns nothing about its concurrent edits.
			if c.Op == "delete" && !paths.UseKey(proj, env, cur.Folder, cur.Key, policy.ActionDelete) {
				be.add(i, "", apierr.CodeForbidden, "no delete permission", false)
				continue
			}
			if c.Op != "delete" && !paths.UseKey(proj, env, cur.Folder, cur.Key, policy.ActionWrite) {
				be.add(i, "", apierr.CodeForbidden, "no write permission", false)
				continue
			}
			if rotated[id] {
				be.add(i, "secret_id", apierr.CodeSecretRotated, "automatic rotation is on for this key", false)
				continue
			}
			if int(cur.Version) != c.ExpectedVersion {
				be.add(i, "expected_version", apierr.CodeStale, "key changed since it was loaded", true)
				continue
			}
			if c.Op == "delete" {
				next := cur
				next.Deleted = true
				plan = append(plan, planned{op: "delete", cur: &cur, next: next})
				continue
			}
			next := cur
			if c.Key != "" && c.Key != cur.Key {
				if !policy.ValidKey(c.Key) {
					be.add(i, "key", "invalid_key", "letters, digits and underscores, not starting with a digit", false)
					continue
				}
				if !paths.UseKey(proj, env, cur.Folder, c.Key, policy.ActionWrite) {
					be.add(i, "key", apierr.CodeForbidden, "no write permission for the new name", false)
					continue
				}
				next.Key = c.Key
			}
			switch {
			case c.Localize:
				if cur.RefSecretID == nil && cur.RefLabel == nil {
					be.add(i, "localize", apierr.CodeRefInvalid, "value is not a reference", false)
					continue
				}
				val, err := s.readSource(ctx, q, sc.acc.Org.ID, cur.RefSecretID)
				if err != nil {
					var prob *apierr.Problem
					if errors.As(err, &prob) {
						be.add(i, "localize", prob.Code, prob.Detail, false)
						continue
					}
					return err
				}
				next.ValueType, next.FileName, next.Size = val.valueType, val.fileName, int32(len(val.plain))
				next.RefSecretID, next.RefLabel = nil, nil
				next.Ciphertext, next.DataKey = encryptValue(pk, next.ID, val.plain)
			case c.ValueType == "":
				// Keep the value: copy the current version's content.
				v, err := q.GetSecretVersion(ctx, gen.GetSecretVersionParams{SecretID: cur.ID, Version: cur.Version})
				if err != nil {
					return err
				}
				next.Ciphertext, next.DataKey = v.Ciphertext, v.DataKey
			default:
				if field, code, msg := s.fillValue(ctx, q, sc, pk, &next, c, limit); code != "" {
					be.add(i, field, code, msg, false)
					continue
				}
			}
			plan = append(plan, planned{op: "update", cur: &cur, next: next})

		default:
			be.add(i, "op", "invalid", "unknown operation", false)
		}
	}
	if err := be.err(); err != nil {
		return err
	}

	// Names must stay unique per folder after the whole batch.
	final := map[string]int{} // folder\x00key -> change index or -1 for untouched keys
	for id, st := range byID {
		if !touched[id] {
			final[st.Folder+"\x00"+st.Key] = -1
		}
	}
	for i, p := range plan {
		if p.next.Deleted {
			continue
		}
		k := p.next.Folder + "\x00" + p.next.Key
		if _, dup := final[k]; dup {
			be.add(indexOf(changes, p, i), "key", apierr.CodeKeyExists, "a key with this name already exists", true)
			continue
		}
		final[k] = i
	}
	if err := be.err(); err != nil {
		return err
	}

	// Deletes and renames first, so that freed names can be reused in the same batch.
	for _, order := range []string{"delete", "update", "create"} {
		for _, p := range plan {
			if p.op != order {
				continue
			}
			if err := w.write(p.op, p.cur, p.next); err != nil {
				return err
			}
		}
	}
	if w.count == 0 {
		return apierr.New(http.StatusUnprocessableEntity, apierr.CodeNothingToApply, "no changes")
	}
	return nil
}

// indexOf maps a plan entry back to its change index for error locations.
func indexOf(changes []Change, p planned, fallback int) int {
	for i, c := range changes {
		if (c.Op == "create" && p.cur == nil && c.Folder == p.next.Folder && c.Key == p.next.Key) ||
			(p.cur != nil && c.SecretID == p.cur.ID.String()) {
			return i
		}
	}
	return fallback
}

// fillValue sets the value fields of next from c. It returns a field, code and
// message when the value is invalid.
func (s *Service) fillValue(ctx context.Context, q *gen.Queries, sc *scope, pk crypto.Key, next *keyState, c Change, limit int) (string, string, string) {
	next.RefSecretID, next.RefLabel, next.FileName = nil, nil, nil
	switch {
	case c.RefSecretID != "" || (c.ValueType == TypeText && refPattern.MatchString(c.Value)):
		src, label, code, msg := s.resolveRef(ctx, q, sc, next.ID, c)
		if code != "" {
			return "value", code, msg
		}
		next.ValueType, next.RefSecretID, next.RefLabel, next.Size = TypeText, &src, &label, 0
		next.Ciphertext, next.DataKey = nil, nil
	case c.ValueType == TypeText || c.ValueType == TypeMultiline:
		if len(c.Value) > MaxTextSize {
			return "value", "value_too_large", fmt.Sprintf("at most %d bytes", MaxTextSize)
		}
		if !utf8.ValidString(c.Value) {
			return "value", "invalid_value", "value must be UTF-8 text"
		}
		if c.ValueType == TypeText && strings.ContainsAny(c.Value, "\r\n") {
			return "value", "invalid_value", "single-line value contains a line break"
		}
		next.ValueType, next.Size = c.ValueType, int32(len(c.Value))
		next.Ciphertext, next.DataKey = encryptValue(pk, next.ID, []byte(c.Value))
	case c.ValueType == TypeFile:
		if len(c.File) > limit {
			return "file", apierr.CodeFileTooLarge, fmt.Sprintf("at most %d bytes", limit)
		}
		name := strings.TrimSpace(c.FileName)
		if name == "" || len(name) > 255 || strings.ContainsAny(name, "/\\") {
			return "file_name", "invalid_file_name", "a file name without path separators is required"
		}
		next.ValueType, next.Size, next.FileName = TypeFile, int32(len(c.File)), &name
		next.Ciphertext, next.DataKey = encryptValue(pk, next.ID, c.File)
	default:
		return "value_type", "invalid", "unknown value type"
	}
	return "", "", ""
}

// resolveRef finds the source of a reference and checks that it can be referenced.
func (s *Service) resolveRef(ctx context.Context, q *gen.Queries, sc *scope, target uuid.UUID, c Change) (uuid.UUID, string, string, string) {
	var srcID uuid.UUID
	if c.RefSecretID != "" {
		id, err := uuid.Parse(c.RefSecretID)
		if err != nil {
			return srcID, "", apierr.CodeRefInvalid, "invalid source id"
		}
		srcID = id
	} else {
		m := refPattern.FindStringSubmatch(c.Value)
		proj, err := q.GetProjectByName(ctx, gen.GetProjectByNameParams{OrgID: sc.acc.Org.ID, Name: m[1]})
		if err != nil {
			return srcID, "", apierr.CodeRefInvalid, "source project not found"
		}
		env, err := q.GetEnvironment(ctx, gen.GetEnvironmentParams{ProjectID: proj.ID, Name: m[2]})
		if err != nil {
			return srcID, "", apierr.CodeRefInvalid, "source environment not found"
		}
		found, err := q.FindLiveSecretsByKey(ctx, gen.FindLiveSecretsByKeyParams{EnvironmentID: env.ID, Key: m[3]})
		if err != nil || len(found) == 0 {
			return srcID, "", apierr.CodeRefInvalid, "source key not found"
		}
		if len(found) > 1 {
			return srcID, "", apierr.CodeRefAmbiguous, "the key exists in several folders of the source environment"
		}
		srcID = found[0].ID
	}
	loc, err := q.ResolveSecretLocation(ctx, srcID)
	if err != nil || loc.OrgID != sc.acc.Org.ID || loc.DeletedAt != nil {
		return srcID, "", apierr.CodeRefInvalid, "source key not found"
	}
	if srcID == target {
		return srcID, "", apierr.CodeRefInvalid, "a key cannot reference itself"
	}
	if loc.RefSecretID != nil {
		return srcID, "", apierr.CodeRefIsReference, "the source value is itself a reference"
	}
	// A reference reads its source for as long as it exists: a single-use
	// grant on the source does not allow one.
	if !sc.acc.Paths.CanLasting(loc.ProjectID, loc.EnvironmentName, loc.FolderPath, loc.Key, policy.ActionRead) {
		return srcID, "", apierr.CodeRefNotReadable, "no read permission on the source key"
	}
	return srcID, loc.ProjectName + "." + loc.EnvironmentName + "." + loc.Key, "", ""
}

// plainValue is a decrypted value.
type plainValue struct {
	plain     []byte
	valueType string
	fileName  *string
}

// readSource decrypts the current value of a reference source.
func (s *Service) readSource(ctx context.Context, q *gen.Queries, org uuid.UUID, id *uuid.UUID) (plainValue, error) {
	src, err := sourceVersion(ctx, q, org, id)
	if err != nil {
		return plainValue{}, err
	}
	return s.decryptVersion(ctx, q, src.project, src.secret, src.version)
}

// sourceRef is one version of a reference source.
type sourceRef struct {
	project, secret uuid.UUID
	version         int32
}

// sourceVersion finds the current version of a reference source, failing
// with ref_invalid or ref_is_reference when it can no longer be read.
func sourceVersion(ctx context.Context, q *gen.Queries, org uuid.UUID, id *uuid.UUID) (sourceRef, error) {
	broken := apierr.Conflict(apierr.CodeRefInvalid, "source key was deleted")
	if id == nil {
		return sourceRef{}, broken
	}
	loc, err := q.ResolveSecretLocation(ctx, *id)
	if db.IsNotFound(err) || (err == nil && (loc.OrgID != org || loc.DeletedAt != nil)) {
		return sourceRef{}, broken
	}
	if err != nil {
		return sourceRef{}, err
	}
	if loc.RefSecretID != nil {
		return sourceRef{}, apierr.Conflict(apierr.CodeRefIsReference, "the source value is itself a reference")
	}
	src, err := q.GetSecret(ctx, *id)
	if err != nil {
		return sourceRef{}, err
	}
	return sourceRef{project: loc.ProjectID, secret: *id, version: src.Version}, nil
}

func (s *Service) decryptVersion(ctx context.Context, q *gen.Queries, projectID, id uuid.UUID, version int32) (plainValue, error) {
	proj, err := q.GetProjectByID(ctx, projectID)
	if err != nil {
		return plainValue{}, err
	}
	pk, err := s.projectKey(proj)
	if err != nil {
		return plainValue{}, err
	}
	return decryptWith(ctx, q, pk, id, version)
}

// decryptWith decrypts a version of a key of the project whose key is pk.
func decryptWith(ctx context.Context, q *gen.Queries, pk crypto.Key, id uuid.UUID, version int32) (plainValue, error) {
	v, err := q.GetSecretVersion(ctx, gen.GetSecretVersionParams{SecretID: id, Version: version})
	if err != nil {
		return plainValue{}, err
	}
	if v.Ciphertext == nil {
		return plainValue{valueType: v.ValueType, fileName: v.FileName}, nil
	}
	plain, err := decryptValue(pk, id, v.Ciphertext, v.DataKey)
	if err != nil {
		return plainValue{}, err
	}
	return plainValue{plain: plain, valueType: v.ValueType, fileName: v.FileName}, nil
}
