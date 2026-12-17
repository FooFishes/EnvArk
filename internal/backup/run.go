package backup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/seal"
)

type pgxTx = pgx.Tx

// Interval is the time between scheduled snapshots.
const Interval = 24 * time.Hour

const (
	// tickEvery is how often the scheduler checks whether a snapshot is due.
	tickEvery = time.Minute
	// advisoryLock keeps one snapshot at a time across server processes.
	advisoryLock int64 = 0x456e76417262_01
	// pushTimeout bounds pushing one snapshot to one target.
	pushTimeout = 2 * time.Hour
)

// Origins of a snapshot.
const (
	OriginSchedule = "schedule"
	OriginManual   = "manual"
)

// Statuses of a snapshot.
const (
	StatusRunning = "running"
	StatusSuccess = "success"
	StatusFailure = "failure"
)

// Failure codes of a snapshot besides the target reasons.
const (
	ReasonSnapshotFailed = "snapshot_failed"
	ReasonInterrupted    = "interrupted"
)

// interruptedDetail is the detail of a snapshot that the server stopping cut short.
const interruptedDetail = "server stopped before the snapshot finished"

var (
	errRunning  = errors.New("backup: a snapshot is being taken")
	errNoTarget = errors.New("backup: no storage target")
)

// Start runs the scheduler until ctx ends. Call it once, before serving.
func (s *Service) Start(ctx context.Context) {
	s.base = ctx
	go s.loop(ctx)
}

func (s *Service) loop(ctx context.Context) {
	every := s.TickEvery
	if every <= 0 {
		every = tickEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) tick(ctx context.Context) {
	s.failInterrupted(ctx)
	// A snapshot needs the root key: while the server is sealed nothing is
	// taken, and a snapshot that came due meanwhile is taken at the first
	// check after unsealing.
	if s.Keys.Sealed() {
		return
	}
	next, err := s.nextAt(ctx)
	if err != nil {
		s.Log.ErrorContext(ctx, "backup schedule", "err", err)
		return
	}
	if next == nil || s.now().Before(*next) {
		return
	}
	r, err := s.begin(ctx, OriginSchedule)
	if errors.Is(err, errRunning) || errors.Is(err, errNoTarget) {
		return
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "start scheduled snapshot", "err", err)
		return
	}
	s.execute(ctx, r)
}

// nextAt is when the next scheduled snapshot is due: one interval after the
// last scheduled one, or after the first storage target was added. Nil
// without storage targets.
func (s *Service) nextAt(ctx context.Context) (*time.Time, error) {
	first, err := s.DB.EarliestBackupTarget(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	base := first
	last, err := s.DB.LastScheduledBackup(ctx)
	switch {
	case err == nil:
		base = last
	case !db.IsNotFound(err):
		return nil, err
	}
	next := base.Add(Interval)
	return &next, nil
}

// failInterrupted marks snapshots left running by a stopped server as failed.
// A running snapshot holds the snapshot lock until it is recorded, so
// running records found while no process holds the lock were left by a
// server that stopped, this one or another replica.
func (s *Service) failInterrupted(ctx context.Context) {
	if n, err := s.DB.CountRunningBackupSnapshots(ctx); err != nil || n == 0 {
		return
	}
	conn, ok, err := s.lock(ctx)
	if err != nil {
		s.Log.ErrorContext(ctx, "backup lock", "err", err)
		return
	}
	if !ok {
		return
	}
	defer unlock(conn)
	if n, err := gen.New(conn).FailRunningBackupSnapshots(ctx); err != nil {
		s.Log.ErrorContext(ctx, "fail interrupted snapshots", "err", err)
	} else if n > 0 {
		s.Log.WarnContext(ctx, "snapshots interrupted by a restart marked failed", "count", n)
	}
}

func (s *Service) lock(ctx context.Context) (*pgxpool.Conn, bool, error) {
	conn, err := s.DB.Pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	var ok bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, advisoryLock).Scan(&ok); err != nil {
		conn.Release()
		return nil, false, err
	}
	if !ok {
		conn.Release()
		return nil, false, nil
	}
	return conn, true, nil
}

func unlock(conn *pgxpool.Conn) {
	_, _ = conn.Exec(context.Background(), `select pg_advisory_unlock($1)`, advisoryLock)
	conn.Release()
}

// run is a snapshot being taken for every storage target.
type run struct {
	id        uuid.UUID
	origin    string
	started   time.Time
	publicKey string
	// retention is how many snapshots each target keeps.
	retention int
	// tag names this instance's snapshot files.
	tag     string
	targets []gen.BackupTarget
	rows    []uuid.UUID
	conn    *pgxpool.Conn
}

