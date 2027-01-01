package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// excludedTables never go into a snapshot: migration bookkeeping belongs to
// the database that runs them, the snapshot records describe the old
// instance's pushes, not data, and command-line logins and what users granted
// to agents are login state: after a restore everyone logs in again. Browser sessions live in Redis
// and are not part of the database at all. A restore skips these tables in
// snapshots that hold them.
var excludedTables = []string{"goose_db_version", "backup_snapshots", "cli_tokens",
	"agent_clients", "agent_grants", "agent_grant_projects", "agent_tokens"}

// ErrNotInitialized means there is nothing to snapshot yet.
var ErrNotInitialized = errors.New("backup: instance is not initialized")

// ErrRootKeyChanged means the root key given to Export is not the one the
// instance uses: a snapshot taken with it would not open with the escrow it
// carries.
var ErrRootKeyChanged = errors.New("backup: the root key is not the instance's")

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// tableMeta describes one table of the current schema.
type tableMeta struct {
	Name    string
	Columns []string
	// Identity reports a GENERATED ALWAYS identity column, which needs
	// OVERRIDING SYSTEM VALUE to insert the stored value.
	Identity bool
	deps     []string
}

// loadTables lists the ordinary tables of the current schema with their
// writable columns, ordered so that every table comes after the tables its
// foreign keys reference.
func loadTables(ctx context.Context, q querier) ([]tableMeta, error) {
	rows, err := q.Query(ctx, `
select c.relname, a.attname, a.attidentity = 'a'
from pg_class c
join pg_namespace n on n.oid = c.relnamespace
join pg_attribute a on a.attrelid = c.oid
where n.nspname = current_schema()
  and c.relkind in ('r', 'p') and not c.relispartition
  and a.attnum > 0 and not a.attisdropped and a.attgenerated = ''
order by c.relname, a.attnum`)
	if err != nil {
		return nil, err
	}
	byName := map[string]*tableMeta{}
	var names []string
	for rows.Next() {
		var table, column string
		var identity bool
		if err := rows.Scan(&table, &column, &identity); err != nil {
			rows.Close()
			return nil, err
		}
		if slices.Contains(excludedTables, table) {
			continue
		}
		t := byName[table]
		if t == nil {
			t = &tableMeta{Name: table}
			byName[table] = t
			names = append(names, table)
		}
		t.Columns = append(t.Columns, column)
		t.Identity = t.Identity || identity
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.Query(ctx, `
select c.relname, f.relname
from pg_constraint k
join pg_class c on c.oid = k.conrelid
join pg_class f on f.oid = k.confrelid
join pg_namespace n on n.oid = c.relnamespace
where k.contype = 'f' and n.nspname = current_schema()`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var table, ref string
		if err := rows.Scan(&table, &ref); err != nil {
			rows.Close()
			return nil, err
		}
		if t := byName[table]; t != nil && table != ref && byName[ref] != nil {
			t.deps = append(t.deps, ref)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	order, err := dependencyOrder(names, func(n string) []string { return byName[n].deps })
	if err != nil {
		return nil, err
	}
	out := make([]tableMeta, 0, len(order))
	for _, n := range order {
		out = append(out, *byName[n])
	}
	return out, nil
}

// dependencyOrder sorts names so that each comes after its dependencies,
// alphabetically among equals. Self references are allowed (restore inserts
// a table in one statement); cycles between tables are not.
func dependencyOrder(names []string, deps func(string) []string) ([]string, error) {
	sorted := slices.Sorted(slices.Values(names))
	done := map[string]bool{}
	var out []string
	for len(out) < len(sorted) {
		progressed := false
		for _, n := range sorted {
			if done[n] {
				continue
			}
			ready := true
			for _, d := range deps(n) {
				if d != n && !done[d] {
					ready = false
					break
				}
			}
			if ready {
				done[n] = true
				out = append(out, n)
				progressed = true
			}
		}
		if !progressed {
			return nil, errors.New("backup: foreign keys between tables form a cycle")
		}
	}
	return out, nil
}

func ident(name string) string { return pgx.Identifier{name}.Sanitize() }

// schemaVersion is the goose version of the database.
func schemaVersion(ctx context.Context, q querier) (int64, error) {
	var v int64
	err := q.QueryRow(ctx, `select coalesce(max(version_id), 0) from goose_db_version where is_applied`).Scan(&v)
	return v, err
}

// ExportOptions describe the snapshot being written.
type ExportOptions struct {
	Root          crypto.Key
	ServerVersion string
	Now           time.Time
}

// Export writes a snapshot of the database to dst from one consistent,
// read-only transaction.
func Export(ctx context.Context, db interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}, dst io.Writer, opts ExportOptions) (Header, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Header{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	h := Header{ServerVersion: opts.ServerVersion, CreatedAt: opts.Now.UTC()}
	if h.SchemaVersion, err = schemaVersion(ctx, tx); err != nil {
		return Header{}, fmt.Errorf("read schema version: %w", err)
	}
	err = tx.QueryRow(ctx, `select fingerprint, root_key_escrow, root_key_check from instance where singleton`).
		Scan(&h.Fingerprint, &h.RootKeyEscrow, &h.RootKeyCheck)
	if errors.Is(err, pgx.ErrNoRows) {
		return Header{}, ErrNotInitialized
	}
	if err != nil {
		return Header{}, fmt.Errorf("read instance: %w", err)
	}
	// The escrow and the body must open with one root key; the transaction
	// sees the instance as of one moment, so check the key against it here.
	if !seal.VerifyCheckValue(opts.Root, h.RootKeyCheck) {
		return Header{}, ErrRootKeyChanged
	}
	tables, err := loadTables(ctx, tx)
	if err != nil {
		return Header{}, fmt.Errorf("read schema: %w", err)
	}
	for _, t := range tables {
		var n int64
		if err := tx.QueryRow(ctx, `select count(*) from `+ident(t.Name)).Scan(&n); err != nil {
			return Header{}, fmt.Errorf("count %s: %w", t.Name, err)
		}
		h.Tables = append(h.Tables, TableInfo{Name: t.Name, Rows: n})
	}

	w, err := NewWriter(dst, h, opts.Root)
	if err != nil {
		return Header{}, err
	}
	for _, t := range tables {
		if err := w.Table(t.Name, t.Columns); err != nil {
			return Header{}, err
		}
		if err := exportRows(ctx, tx, w, t.Name); err != nil {
			return Header{}, fmt.Errorf("export %s: %w", t.Name, err)
		}
	}
	if err := w.Close(); err != nil {
		return Header{}, err
	}
	return h, nil
}

func exportRows(ctx context.Context, tx pgx.Tx, w *Writer, table string) error {
	rows, err := tx.Query(ctx, `select to_jsonb(t)::text from `+ident(table)+` t`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row []byte
		if err := rows.Scan(&row); err != nil {
			return err
		}
		if err := w.Row(row); err != nil {
			return err
		}
	}
	return rows.Err()
}
