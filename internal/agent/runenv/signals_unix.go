//go:build !windows

package runenv

import (
	"os"
	"os/exec"
	"syscall"
)

// forwarded are the signals passed on to the program.
var forwarded = []os.Signal{
	syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT,
	syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH,
}

// fromTerminal is true when envark runs in a terminal: Ctrl+C and Ctrl+\
// then reach the program directly, as it shares envark's process group, and
// passing them on would deliver them twice.
var fromTerminal = func() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}()

func forward(p *os.Process, s os.Signal) {
	if fromTerminal && (s == syscall.SIGINT || s == syscall.SIGQUIT || s == syscall.SIGWINCH) {
		return
	}
	_ = p.Signal(s)
}

func exitCode(e *exec.ExitError) int {
	if ws, ok := e.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return e.ExitCode()
}
