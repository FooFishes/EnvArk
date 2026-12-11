//go:build linux

package rundir

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const (
	tmpfsMagic = 0x01021994
	ramfsMagic = 0x858458f6
)

// InMemory reports whether path lies on a memory file system.
func InMemory(path string) bool {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return false
	}
	return int64(st.Type) == tmpfsMagic || int64(st.Type) == ramfsMagic
}

func dir() (string, error) {
	uid := os.Getuid()
	candidates := []struct{ base, name string }{
		{os.Getenv("XDG_RUNTIME_DIR"), "envark"},
		{fmt.Sprintf("/run/user/%d", uid), "envark"},
		{"/dev/shm", fmt.Sprintf("envark-%d", uid)},
	}
	for _, c := range candidates {
		if c.base == "" {
			continue
		}
		if fi, err := os.Stat(c.base); err != nil || !fi.IsDir() || !InMemory(c.base) {
			continue
		}
		return filepath.Join(c.base, c.name), nil
	}
	return "", ErrNoMemoryDir
}
