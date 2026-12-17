package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// testTag is the instance tag of the snapshots in these tests.
const testTag = "0123456789ab"

// snapAt names the snapshot taken the given number of days before sampleTime.
func snapAt(daysAgo int, encrypted bool) string {
	return ObjectName(sampleTime.Add(-time.Duration(daysAgo)*24*time.Hour), testTag, encrypted)
}

// otherAt names a snapshot another instance writing to the same target took.
func otherAt(daysAgo int) string {
	return ObjectName(sampleTime.Add(-time.Duration(daysAgo)*24*time.Hour), "ba9876543210", false)
}

// foreign are files a storage target may hold besides EnvArk's snapshots.
var foreign = []string{
	"notes.txt",
	"envark-snapshot-latest.snap",
	"envark-snapshot-20261311-030000.snap", // no 13th month
	"envark-snapshot-20261201-030000.snap.bak",
	"envark-snapshot-20261201-030000.tar.gz",
	"old-envark-snapshot-20261201-030000.snap",
	".envark-snapshot-20261201-030000.snap.partial",
	"ENVARK-SNAPSHOT-20261201-030000.SNAP",
	"envark-snapshot-20261203-030000.snap", // no instance
	"envark-snapshot-20261201-030000-0123456789AB.snap",
	"envark-snapshot-20261201-030000-0123456789.snap",
}

func TestIsSnapshotName(t *testing.T) {
	for _, name := range []string{snapAt(0, false), snapAt(0, true), "envark-snapshot-20200229-235959-0123456789ab.snap", otherAt(1)} {
		if !IsSnapshotName(name) {
			t.Errorf("%s is a snapshot", name)
		}
	}
	for _, name := range foreign {
		if IsSnapshotName(name) {
			t.Errorf("%s is not a snapshot", name)
		}
	}
}

func TestSelectPruneOrdersByTimeInName(t *testing.T) {
	current := snapAt(0, true)
	// Listed out of order, with and without the .age suffix and among other files.
	names := []string{snapAt(3, false), "notes.txt", snapAt(1, true), current, snapAt(5, true), snapAt(2, false), snapAt(4, false)}
	names = append(names, foreign...)
	// Snapshots of another instance stay, however old.
	names = append(names, otherAt(9), otherAt(10))
	got := selectPrune(names, 3, current)
	want := []string{snapAt(3, false), snapAt(4, false), snapAt(5, true)}
	if !slices.Equal(got, want) {
		t.Fatalf("pruned %v, want %v", got, want)
	}
}

func TestSelectPruneBoundary(t *testing.T) {
	current := snapAt(0, false)
	older := []string{snapAt(1, false), snapAt(2, false), snapAt(3, false), snapAt(4, false)}
	all := append([]string{current}, older...)
	for _, tc := range []struct {
		name  string
		names []string
		keep  int
		want  []string
	}{
		{"exactly the count", all, 5, nil},
		{"under the count", all, 30, nil},
		{"one over the count", all, 4, []string{snapAt(4, false)}},
		{"keep one", all, 1, older},
		// The listing may not show the file just pushed yet; it still takes a place.
		{"current not listed", older, 4, []string{snapAt(4, false)}},
		{"only foreign files", append([]string{current}, foreign...), 1, nil},
		{"only other instances", []string{current, otherAt(1), otherAt(2)}, 1, nil},
		// A clock that went back named the new file earlier than the others.
		{"current is not the newest", []string{snapAt(-2, false), snapAt(-1, false), current}, 2, []string{snapAt(-1, false)}},
		{"duplicates in the listing", []string{current, snapAt(1, false), snapAt(1, false), snapAt(2, false)}, 2, []string{snapAt(2, false)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectPrune(tc.names, tc.keep, current); !slices.Equal(got, tc.want) {
				t.Fatalf("pruned %v, want %v", got, tc.want)
			}
		})
	}
}

