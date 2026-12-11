//go:build windows

package secretstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/FooFishes/EnvArk/internal/agent/rundir"
)

// Open prepares %LOCALAPPDATA%\EnvArk\secrets: only the current user may
// open it, and EFS encrypts what is written into it when available.
func Open() (*Store, error) {
	dir, err := rundir.Dir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "secrets")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	if err := rundir.RestrictToUser(root); err != nil {
		return nil, fmt.Errorf("restricting %s to the current user: %w", root, err)
	}
	notes := []string{"受保护目录 " + root + "（仅当前用户可访问）"}
	if err := encrypt(root); err != nil {
		notes = append(notes, "EFS 不可用："+err.Error())
	} else {
		notes = append(notes, "EFS 加密已开启")
	}
	return &Store{root: root, Notes: notes}, nil
}

var procEncryptFileW = windows.NewLazySystemDLL("advapi32.dll").NewProc("EncryptFileW")

// encrypt marks a directory for EFS, so files created in it are encrypted.
func encrypt(path string) error {
	if err := procEncryptFileW.Find(); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, err := procEncryptFileW.Call(uintptr(unsafe.Pointer(p)))
	if r == 0 {
		return err
	}
	return nil
}

// replace puts tmp in place of target, then wipes the old content.
func replace(tmp, target string) error {
	old := ""
	if _, err := os.Lstat(target); err == nil {
		old = target + ".old-" + randomSuffix()
		if err := os.Rename(target, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		if old != "" {
			_ = os.Rename(old, target)
		}
		return err
	}
	if old != "" {
		return wipeFile(old)
	}
	return nil
}

// ErrDevModeOff means Windows Developer Mode is off, so a normal user
// cannot create the .env link.
var ErrDevModeOff = errors.New("Windows Developer Mode is off")

// SymlinksAllowed reports whether Developer Mode is on, which lets a normal
// user create symbolic links.
func SymlinksAllowed() error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock`, registry.QUERY_VALUE)
	if err != nil {
		return ErrDevModeOff
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AllowDevelopmentWithoutDevLicense")
	if err != nil || v != 1 {
		return ErrDevModeOff
	}
	return nil
}
