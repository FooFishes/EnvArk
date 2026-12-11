// Package rundir finds the per-user private directory envarkd keeps its
// socket and secret files in.
//
//   - Linux and WSL2: $XDG_RUNTIME_DIR/envark, else /run/user/<uid>/envark,
//     else /dev/shm/envark-<uid>. The first that is a memory file system
//     (tmpfs) is used, so secret files vanish at power-off.
//   - macOS: $TMPDIR/envark, the per-user temporary directory. Secret files
//     go on a RAM disk mounted inside it, see internal/agent/secretstore.
//   - Windows: %LOCALAPPDATA%\EnvArk, restricted to the current user.
package rundir

import (
	"errors"
	"fmt"
	"os"
)

// Dir returns the directory, creating it readable by the current user only.
func Dir() (string, error) {
	dir, err := dir()
	if err != nil {
		return "", err
	}
	if err := ensurePrivate(dir); err != nil {
		return "", fmt.Errorf("%s: %w", dir, err)
	}
	return dir, nil
}

// ErrNoMemoryDir means no memory-backed directory was found on Linux.
var ErrNoMemoryDir = errors.New("no memory file system (tmpfs) found for secret files: XDG_RUNTIME_DIR, /run/user/<uid> and /dev/shm are missing or on disk")

// mkdirPrivate creates dir with mode 0700 if missing.
func mkdirPrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return nil
}
