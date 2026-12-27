// Package secretstore keeps the .env files and file values envarkd writes
// for linked projects, and the links to them in project directories.
//
//   - Linux and WSL2: a directory on a memory file system (see rundir).
//   - macOS: a RAM disk envarkd creates with hdiutil and mounts, hidden from
//     Finder, inside the user's private $TMPDIR/envark; it is ejected when
//     envarkd exits.
//   - Windows: %LOCALAPPDATA%\EnvArk\secrets, which only the current user
//     can open, encrypted with EFS where the system supports it. Files are
//     overwritten and deleted when the session is locked or ends.
package secretstore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Store is the directory secret files live in.
type Store struct {
	root string
	// Notes describes the protection in place, for the log of envarkd.
	Notes []string
	close func() error
}

// At is a store in an existing directory, with no further protection;
// for tests.
func At(root string) *Store { return &Store{root: root} }

// Root is the directory.
func (s *Store) Root() string { return s.root }

// Path is the absolute path of a file in the store.
func (s *Store) Path(rel ...string) string {
	return filepath.Join(append([]string{s.root}, rel...)...)
}

// Write replaces a file in the store, readable by the owner only. Readers
// see the old content or the new, never a partial file.
func (s *Store) Write(rel string, data []byte) error {
	target := s.Path(rel)
	if !s.inside(target) {
		return fmt.Errorf("%s is outside the store", rel)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(target), ".tmp-"+randomSuffix())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := replace(tmp, target); err != nil {
		_ = wipeFile(tmp)
		return err
	}
	return nil
}

// Rewrite replaces the content of a file in the store in place, keeping the
// file itself, so a container that bind-mounted it sees the new content.
// A reader may see a partial file while it is written; a new file is
// written as Write does.
func (s *Store) Rewrite(rel string, data []byte) error {
	target := s.Path(rel)
	if !s.inside(target) {
		return fmt.Errorf("%s is outside the store", rel)
	}
	fi, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return s.Write(rel, data)
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", rel)
	}
	if cur, err := os.ReadFile(target); err == nil && string(cur) == string(data) {
		return nil
	}
	f, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	// Zero the old content first, so a shorter value leaves nothing behind.
	if err := zeroFile(f, fi.Size()); err != nil {
		f.Close()
		return err
	}
	if err := f.Truncate(0); err != nil {
		f.Close()
		return err
	}
	_, err = f.WriteAt(data, 0)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// WipeDir overwrites and deletes every file under rel, then the directory.
func (s *Store) WipeDir(rel string) error {
	dir := s.Path(rel)
	if !s.inside(dir) || dir == s.root {
		return fmt.Errorf("%s is outside the store", rel)
	}
	return wipeTree(dir)
}

// WipeAll overwrites and deletes every file in the store.
func (s *Store) WipeAll() error {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, wipeTree(filepath.Join(s.root, e.Name())))
	}
	return errors.Join(errs...)
}

// Close wipes the store and releases it (on macOS, ejects the RAM disk).
func (s *Store) Close() error {
	err := s.WipeAll()
	if s.close != nil {
		err = errors.Join(err, s.close())
	}
	return err
}

func (s *Store) inside(p string) bool {
	rel, err := filepath.Rel(s.root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// wipeTree overwrites every regular file under dir with zeros, then
// removes dir.
func wipeTree(dir string) error {
	var errs []error
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			errs = append(errs, overwrite(p))
		}
		return nil
	})
	errs = append(errs, os.RemoveAll(dir))
	return errors.Join(errs...)
}

// wipeFile overwrites a file with zeros and deletes it.
func wipeFile(p string) error {
	return errors.Join(overwrite(p), remove(p))
}

func remove(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// overwrite fills a file with zeros and flushes it to the device.
func overwrite(p string) error {
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	return zeroFile(f, fi.Size())
}

// zeroFile writes size zeros from the start of f and flushes them.
func zeroFile(f *os.File, size int64) error {
	zeros := make([]byte, 32<<10)
	for off := int64(0); off < size; {
		n := min(size-off, int64(len(zeros)))
		if _, err := f.WriteAt(zeros[:n], off); err != nil {
			return err
		}
		off += n
	}
	return f.Sync()
}

func randomSuffix() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ErrDevModeOff means Windows Developer Mode is off, so a normal user
// cannot create the .env link.
var ErrDevModeOff = i18n.NewError("Windows Developer Mode is off", "Windows 未开启开发者模式")

// ErrFileInTheWay means the project already has a regular file where the
// link should go; envarkd does not overwrite it.
var ErrFileInTheWay = i18n.NewError("a regular file is already there", "已有同名的普通文件")

// Link points link at target, replacing an older link but never a regular
// file or directory.
func Link(target, link string) error {
	fi, err := os.Lstat(link)
	switch {
	case err == nil && fi.Mode()&fs.ModeSymlink != 0:
		if cur, err := os.Readlink(link); err == nil && cur == target {
			return nil
		}
		if err := os.Remove(link); err != nil {
			return err
		}
	case err == nil:
		return i18n.Errorf("%s: %w", "%s：%w", link, ErrFileInTheWay)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	return os.Symlink(target, link)
}

// Unlink removes a link made by Link, leaving anything else alone.
func Unlink(link, target string) error {
	fi, err := os.Lstat(link)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		return nil
	}
	if cur, err := os.Readlink(link); err != nil || cur != target {
		return nil
	}
	return os.Remove(link)
}
