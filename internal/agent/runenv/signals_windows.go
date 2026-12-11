//go:build windows

package runenv

import (
	"os"
	"os/exec"
)

// forwarded is caught only so envark outlives Ctrl+C and Ctrl+Break: the
// console delivers them to the program too, and envark then returns its
// exit code.
var forwarded = []os.Signal{os.Interrupt}

func forward(*os.Process, os.Signal) {}

func exitCode(e *exec.ExitError) int { return e.ExitCode() }
