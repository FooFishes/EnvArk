//go:build !windows

package commands

import (
	"os/exec"
	"syscall"
)

// detach starts the process in its own session, so it outlives the terminal.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
