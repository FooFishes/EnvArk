//go:build !windows

package ipc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/rundir"
)

// Address is the socket path, in the user's private runtime directory.
func Address() (string, error) {
	dir, err := rundir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "envarkd.sock"), nil
}

// Listen opens the socket. A socket left by an envarkd that died is
// replaced; one that answers means envarkd already runs.
func Listen() (net.Listener, error) {
	addr, err := Address()
	if err != nil {
		return nil, err
	}
	return listenAt(addr)
}

func listenAt(addr string) (net.Listener, error) {
	if c, err := net.DialTimeout("unix", addr, time.Second); err == nil {
		c.Close()
		return nil, fmt.Errorf("envarkd already runs (%s)", addr)
	}
	if err := os.Remove(addr); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	old := syscall.Umask(0o077)
	ln, err := net.Listen("unix", addr)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	return ln, nil
}

func dial(ctx context.Context) (net.Conn, error) {
	addr, err := Address()
	if err != nil {
		return nil, err
	}
	return dialAt(ctx, addr)
}

func dialAt(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", addr)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNotRunning, err)
	}
	return conn, nil
}
