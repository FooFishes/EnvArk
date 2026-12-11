package backup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// ErrAlreadyInitialized means the database already holds an instance.
var ErrAlreadyInitialized = errors.New("backup: instance already initialized")

const stageTable = "envark_restore_stage"

// ImportOptions describe a restore.
type ImportOptions struct {
	Header Header
	Body   *Body
	// SourceRoot is the root key of the instance the snapshot came from,
	// returned by Reader.Unlock.
	SourceRoot crypto.Key
	// Kit is the recovery kit; its code keeps working after the restore.
	Kit Kit
	// TargetRoot is the root key this server runs with. When it differs from
	// SourceRoot, every key the root key wraps is wrapped again.
	TargetRoot crypto.Key
	Migrations []Migration
	// Progress, when set, is called as rows are written.
	Progress func(written int64)
}

// ImportResult summarizes a restore.
type ImportResult struct {
	FromSchema int64
	ToSchema   int64
	Rows       int64
	Rewrapped  bool
}

// Import writes a snapshot into the database of an uninitialized instance in
// one transaction: either everything is restored or nothing is.
func Import(ctx context.Context, db interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}, opts ImportOptions) (ImportResult, error) {
	res := ImportResult{FromSchema: opts.Header.SchemaVersion}
	tx, err := db.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Setup and other restores wait until this one ends.
	if _, err := tx.Exec(ctx, `lock table instance in access exclusive mode`); err != nil {
		return res, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from instance)`).Scan(&exists); err != nil {
		return res, err
	}
	if exists {
		return res, ErrAlreadyInitialized
	}
	if res.ToSchema, err = schemaVersion(ctx, tx); err != nil {
		return res, err
	}
	if opts.Header.SchemaVersion > res.ToSchema {
		return res, ErrSnapshotTooNew
	}
	tables, err := loadTables(ctx, tx)
	if err != nil {
		return res, err
	}
	byName := map[string]tableMeta{}
	for _, t := range tables {
		byName[t.Name] = t
	}
	if _, err := tx.Exec(ctx, `create temp table `+stageTable+` (doc jsonb not null) on commit drop`); err != nil {
		return res, err
	}

	up := newUpgrader(opts.Header.SchemaVersion, res.ToSchema, opts.Migrations)
	for {
		rec, err := opts.Body.Next()
		if err != nil {
			return res, err
		}
		if rec.Kind == 'E' {
			break
		}
		if rec.Kind != 'T' {
			return res, fmt.Errorf("%w: row outside a table", ErrSnapshotCorrupt)
		}
		done := res.Rows
		progress := func(n int64) {
			if opts.Progress != nil {
				opts.Progress(done + n)
			}
		}
		n, err := importTable(ctx, tx, opts.Body, up, rec.Section, byName, progress)
		res.Rows += n
		if err != nil {
			return res, err
		}
	}

	if !opts.SourceRoot.Equal(opts.TargetRoot) {
		if err := rewrapRootKeys(ctx, tx, opts.SourceRoot, opts.TargetRoot, opts.Kit.Recovery); err != nil {
			return res, fmt.Errorf("wrap keys with this server's root key: %w", err)
		}
		res.Rewrapped = true
	}
	if err := resetSequences(ctx, tx); err != nil {
		return res, err
	}
	if err := recordRestore(ctx, tx, opts.Header, res); err != nil {
		return res, err
	}
	return res, tx.Commit(ctx)
}

// importTable stages the rows of one table and inserts them in one
// statement, so rows may reference rows of the same table in any order.
func importTable(ctx context.Context, tx pgx.Tx, body *Body, up upgrader, sec Section, byName map[string]tableMeta, progress func(int64)) (int64, error) {
	sec = up.section(sec)
	var written int64
	var meta tableMeta
	if sec.Name != "" {
		var ok bool
		meta, ok = byName[sec.Name]
		if !ok && !slices.Contains(excludedTables, sec.Name) {
			return 0, fmt.Errorf("%w: table %s", ErrIncompatibleSchema, sec.Name)
		}
		for _, c := range sec.Columns {
			if ok && !slices.Contains(meta.Columns, c) {
				return 0, fmt.Errorf("%w: column %s.%s", ErrIncompatibleSchema, sec.Name, c)
			}
		}
		if !ok {
			sec.Name = ""
		}
	}
	// PostgreSQL answers a COPY that the client aborts with an error of its
	// own; readErr keeps why reading the snapshot failed.
	var readErr error
	src := pgx.CopyFromFunc(func() ([]any, error) {
		for {
			rec, err := body.Peek()
			if err != nil {
				readErr = err
				return nil, err
			}
			if rec.Kind != 'R' {
				return nil, nil
			}
			_, _ = body.Next()
			if sec.Name == "" {
				continue
			}
			row, keep, err := up.row(sec.Name, rec.Row)
			if err != nil {
				readErr = fmt.Errorf("upgrade %s row: %w", sec.Name, err)
				return nil, readErr
			}
			if !keep {
				continue
			}
			written++
			if written%500 == 0 {
				progress(written)
			}
			return []any{string(row)}, nil
		}
	})
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{stageTable}, []string{"doc"}, src); err != nil {
		if readErr != nil {
			return written, readErr
		}
		return written, err
	}
	progress(written)
	if sec.Name == "" || written == 0 {
		_, err := tx.Exec(ctx, `truncate `+stageTable)
		return written, err
	}
	var cols, sel []string
	for _, c := range meta.Columns {
		if slices.Contains(sec.Columns, c) {
			cols = append(cols, ident(c))
			sel = append(sel, "r."+ident(c))
		}
	}
	overriding := ""
	if meta.Identity {
		overriding = " overriding system value"
	}
	t := ident(sec.Name)
	q := `insert into ` + t + ` (` + strings.Join(cols, ", ") + `)` + overriding +
		` select ` + strings.Join(sel, ", ") + ` from ` + stageTable + ` s, jsonb_populate_record(null::` + t + `, s.doc) r`
	if _, err := tx.Exec(ctx, q); err != nil {
		return written, fmt.Errorf("restore %s: %w", sec.Name, err)
	}
	_, err := tx.Exec(ctx, `truncate `+stageTable)
	return written, err
}

// rewrapRootKeys moves every key the old root key wrapped under the root key
// of this server. The instance keeps its fingerprint, and the recovery code
// of the kit now escrows the new root key, so the same kit keeps working.
func rewrapRootKeys(ctx context.Context, tx pgx.Tx, from, to, recovery crypto.Key) error {
	old, cur := seal.NewKeyring(from), seal.NewKeyring(to)
	var wrapped []byte
	if err := tx.QueryRow(ctx, `select system_key from instance where singleton`).Scan(&wrapped); err != nil {
		return err
	}
	sys, err := old.UnwrapSystemKey(wrapped)
	if err != nil {
		return fmt.Errorf("system key: %w", err)
	}
	if wrapped, err = cur.WrapSystemKey(sys); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update instance set system_key = $1, root_key_check = $2, root_key_escrow = $3 where singleton`,
		wrapped, seal.CheckValue(to), crypto.Seal(recovery, to[:], instance.EscrowAAD)); err != nil {
		return err
	}
	if err := rewrapTable(ctx, tx, "orgs", old.UnwrapOrgKey, cur.WrapOrgKey); err != nil {
		return err
	}
	return rewrapTable(ctx, tx, "projects", old.UnwrapProjectKey, cur.WrapProjectKey)
}

