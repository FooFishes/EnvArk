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
	"fmt"
	"os"

	"github.com/FooFishes/EnvArk/internal/i18n"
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
// envark and envarkd show its text as it is.
var ErrNoMemoryDir = i18n.NewError("no in-memory file system (tmpfs) for secret files: XDG_RUNTIME_DIR, /run/user/<uid> and /dev/shm don't exist or aren't in memory", "找不到存放密钥文件的内存盘（tmpfs）：XDG_RUNTIME_DIR、/run/user/<uid> 与 /dev/shm 都不存在或不在内存中")

// mkdirPrivate creates dir with mode 0700 if missing.
func mkdirPrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return nil
}
