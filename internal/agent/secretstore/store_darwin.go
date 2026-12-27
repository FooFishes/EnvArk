//go:build darwin

package secretstore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/rundir"
	"github.com/FooFishes/EnvArk/internal/i18n"
)

// ramDiskSectors is the RAM disk size in 512-byte sectors: 32 MiB.
const ramDiskSectors = 65536

// Open mounts a RAM disk at $TMPDIR/envark/ram. The parent directory only
// the user can enter keeps other users out, whatever the volume's owners.
func Open() (*Store, error) {
	dir, err := rundir.Dir()
	if err != nil {
		return nil, err
	}
	mount := filepath.Join(dir, "ram")
	if err := os.MkdirAll(mount, 0o700); err != nil {
		return nil, err
	}
	device := ""
	if !isMountPoint(mount) {
		if device, err = attachRAMDisk(mount); err != nil {
			return nil, i18n.Errorf("can't create the RAM disk for secret files: %w", "无法创建存放密钥文件的内存盘：%w", err)
		}
	}
	root := filepath.Join(mount, "secrets")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	s := &Store{root: root, Notes: []string{"RAM disk " + mount}}
	s.close = func() error {
		if device == "" {
			device = deviceOf(mount)
		}
		if device == "" {
			return nil
		}
		return run("hdiutil", "detach", "-force", device)
	}
	return s, nil
}

func attachRAMDisk(mount string) (string, error) {
	out, err := output("hdiutil", "attach", "-nobrowse", "-nomount", fmt.Sprintf("ram://%d", ramDiskSectors))
	if err != nil {
		return "", err
	}
	device := strings.TrimSpace(out)
	if !strings.HasPrefix(device, "/dev/disk") {
		return "", fmt.Errorf("hdiutil returned %q", out)
	}
	if err := run("newfs_hfs", "-v", "EnvArk", device); err != nil {
		_ = run("hdiutil", "detach", "-force", device)
		return "", err
	}
	if err := run("diskutil", "mount", "nobrowse", "-mountPoint", mount, device); err != nil {
		_ = run("hdiutil", "detach", "-force", device)
		return "", err
	}
	return device, nil
}

// isMountPoint reports whether dir is on another device than its parent,
// e.g. a RAM disk left mounted by an envarkd that was killed.
func isMountPoint(dir string) bool {
	var a, b syscall.Stat_t
	if syscall.Stat(dir, &a) != nil || syscall.Stat(filepath.Dir(dir), &b) != nil {
		return false
	}
	return a.Dev != b.Dev
}

// deviceOf finds the device mounted at dir.
func deviceOf(dir string) string {
	out, err := output("mount")
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(out, "\n") {
		dev, rest, ok := strings.Cut(line, " on ")
		if ok && strings.HasPrefix(rest, dir+" (") {
			return dev
		}
	}
	return ""
}

func output(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func run(name string, args ...string) error {
	_, err := output(name, args...)
	return err
}

func replace(tmp, target string) error { return os.Rename(tmp, target) }

// SymlinksAllowed is always true on macOS.
func SymlinksAllowed() error { return nil }
