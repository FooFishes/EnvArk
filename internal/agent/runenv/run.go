package runenv

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Command is a program to start with the variables.
type Command struct {
	Path string
	Args []string
	Env  []string
	Dir  string

	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// ErrNotStarted wraps a failure to start the program, as opposed to the
// program itself failing.
var ErrNotStarted = i18n.NewError("can't start the command", "无法启动命令")

// Run starts the program, passes the signals envark receives on to it, and
// returns its exit code once it ends. A program ended by a signal returns
// 128 + the signal number, as shells report it.
func Run(c Command) (int, error) {
	path, err := exec.LookPath(c.Path)
	if err != nil {
		return 127, i18n.Errorf("%w: %v", "%w：%v", ErrNotStarted, err)
	}
	cmd := exec.Command(path, c.Args...)
	cmd.Env = c.Env
	cmd.Dir = c.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = or(c.Stdin, os.Stdin), orW(c.Stdout, os.Stdout), orW(c.Stderr, os.Stderr)

	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, forwarded...)
	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		return 126, i18n.Errorf("%w: %v", "%w：%v", ErrNotStarted, err)
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				forward(cmd.Process, s)
			case <-done:
				return
			}
		}
	}()
	err = cmd.Wait()
	close(done)
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exitCode(exit), nil
	}
	return 1, err
}

func or(r io.Reader, def io.Reader) io.Reader {
	if r == nil {
		return def
	}
	return r
}

func orW(w io.Writer, def io.Writer) io.Writer {
	if w == nil {
		return def
	}
	return w
}