func rewrapTable(ctx context.Context, tx pgx.Tx, table string,
	unwrap func(uuid.UUID, []byte) (crypto.Key, error), wrap func(uuid.UUID, crypto.Key) ([]byte, error),
) error {
	rows, err := tx.Query(ctx, `select id, master_key from `+ident(table))
	if err != nil {
		return err
	}
	type item struct {
		id  uuid.UUID
		key []byte
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (item, error) {
		var it item
		err := r.Scan(&it.id, &it.key)
		return it, err
	})
	if err != nil {
		return err
	}
	for _, it := range items {
		k, err := unwrap(it.id, it.key)
		if err != nil {
			return fmt.Errorf("%s %s: %w", table, it.id, err)
		}
		w, err := wrap(it.id, k)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update `+ident(table)+` set master_key = $1 where id = $2`, w, it.id); err != nil {
			return err
		}
	}
	return nil
}

// resetSequences moves every serial or identity sequence past the restored values.
func resetSequences(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `
select c.relname, a.attname, pg_get_serial_sequence(quote_ident(c.relname), a.attname)
from pg_class c
join pg_namespace n on n.oid = c.relnamespace
join pg_attribute a on a.attrelid = c.oid
where n.nspname = current_schema() and c.relkind = 'r'
  and a.attnum > 0 and not a.attisdropped
  and pg_get_serial_sequence(quote_ident(c.relname), a.attname) is not null`)
	if err != nil {
		return err
	}
	type seq struct{ table, column, name string }
	seqs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (seq, error) {
		var s seq
		err := r.Scan(&s.table, &s.column, &s.name)
		return s, err
	})
	if err != nil {
		return err
	}
	for _, s := range seqs {
		if slices.Contains(excludedTables, s.table) {
			continue
		}
		q := `select setval($1, coalesce((select max(` + ident(s.column) + `) from ` + ident(s.table) + `), 0) + 1, false)`
		if _, err := tx.Exec(ctx, q, s.name); err != nil {
			return err
		}
	}
	return nil
}

// recordRestore writes the restore to the instance audit log and to the
// audit log of every organization.
func recordRestore(ctx context.Context, tx pgx.Tx, h Header, res ImportResult) error {
	rows, err := tx.Query(ctx, `select id from orgs`)
	if err != nil {
		return err
	}
	orgs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	q := gen.New(tx)
	record := func(org *uuid.UUID) error {
		return audit.Record(ctx, q, audit.Event{
			OrgID: org, Action: audit.ActionInstanceRestore, ResourceType: "instance", Resource: h.Fingerprint,
			Detail: map[string]any{
				"snapshot_created_at": h.CreatedAt, "source_version": h.ServerVersion,
				"schema_from": res.FromSchema, "schema_to": res.ToSchema, "rows": res.Rows,
			},
		})
	}
	if err := record(nil); err != nil {
		return err
	}
	for _, org := range orgs {
		if err := record(&org); err != nil {
			return err
		}
	}
	return nil
}
