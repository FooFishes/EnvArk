package daemon

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/secretstore"
)

// StateFile is where envarkd remembers the linked directories, in the
// directory creds.StateDir names.
func StateFile(stateDir string) string { return filepath.Join(stateDir, "links.json") }

// UnlinkOffline stops managing dir while envarkd is not running: it removes
// the links envarkd made in dir, wipes the files they point at when an
// envarkd that was killed left them, and drops dir from the state file so
// that the next envarkd does not link it again. Regular files are left
// alone. It reports whether dir was linked.
func UnlinkOffline(statePath, dir string, cfg *project.Config) (bool, error) {
	id := linkID(dir)
	paths := []string{cfg.EnvFileOrDefault()}
	for _, ce := range cfg.Certs {
		paths = append(paths, ce.Path)
	}
	if cfg.SecretsDir != "" {
		paths = append(paths, cfg.SecretsDir)
	}
	var errs []error
	found := false
	for _, p := range paths {
		link := filepath.Join(dir, filepath.FromSlash(p))
		fi, err := os.Lstat(link)
		if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		target, err := os.Readlink(link)
		if err != nil {
			continue
		}
		// envarkd's links point into the project's directory in the store.
		storeDir := storeDirOf(target, id)
		if storeDir == "" {
			continue
		}
		found = true
		errs = append(errs, os.Remove(link))
		if _, err := os.Stat(storeDir); err == nil {
			errs = append(errs, secretstore.At(filepath.Dir(storeDir)).WipeDir(id))
		}
	}
	dropped, err := dropState(statePath, dir)
	errs = append(errs, err)
	return found || dropped, errors.Join(errs...)
}

// storeDirOf is the project's directory in the store that target lies in,
// empty when target is not in one.
func storeDirOf(target, id string) string {
	for d := filepath.Dir(target); d != filepath.Dir(d); d = filepath.Dir(d) {
		if filepath.Base(d) == id {
			return d
		}
	}
	return ""
}

// dropState removes dir from the state file and reports whether it was there.
func dropState(statePath, dir string) (bool, error) {
	data, err := os.ReadFile(statePath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		return false, nil
	}
	i := slices.Index(s.Links, dir)
	if i < 0 {
		return false, nil
	}
	s.Links = slices.Delete(s.Links, i, i+1)
	out, _ := json.MarshalIndent(s, "", "  ")
	return true, os.WriteFile(statePath, out, 0o600)
}
