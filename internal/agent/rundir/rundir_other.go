//go:build !windows && !linux

package rundir

import (
	"os"
	"path/filepath"
)

// InMemory is false: memory file systems are only recognised on Linux; on
// macOS secretstore mounts its own RAM disk.
func InMemory(string) bool { return false }

// dir is inside the per-user temporary directory, $TMPDIR on macOS
// (/var/folders/…/T), which only the user can enter.
func dir() (string, error) {
	return filepath.Join(os.TempDir(), "envark"), nil
}