// fill writes small files named names into dir.
func fill(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

func snapshotFile(t *testing.T, content string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "snapshot")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestDeliverPrunesLocalDirectory(t *testing.T) {
	dir := t.TempDir()
	old := []string{snapAt(1, true), snapAt(2, false), snapAt(3, true), snapAt(4, false)}
	fill(t, dir, old...)
	fill(t, dir, foreign...)
	// Older snapshots of another instance writing to the same directory stay.
	others := []string{otherAt(5), otherAt(6)}
	fill(t, dir, others...)
	// A folder named like a snapshot, and a snapshot inside a folder, stay.
	sub := filepath.Join(dir, snapAt(9, false))
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	fill(t, sub, snapAt(10, false))
	store, _ := OpenStore(KindLocal, Location{Path: dir}, "")

	name := snapAt(0, true)
	f := snapshotFile(t, "new snapshot")
	d := deliver(context.Background(), store, name, f, 12, 3)
	if d.err != nil || d.pruneErr != nil {
		t.Fatalf("deliver: push %v, prune %v", d.err, d.pruneErr)
	}
	if want := []string{snapAt(3, true), snapAt(4, false)}; !slices.Equal(d.removed, want) {
		t.Fatalf("removed %v, want %v", d.removed, want)
	}
	want := append([]string{name, snapAt(1, true), snapAt(2, false), snapAt(9, false)}, foreign...)
	want = append(want, others...)
	slices.Sort(want)
	if got := listDir(t, dir); !slices.Equal(got, want) {
		t.Fatalf("directory holds %v, want %v", got, want)
	}
	if got := listDir(t, sub); !slices.Equal(got, []string{snapAt(10, false)}) {
		t.Fatalf("subfolder holds %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != "new snapshot" {
		t.Fatalf("pushed file = %q", b)
	}
}

func TestDeliverKeepsEverythingWithinTheCount(t *testing.T) {
	dir := t.TempDir()
	fill(t, dir, snapAt(1, false), snapAt(2, false))
	store, _ := OpenStore(KindLocal, Location{Path: dir}, "")
	d := deliver(context.Background(), store, snapAt(0, false), snapshotFile(t, "x"), 1, 3)
	if d.err != nil || d.pruneErr != nil || len(d.removed) != 0 {
		t.Fatalf("deliver = %+v", d)
	}
	if got := listDir(t, dir); len(got) != 3 {
		t.Fatalf("directory holds %v", got)
	}
}

// brokenReader fails every read, so the push fails part way.
type brokenReader struct{}

func (brokenReader) ReadAt([]byte, int64) (int, error) { return 0, errors.New("disk read error") }

func TestNoPruneAfterFailedPush(t *testing.T) {
	dir := t.TempDir()
	old := []string{snapAt(1, false), snapAt(2, false), snapAt(3, false), snapAt(4, false), snapAt(5, false)}
	fill(t, dir, old...)
	store, _ := OpenStore(KindLocal, Location{Path: dir}, "")

	d := deliver(context.Background(), store, snapAt(0, false), brokenReader{}, 1024, 1)
	if d.err == nil {
		t.Fatal("push of an unreadable snapshot succeeded")
	}
	if len(d.removed) != 0 || d.pruneErr != nil {
		t.Fatalf("pruned after a failed push: %+v", d)
	}
	slices.Sort(old)
	if got := listDir(t, dir); !slices.Equal(got, old) {
		t.Fatalf("directory holds %v, want the old snapshots only", got)
	}
}

// failingDelete is a local directory that refuses to remove files.
type failingDelete struct{ Store }

func (failingDelete) Delete(context.Context, string) error {
	return fail(ReasonDenied, errors.New("permission denied"))
}

func TestPruneFailureKeepsThePush(t *testing.T) {
	dir := t.TempDir()
	fill(t, dir, snapAt(1, false), snapAt(2, false))
	local, _ := OpenStore(KindLocal, Location{Path: dir}, "")
	d := deliver(context.Background(), failingDelete{local}, snapAt(0, false), snapshotFile(t, "x"), 1, 1)
	if d.err != nil {
		t.Fatalf("push: %v", d.err)
	}
	if ReasonOf(d.pruneErr) != ReasonDenied || len(d.removed) != 0 {
		t.Fatalf("prune = %v, removed %v", d.pruneErr, d.removed)
	}
	if got := listDir(t, dir); len(got) != 3 {
		t.Fatalf("directory holds %v", got)
	}
}

func TestLocalStoreDeletesOnlySnapshots(t *testing.T) {
	dir := t.TempDir()
	fill(t, dir, "notes.txt")
	store, _ := OpenStore(KindLocal, Location{Path: dir}, "")
	ctx := context.Background()
	if err := store.Delete(ctx, "notes.txt"); err == nil {
		t.Fatal("deleted a file that is not a snapshot")
	}
	if err := store.Delete(ctx, "../"+snapAt(1, false)); err == nil {
		t.Fatal("deleted a path outside the directory")
	}
	// A snapshot that is already gone counts as removed.
	if err := store.Delete(ctx, snapAt(1, false)); err != nil {
		t.Fatalf("delete missing snapshot: %v", err)
	}
	if got := listDir(t, dir); !slices.Equal(got, []string{"notes.txt"}) {
		t.Fatalf("directory holds %v", got)
	}
	names, err := store.List(ctx)
	if err != nil || len(names) != 0 {
		t.Fatalf("list = %v, %v", names, err)
	}
}

func TestRetentionOf(t *testing.T) {
	for in, want := range map[int32]int{0: DefaultRetention, 1: 1, 30: 30, 1000: 1000} {
		if got := retentionOf(in); got != want {
			t.Errorf("retentionOf(%d) = %d, want %d", in, got, want)
		}
	}
	if !strings.HasPrefix(ObjectName(sampleTime, testTag, false), snapshotPrefix) {
		t.Fatal("object names start with the snapshot prefix")
	}
}
