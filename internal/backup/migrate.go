package backup

import (
	"encoding/json"
	"slices"
)

// A Migration upgrades snapshot data written by a server whose database
// schema is older than Version, the goose version that changed the schema.
//
// Additive changes need no migration: a column that the snapshot lacks gets
// its default on restore, and a table it lacks stays empty. Register one when
// a schema change renames, splits or drops data, or adds a column without a
// default.
type Migration struct {
	Version int64
	// Section may rename a table or its columns; an empty Name drops the table.
	Section func(s *Section)
	// Row rewrites one row of a table, keyed by the table name after Section
	// ran. Returning false drops the row.
	Row func(table string, row map[string]json.RawMessage) (keep bool, err error)
}

// Migrations lists the registered upgrades in Version order. Schema version 3
// is the first one that writes snapshots, so none are needed yet.
var Migrations []Migration

// upgrader applies the migrations between two schema versions.
type upgrader struct{ steps []Migration }

func newUpgrader(from, to int64, all []Migration) upgrader {
	var u upgrader
	for _, m := range all {
		if m.Version > from && m.Version <= to {
			u.steps = append(u.steps, m)
		}
	}
	slices.SortStableFunc(u.steps, func(a, b Migration) int {
		switch {
		case a.Version < b.Version:
			return -1
		case a.Version > b.Version:
			return 1
		}
		return 0
	})
	return u
}

// section upgrades a table header; the result has an empty Name when dropped.
func (u upgrader) section(s Section) Section {
	s.Columns = slices.Clone(s.Columns)
	for _, m := range u.steps {
		if s.Name == "" {
			break
		}
		if m.Section != nil {
			m.Section(&s)
		}
	}
	return s
}

func (u upgrader) rewritesRows() bool {
	return slices.ContainsFunc(u.steps, func(m Migration) bool { return m.Row != nil })
}

// row upgrades one row of the table named after section ran.
func (u upgrader) row(table string, raw []byte) ([]byte, bool, error) {
	if !u.rewritesRows() {
		return raw, true, nil
	}
	var row map[string]json.RawMessage
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, false, err
	}
	for _, m := range u.steps {
		if m.Row == nil {
			continue
		}
		keep, err := m.Row(table, row)
		if err != nil || !keep {
			return nil, false, err
		}
	}
	out, err := json.Marshal(row)
	return out, err == nil, err
}
