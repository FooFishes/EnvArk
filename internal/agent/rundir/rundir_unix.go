//go:build !windows

package rundir

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ensurePrivate creates dir and checks that it belongs to the current user
// and nobody else can enter it.
func ensurePrivate(dir string) error {
	if err := mkdirPrivate(dir); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return errors.New("not a directory")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("owned by user %d, not by the current user", st.Uid)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}
