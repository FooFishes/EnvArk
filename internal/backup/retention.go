package backup

import (
	"cmp"
	"context"
	"io"
	"regexp"
	"slices"
	"time"
)

// Bounds of the number of snapshots each storage target keeps.
const (
	DefaultRetention = 30
	MinRetention     = 1
	MaxRetention     = 1000
)

const (
	// snapshotPrefix starts the name of every snapshot file EnvArk writes.
	snapshotPrefix = "envark-snapshot-"
	// stampLayout is the UTC time in a snapshot file name.
	stampLayout = "20060102-150405"
	// pruneTimeout bounds removing one target's older snapshots.
	pruneTimeout = 10 * time.Minute
)

var snapshotName = regexp.MustCompile(`^envark-snapshot-(\d{8}-\d{6})-([0-9a-f]{12})\.snap(?:\.age)?$`)

// snapshotOf returns the time and the instance tag in the name of a snapshot
// file; ok is false for every other file.
func snapshotOf(name string) (t time.Time, tag string, ok bool) {
	m := snapshotName.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, "", false
	}
	t, err := time.Parse(stampLayout, m[1])
	return t, m[2], err == nil
}

// IsSnapshotName reports whether name is the file name of a snapshot EnvArk
// wrote: envark-snapshot-YYYYMMDD-HHMMSS-<instance>.snap, with .age when
// encrypted to the backup public key. <instance> tells the instances that
// write to one storage target apart.
func IsSnapshotName(name string) bool {
	_, _, ok := snapshotOf(name)
	return ok
}

// retentionOf is the stored count, or the default when none is stored.
func retentionOf(n int32) int {
	if n < MinRetention {
		return DefaultRetention
	}
	return int(n)
}

// selectPrune picks the snapshot files to remove from a target holding names
// so that keep remain, newest first by the time in their names. current, the
// file just pushed, always stays and counts as one of them, even when the
// listing does not show it yet or an older clock named the others later.
// Only snapshot files of the instance that wrote current are picked: other
// files, and the snapshots of other instances, stay.
func selectPrune(names []string, keep int, current string) []string {
	type snap struct {
		name string
		at   time.Time
	}
	_, own, ok := snapshotOf(current)
	if !ok {
		return nil
	}
	seen := map[string]bool{current: true}
	var others []snap
	for _, n := range names {
		at, tag, ok := snapshotOf(n)
		if !ok || tag != own || seen[n] {
			continue
		}
		seen[n] = true
		others = append(others, snap{n, at})
	}
	keep = max(keep, MinRetention) - 1 // current takes one place
	if len(others) <= keep {
		return nil
	}
	slices.SortFunc(others, func(a, b snap) int {
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		return cmp.Compare(b.name, a.name)
	})
	out := make([]string, 0, len(others)-keep)
	for _, s := range others[keep:] {
		out = append(out, s.name)
	}
	return out
}

// prune removes the snapshots of a target beyond keep once current has been
// pushed to it. It goes on past a file it cannot remove and returns the
// files it removed with the first error.
func prune(ctx context.Context, store Store, keep int, current string) ([]string, error) {
	names, err := store.List(ctx)
	if err != nil {
		return nil, err
	}
	var removed []string
	var first error
	for _, name := range selectPrune(names, keep, current) {
		if err := store.Delete(ctx, name); err != nil {
			first = cmp.Or(first, err)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		removed = append(removed, name)
	}
	return removed, first
}

// delivery is the result of pushing a snapshot to one target.
type delivery struct {
	// err is why the push failed; nothing was removed then.
	err  error
	size int64
	// removed lists the older snapshot files retention removed.
	removed []string
	// pruneErr is why removing older snapshots failed; the push stands.
	pruneErr error
}

// deliver pushes the snapshot in f to one target as name and, only when the
// push succeeded, removes the target's snapshots beyond keep.
func deliver(ctx context.Context, store Store, name string, f io.ReaderAt, size int64, keep int) delivery {
	pctx, cancel := context.WithTimeout(ctx, pushTimeout)
	err := store.Put(pctx, name, io.NewSectionReader(f, 0, size), size)
	cancel()
	if err != nil {
		return delivery{err: err}
	}
	d := delivery{size: size}
	rctx, cancel := context.WithTimeout(ctx, pruneTimeout)
	defer cancel()
	d.removed, d.pruneErr = prune(rctx, store, keep, name)
	return d
}
