//go:build !windows

package ipc

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/rundir"
	"github.com/FooFishes/EnvArk/internal/i18n"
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
		return nil, i18n.Errorf("envarkd is already running (%s)", "envarkd 已在运行（%s）", addr)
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
		return nil, i18n.Errorf("%w (%v)", "%w（%v）", ErrNotRunning, err)
	}
	return conn, nil
}
