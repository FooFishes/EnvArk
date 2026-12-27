//go:build linux

package secretstore

import (
	"os"
	"path/filepath"

	"github.com/FooFishes/EnvArk/internal/agent/rundir"
)

// Open prepares the store on the memory file system rundir found.
func Open() (*Store, error) {
	dir, err := rundir.Dir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "secrets")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return &Store{root: root, Notes: []string{"memory file system " + dir}}, nil
}

func replace(tmp, target string) error { return os.Rename(tmp, target) }

// SymlinksAllowed is always true on Linux.
func SymlinksAllowed() error { return nil }
