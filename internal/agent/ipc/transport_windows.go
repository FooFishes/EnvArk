//go:build windows

package ipc

import (
	"context"
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"

	"github.com/FooFishes/EnvArk/internal/agent/rundir"
	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Address is the named pipe, one per user.
func Address() (string, error) {
	sid, err := rundir.UserSID()
	if err != nil {
		return "", err
	}
	return `\\.\pipe\envarkd-` + sid, nil
}

// Listen opens the pipe. Only the current user may connect, and creating it
// fails when the name is taken, so another program cannot pose as envarkd.
func Listen() (net.Listener, error) {
	addr, err := Address()
	if err != nil {
		return nil, err
	}
	return listenAt(addr)
}

func listenAt(addr string) (net.Listener, error) {
	sid, err := rundir.UserSID()
	if err != nil {
		return nil, err
	}
	ln, err := winio.ListenPipe(addr, &winio.PipeConfig{
		SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;%s)", sid),
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
	if err != nil {
		return nil, i18n.Errorf("envarkd is already running, or %s is in use: %w", "envarkd 已在运行，或 %s 已被占用：%w", addr, err)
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
	conn, err := winio.DialPipeContext(ctx, addr)
	if err != nil {
		return nil, i18n.Errorf("%w (%v)", "%w（%v）", ErrNotRunning, err)
	}
	return conn, nil
}