// begin takes the snapshot lock and records one running snapshot per target.
func (s *Service) begin(ctx context.Context, origin string) (*run, error) {
	conn, ok, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errRunning
	}
	r := &run{id: uuid.NewV7(), origin: origin, started: s.now(), conn: conn}
	q := gen.New(conn)
	if n, err := q.FailRunningBackupSnapshots(ctx); err != nil {
		unlock(conn)
		return nil, err
	} else if n > 0 {
		s.Log.WarnContext(ctx, "snapshots interrupted by a stopped server marked failed", "count", n)
	}
	if r.targets, err = q.ListBackupTargets(ctx); err != nil || len(r.targets) == 0 {
		unlock(conn)
		if err == nil {
			err = errNoTarget
		}
		return nil, err
	}
	st, err := q.GetBackupSettings(ctx)
	if err != nil && !db.IsNotFound(err) {
		unlock(conn)
		return nil, err
	}
	if st.PublicKey != nil {
		r.publicKey = *st.PublicKey
	}
	r.retention = retentionOf(st.Retention)
	inst, err := q.GetInstance(ctx)
	if err != nil {
		unlock(conn)
		return nil, err
	}
	r.tag = inst.SnapshotTag
	for _, t := range r.targets {
		id := uuid.NewV7()
		tid := t.ID
		if err := q.InsertBackupSnapshot(ctx, gen.InsertBackupSnapshotParams{
			ID: id, RunID: r.id, Origin: origin, TargetID: &tid, TargetName: t.Name, TargetKind: t.Kind,
			StartedAt: r.started, Encrypted: r.publicKey != "",
		}); err != nil {
			unlock(conn)
			return nil, err
		}
		r.rows = append(r.rows, id)
	}
	return r, nil
}

// ObjectName is the file name of a snapshot the instance tagged tag took at t.
func ObjectName(t time.Time, tag string, encrypted bool) string {
	name := snapshotPrefix + t.UTC().Format(stampLayout) + "-" + tag + ".snap"
	if encrypted {
		name += ".age"
	}
	return name
}

// execute writes the snapshot once, pushes it to every target and records
// the results. Scheduled and manual runs alike go to the instance audit log,
// not to the log of the organization a manual run was started from.
func (s *Service) execute(ctx context.Context, r *run) {
	defer unlock(r.conn)
	name := ObjectName(r.started, r.tag, r.publicKey != "")
	results := make([]delivery, len(r.targets))
	f, size, err := s.writeSnapshot(ctx, r)
	if f != nil {
		defer func() {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}()
	}
	if errors.Is(err, seal.ErrSealed) {
		// The server was sealed meanwhile: the snapshot is not taken and not
		// recorded, and a scheduled one is taken again after unsealing.
		s.Log.WarnContext(ctx, "the server is sealed: snapshot not taken", "origin", r.origin)
		if err := s.DB.DeleteBackupRun(context.WithoutCancel(ctx), r.id); err != nil {
			s.Log.ErrorContext(ctx, "drop the records of a snapshot not taken", "err", err)
		}
		return
	}
	var failed, pushed, pruneFailed []string
	pruned := map[string]int{}
	// finish records one target's result as soon as it is known, so that a
	// server stopping later leaves the targets already pushed as succeeded.
	finish := func(i int) {
		t := r.targets[i]
		p := gen.FinishBackupSnapshotParams{ID: r.rows[i], Status: StatusSuccess, Object: &name}
		now := s.now()
		p.FinishedAt = &now
		if e := results[i].err; e != nil {
			code, detail := ReasonOf(e), e.Error()
			switch {
			case ctx.Err() != nil:
				// The server is stopping; the same reason as a run found
				// unfinished at the next start.
				code, detail = ReasonInterrupted, interruptedDetail
			case err != nil:
				code = ReasonSnapshotFailed
			}
			p.Status, p.ErrorCode, p.ErrorDetail = StatusFailure, &code, &detail
			failed = append(failed, t.Name)
			s.Log.ErrorContext(ctx, "push snapshot", "target", t.Name, "reason", code, "err", e)
		} else {
			sz := results[i].size
			p.Size = &sz
			pushed = append(pushed, t.Name)
			if e := results[i].pruneErr; e != nil {
				code, detail := ReasonOf(e), e.Error()
				p.PruneErrorCode, p.PruneErrorDetail = &code, &detail
				pruneFailed = append(pruneFailed, t.Name)
				s.Log.WarnContext(ctx, "remove older snapshots", "target", t.Name, "reason", code, "err", e)
			}
			if rm := results[i].removed; len(rm) > 0 {
				pruned[t.Name] = len(rm)
				s.markPruned(ctx, t, rm)
			}
		}
		if err := s.DB.FinishBackupSnapshot(context.WithoutCancel(ctx), p); err != nil {
			s.Log.ErrorContext(ctx, "record snapshot", "err", err)
		}
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "take snapshot", "err", err)
		for i := range results {
			results[i].err = fmt.Errorf("%s: %w", ReasonSnapshotFailed, err)
			finish(i)
		}
	} else {
		for i, t := range r.targets {
			results[i] = s.push(ctx, t, name, f, size, r.retention)
			finish(i)
		}
	}
	detail := map[string]any{"origin": r.origin, "pushed": pushed, "failed": failed}
	if len(pruned) > 0 {
		detail["pruned"] = pruned
	}
	if len(pruneFailed) > 0 {
		detail["prune_failed"] = pruneFailed
	}
	ev := audit.Event{
		Action: audit.ActionBackupSnapshot, ResourceType: "backup", Resource: name,
		Detail: detail,
	}
	if len(failed) > 0 {
		ev.Result = audit.ResultFailure
	}
	audit.RecordBestEffort(context.WithoutCancel(ctx), s.DB.Queries, s.Log, ev)
}

