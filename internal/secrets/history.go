package secrets

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/approvals"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// HistoryInput pages through an environment's changes.
type HistoryInput struct {
	EnvParams
	Before time.Time `query:"before" doc:"Only changes made before this time"`
	Limit  int       `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

// HistoryEntry is one saved batch of changes.
type HistoryEntry struct {
	ID         string        `json:"id" format:"uuid"`
	Kind       string        `json:"kind" enum:"edit,rollback,secret_rollback,rotation" doc:"rotation: written by automatic rotation"`
	At         time.Time     `json:"at"`
	By         string        `json:"by"`
	RollbackTo *time.Time    `json:"rollback_to" doc:"Point in time an environment rollback restored"`
	Items      []HistoryItem `json:"items"`
	Hidden     int           `json:"hidden" doc:"Changed keys the caller cannot see"`
}

// HistoryItem is one key changed by a batch.
type HistoryItem struct {
	SecretID string `json:"secret_id" format:"uuid"`
	Folder   string `json:"folder"`
	Key      string `json:"key"`
	Op       string `json:"op" enum:"create,update,delete,rollback"`
	Version  int    `json:"version"`
}

// HistoryOutput lists changes newest first.
type HistoryOutput struct {
	Body struct {
		Entries []HistoryEntry `json:"entries"`
		More    bool           `json:"more" doc:"Older entries exist; pass the last entry's time as before"`
	}
}

func (s *Service) history(ctx context.Context, in *HistoryInput) (*HistoryOutput, error) {
	sc, err := s.loadEnv(ctx, in.EnvParams)
	if err != nil {
		return nil, err
	}
	var before *time.Time
	if !in.Before.IsZero() {
		before = &in.Before
	}
	sets, err := s.DB.ListChangesets(ctx, gen.ListChangesetsParams{EnvironmentID: sc.env.ID, BeforeTime: before, RowLimit: int32(in.Limit + 1)})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &HistoryOutput{}
	if len(sets) > in.Limit {
		sets = sets[:in.Limit]
		out.Body.More = true
	}
	ids := make([]uuid.UUID, len(sets))
	for i, c := range sets {
		ids[i] = c.ID
	}
	items, err := s.DB.ListChangesetItems(ctx, ids)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	byCS := map[uuid.UUID][]gen.ListChangesetItemsRow{}
	for _, it := range items {
		byCS[it.ChangesetID] = append(byCS[it.ChangesetID], it)
	}
	out.Body.Entries = make([]HistoryEntry, 0, len(sets))
	for _, c := range sets {
		e := HistoryEntry{ID: c.ID.String(), Kind: c.Kind, At: c.CreatedAt, By: c.ActorName, RollbackTo: c.RollbackTo, Items: []HistoryItem{}}
		for _, it := range byCS[c.ID] {
			if !sc.acc.Paths.Can(sc.project.ID, sc.env.Name, it.FolderPath, it.Key, policy.ActionList) {
				e.Hidden++
				continue
			}
			e.Items = append(e.Items, HistoryItem{SecretID: it.SecretID.String(), Folder: it.FolderPath, Key: it.Key, Op: it.Op, Version: int(it.Version)})
		}
		out.Body.Entries = append(out.Body.Entries, e)
	}
	return out, nil
}

// RollbackPreviewInput names a point in time.
type RollbackPreviewInput struct {
	EnvParams
	At time.Time `query:"at" required:"true" doc:"Point in time to restore"`
}

// RollbackChange is one key a rollback would change.
type RollbackChange struct {
	SecretID string `json:"secret_id,omitempty" format:"uuid" doc:"Empty for restore_folder"`
	Folder   string `json:"folder"`
	Key      string `json:"key" doc:"Empty for restore_folder"`
	Change   string `json:"change" enum:"restore,update,delete,restore_folder" doc:"restore brings back a deleted key; delete removes a key created later; restore_folder brings back a folder deleted later, empty ones included"`
}

// RollbackPreviewOutput lists what would change.
type RollbackPreviewOutput struct {
	Body struct {
		Changes []RollbackChange `json:"changes"`
	}
}

type rollbackStep struct {
	change string
	cur    keyState
	target *gen.SecretVersion
}

// planRollback compares the current state with the state at a point in time.
func planRollback(ctx context.Context, q *gen.Queries, env uuid.UUID, at time.Time) ([]rollbackStep, error) {
	all, err := q.ListAllSecretsInEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	past, err := q.ListVersionsAtTime(ctx, gen.ListVersionsAtTimeParams{EnvironmentID: env, AtTime: at})
	if err != nil {
		return nil, err
	}
	then := map[uuid.UUID]gen.SecretVersion{}
	for _, v := range past {
		then[v.SecretID] = v
	}
	var steps []rollbackStep
	for _, r := range all {
		cur := stateFromRow(secretRow(r))
		v, existed := then[r.ID]
		wantLive := existed && v.Op != "delete"
		switch {
		case !wantLive && !cur.Deleted:
			steps = append(steps, rollbackStep{change: "delete", cur: cur})
		case wantLive && cur.Deleted:
			steps = append(steps, rollbackStep{change: "restore", cur: cur, target: &v})
		case wantLive && cur.Version != v.Version:
			steps = append(steps, rollbackStep{change: "update", cur: cur, target: &v})
		}
	}
	return steps, nil
}

func (s *Service) previewRollback(ctx context.Context, in *RollbackPreviewInput) (*RollbackPreviewOutput, error) {
	sc, err := s.loadEnv(ctx, in.EnvParams)
	if err != nil {
		return nil, err
	}
	if !sc.acc.Paths.CanEnvironment(sc.project.ID, sc.env.Name, policy.ActionRollback) {
		return nil, apierr.Forbidden()
	}
	steps, err := planRollback(ctx, s.DB.Queries, sc.env.ID, in.At)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	folders, err := s.DB.ListFoldersDeletedSince(ctx, gen.ListFoldersDeletedSinceParams{EnvironmentID: sc.env.ID, AtTime: in.At})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &RollbackPreviewOutput{}
	out.Body.Changes = make([]RollbackChange, 0, len(folders)+len(steps))
	for _, f := range folders {
		out.Body.Changes = append(out.Body.Changes, RollbackChange{Folder: f, Change: "restore_folder"})
	}
	for _, st := range steps {
		key := st.cur.Key
		if st.target != nil {
			key = st.target.Key
		}
		out.Body.Changes = append(out.Body.Changes, RollbackChange{SecretID: st.cur.ID.String(), Folder: st.cur.Folder, Key: key, Change: st.change})
	}
	return out, nil
}

// RollbackEnvironmentInput restores an environment.
type RollbackEnvironmentInput struct {
	EnvParams
	Body struct {
		At   time.Time `json:"at" doc:"Point in time to restore"`
		Note string    `json:"note,omitempty" maxLength:"500" doc:"Why; shown to approvers of a protected environment"`
	}
}

// RollbackEnvironmentOutput reports the result, or, in a protected
// environment, the approval request that holds the rollback (202).
type RollbackEnvironmentOutput struct {
	Status int
	Body   struct {
		ChangesetID *string                `json:"changeset_id" format:"uuid"`
		Changed     int                    `json:"changed"`
		Approval    *approvals.ApprovalRef `json:"approval,omitempty"`
	}
}

// rollbackEnv restores the environment of sc to at inside q's transaction.
// The writer's changeset is empty when nothing differs.
func rollbackEnv(ctx context.Context, q *gen.Queries, sc *scope, w *writer, at time.Time) error {
	if !sc.acc.Paths.CanEnvironment(sc.project.ID, sc.env.Name, policy.ActionRollback) {
		return apierr.Forbidden()
	}
	steps, err := planRollback(ctx, q, sc.env.ID, at)
	if err != nil {
		return err
	}
	// Folders deleted after at come back, empty ones too; keys restored
	// below would bring back only the folders that hold them.
	folders, err := q.ListFoldersDeletedSince(ctx, gen.ListFoldersDeletedSinceParams{EnvironmentID: sc.env.ID, AtTime: at})
	if err != nil {
		return err
	}
	for _, f := range folders {
		if _, err := q.EnsureFolder(ctx, gen.EnsureFolderParams{ID: uuid.NewV7(), EnvironmentID: sc.env.ID, Path: f}); err != nil {
			return err
		}
	}
	w.folders += len(folders)
	if len(steps) == 0 {
		if len(folders) > 0 {
			return audit.Record(ctx, q, audit.Event{
				OrgID: &sc.acc.Org.ID, Action: audit.ActionEnvRollback, ResourceType: "environment",
				Resource: sc.project.Name + "/" + sc.env.Name, Detail: map[string]any{"at": at, "changed": 0, "folders": folders},
			})
		}
		return nil
	}
	w.auditEach = false
	// Deletes first, so that names freed by keys created later can be reused.
	for _, st := range steps {
		if st.change != "delete" {
			continue
		}
		next := st.cur
		next.Deleted = true
		cur := st.cur
		if err := w.write("delete", &cur, next); err != nil {
			return err
		}
	}
	for _, st := range steps {
		if st.change == "delete" {
			continue
		}
		cur := st.cur
		next, err := restoreState(ctx, q, sc, cur, *st.target)
		if err != nil {
			return err
		}
		if err := w.write("rollback", &cur, next); err != nil {
			return err
		}
	}
	return audit.Record(ctx, q, audit.Event{
		OrgID: &sc.acc.Org.ID, Action: audit.ActionEnvRollback, ResourceType: "environment",
		Resource: sc.project.Name + "/" + sc.env.Name, Detail: map[string]any{"at": at, "changed": w.count, "folders": folders},
	})
}

func (s *Service) rollbackEnvironment(ctx context.Context, in *RollbackEnvironmentInput) (*RollbackEnvironmentOutput, error) {
	sc, err := s.loadEnv(ctx, in.EnvParams)
	if err != nil {
		return nil, err
	}
	if !sc.acc.Paths.CanEnvironment(sc.project.ID, sc.env.Name, policy.ActionRollback) {
		return nil, apierr.Forbidden()
	}
	if in.Body.At.After(time.Now()) {
		return nil, apierr.Invalid(apierr.Field("body.at", "invalid_time", "time is in the future"))
	}
	at := in.Body.At
	out := &RollbackEnvironmentOutput{Status: http.StatusOK}
	err = s.DB.Tx(ctx, func(q *gen.Queries, tx pgx.Tx) error {
		if err := q.LockEnvironment(ctx, sc.env.ID.String()); err != nil {
			return err
		}
		if sc.env.Protected {
			items, err := dryRun(ctx, tx, q, sc, "rollback", &at, func(q *gen.Queries, w *writer) error {
				return rollbackEnv(ctx, q, sc, w, at)
			})
			if err != nil {
				return err
			}
			if len(items) == 0 {
				// Nothing to approve: only folders, if any, come back.
				w := newWriter(ctx, q, sc, sc.env, "rollback", &at)
				if err := rollbackEnv(ctx, q, sc, w, at); err != nil {
					return err
				}
				out.Body.Changed = w.folders
				return nil
			}
			base, err := latestChangeset(ctx, q, sc.env.ID)
			if err != nil {
				return err
			}
			ref, err := s.submit(ctx, q, sc, approvals.KindEnvRollback, in.Body.Note, items, func(sub *approvals.Submission) {
				sub.Summary = map[string]any{"at": at}
				sub.BaseChangeset = base
			})
			if err != nil {
				return err
			}
			out.Status, out.Body.Approval, out.Body.Changed = http.StatusAccepted, &ref, len(items)
			return nil
		}
		w := newWriter(ctx, q, sc, sc.env, "rollback", &at)
		if err := rollbackEnv(ctx, q, sc, w, at); err != nil {
			return err
		}
		if w.started {
			out.Body.ChangesetID = ptr(w.changesetID.String())
		}
		out.Body.Changed = w.count + w.folders
		return nil
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if db.IsUniqueViolation(err, "secrets_live_key") {
		return nil, apierr.Conflict(apierr.CodeKeyExists, "a restored key name is in use")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.notifyChanges(ctx, sc)
	return out, nil
}
