package instance

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// RewrapRootKeys moves every key the old root key wrapped (the system key and
// the master keys of organizations and projects) under the new one, and
// stores the check value and the escrow of the new root key. The instance
// keeps its fingerprint. Restoring a snapshot passes an escrow under the
// recovery code of the same kit, so that kit keeps working; rotating the root
// key passes one under the recovery code of a new kit.
func RewrapRootKeys(ctx context.Context, tx pgx.Tx, from, to crypto.Key, escrow []byte) error {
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
		wrapped, seal.CheckValue(to), escrow); err != nil {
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
	rows, err := tx.Query(ctx, `select id, master_key from `+pgx.Identifier{table}.Sanitize())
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
		if _, err := tx.Exec(ctx, `update `+pgx.Identifier{table}.Sanitize()+` set master_key = $1 where id = $2`, w, it.id); err != nil {
			return err
		}
	}
	return nil
}
