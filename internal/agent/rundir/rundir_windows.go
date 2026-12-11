//go:build windows

package rundir

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// InMemory is false: Windows has no per-user memory file system.
func InMemory(string) bool { return false }

func dir() (string, error) {
	base, err := os.UserCacheDir() // %LOCALAPPDATA%
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "EnvArk"), nil
}

// ensurePrivate creates dir and gives the current user sole access to it,
// without inherited entries.
func ensurePrivate(dir string) error {
	if err := mkdirPrivate(dir); err != nil {
		return err
	}
	return RestrictToUser(dir)
}

// UserSID is the security identifier of the current user.
func UserSID() (string, error) {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// RestrictToUser replaces the access list of a file or directory with one
// entry: full control for the current user, inherited by everything inside.
func RestrictToUser(path string) error {
	sid, err := UserSID()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;OICI;FA;;;%s)", sid))
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
