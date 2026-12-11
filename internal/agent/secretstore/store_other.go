//go:build !linux && !darwin && !windows

package secretstore

import "errors"

// Open is not supported here: there is no known memory-backed place for
// secret files. envark run and envark activate still work.
func Open() (*Store, error) {
	return nil, errors.New("envarkd supports Linux, macOS and Windows")
}

func replace(string, string) error { return errors.ErrUnsupported }

// SymlinksAllowed is true; Open fails first.
func SymlinksAllowed() error { return nil }
