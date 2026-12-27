package commands

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/FooFishes/EnvArk/internal/agent/creds"
)

// started is an envarkd startDaemon started.
type started struct {
	// exited is closed when the process ends.
	exited chan struct{}
	log    string
	offset int64
}

// reason is the last line envarkd logged before it exited, without its
// "envarkd:" prefix.
func (s *started) reason() string {
	f, err := os.Open(s.log)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Seek(s.offset, io.SeekStart); err != nil {
		return ""
	}
	data, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	return strings.TrimSpace(strings.TrimPrefix(last, "envarkd:"))
}

// startDaemon starts envarkd in the background: the envarkd next to this
// envark, else the one on PATH. Its log goes to envarkd.log in envark's
// settings directory.
func startDaemon() (*started, error) {
	name := "envarkd"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := ""
	if self, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(self), name); fileExists(p) {
			path = p
		}
	}
	if path == "" {
		p, err := exec.LookPath("envarkd")
		if err != nil {
			return nil, i18n.NewError("envarkd not found; install it next to envark or on your PATH", "找不到 envarkd，把它安装在 envark 旁边或 PATH 中")
		}
		path = p
	}
	dir, err := creds.StateDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &started{exited: make(chan struct{}), log: filepath.Join(dir, "envarkd.log")}
	logFile, err := os.OpenFile(s.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	if fi, err := logFile.Stat(); err == nil {
		s.offset = fi.Size()
	}
	cmd := exec.Command(path)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// envark waits only while it asks envarkd to answer; envarkd goes on
	// once envark exits.
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()
	return s, nil
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}