// Attempts to take a snapshot with the root key the instance uses: a
// rotation committing meanwhile changes it.
const (
	exportAttempts = 3
	exportRetry    = 500 * time.Millisecond
)

// writeSnapshot exports the database to a temporary file, encrypted to the
// backup public key when one is set. The snapshot escrows and opens with
// one root key: when the root key this server holds is not the instance's,
// as right after a rotation, it tries again. A server still holding a key
// the instance replaced is sealed, and writeSnapshot returns seal.ErrSealed.
func (s *Service) writeSnapshot(ctx context.Context, r *run) (*os.File, int64, error) {
	for attempt := 1; ; attempt++ {
		root, err := s.Keys.Root()
		if err != nil {
			return nil, 0, err
		}
		f, size, err := s.exportTo(ctx, r, root)
		if !errors.Is(err, ErrRootKeyChanged) {
			return f, size, err
		}
		if f != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
		if attempt == exportAttempts {
			s.Keys.Reseal(root)
			s.Log.WarnContext(ctx, "the root key was rotated on another server: this server is sealed until it is unsealed with the new root key or restarted with it")
			return nil, 0, seal.ErrSealed
		}
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(exportRetry):
		}
	}
}

func (s *Service) exportTo(ctx context.Context, r *run, root crypto.Key) (*os.File, int64, error) {
	f, err := os.CreateTemp("", "envark-snapshot-*")
	if err != nil {
		return nil, 0, err
	}
	var w io.Writer = f
	var outer io.WriteCloser
	if r.publicKey != "" {
		if outer, err = EncryptTo(f, r.publicKey); err != nil {
			return f, 0, err
		}
		w = outer
	}
	bw := bufio.NewWriterSize(w, 256<<10)
	if _, err := Export(ctx, s.DB.Pool, bw, ExportOptions{Root: root, ServerVersion: s.Version, Now: r.started}); err != nil {
		return f, 0, err
	}
	if err := bw.Flush(); err != nil {
		return f, 0, err
	}
	if outer != nil {
		if err := outer.Close(); err != nil {
			return f, 0, err
		}
	}
	if err := f.Sync(); err != nil {
		return f, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		return f, 0, err
	}
	return f, fi.Size(), nil
}

// push sends the snapshot to one target, then removes the target's
// snapshots beyond keep.
func (s *Service) push(ctx context.Context, t gen.BackupTarget, name string, f *os.File, size int64, keep int) delivery {
	loc, secret, err := s.openTarget(ctx, t)
	if err != nil {
		return delivery{err: fail(ReasonWriteFailed, fmt.Errorf("read credential: %w", err))}
	}
	store, err := OpenStore(t.Kind, loc, secret)
	if err != nil {
		return delivery{err: fail(ReasonWriteFailed, err)}
	}
	return deliver(ctx, store, name, f, size, keep)
}

// markPruned records that retention removed these files from a target. The
// snapshot records stay.
func (s *Service) markPruned(ctx context.Context, t gen.BackupTarget, removed []string) {
	now := s.now()
	tid := t.ID
	if _, err := s.DB.MarkBackupSnapshotsPruned(context.WithoutCancel(ctx), gen.MarkBackupSnapshotsPrunedParams{
		PrunedAt: &now, TargetID: &tid, Objects: removed,
	}); err != nil {
		s.Log.ErrorContext(ctx, "record removed snapshots", "target", t.Name, "err", err)
	}
}
