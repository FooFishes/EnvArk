//go:build !linux && !darwin && !windows

package secretstore

import (
	"errors"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Open is not supported here: there is no known memory-backed place for
// secret files. envark run and envark activate still work.
func Open() (*Store, error) {
	return nil, i18n.NewError("envarkd only runs on Linux, macOS and Windows", "envarkd 只支持 Linux、macOS 与 Windows")
}

func replace(string, string) error { return errors.ErrUnsupported }

// SymlinksAllowed is true; Open fails first.
func SymlinksAllowed() error { return nil }
