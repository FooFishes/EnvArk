// Package gitexclude keeps files envark places in a project directory out of
// Git: it adds them to .git/info/exclude, which is never committed, and
// leaves the project's .gitignore alone.
package gitexclude

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrNoRepository means the directory is not inside a Git work tree.
var ErrNoRepository = errors.New("not inside a Git repository")

// Repository locates the work tree root and the exclude file of the
// repository holding dir. Linked work trees and submodules, whose .git is a
// file, are followed to the directory that holds info/exclude.
func Repository(dir string) (root, excludeFile string, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	for {
		dotgit := filepath.Join(dir, ".git")
		fi, err := os.Stat(dotgit)
		if err == nil {
			gitDir := dotgit
			if !fi.IsDir() {
				if gitDir, err = readGitFile(dotgit); err != nil {
					return "", "", err
				}
			}
			return dir, filepath.Join(commonDir(gitDir), "info", "exclude"), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", ErrNoRepository
		}
		dir = parent
	}
}

// readGitFile follows a "gitdir: <path>" file.
func readGitFile(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	target, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	if !ok {
		return "", fmt.Errorf("%s: not a gitdir file", file)
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(file), target)
	}
	return target, nil
}

// commonDir is where a linked work tree keeps the shared info/exclude.
func commonDir(gitDir string) string {
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	c := strings.TrimSpace(string(data))
	if !filepath.IsAbs(c) {
		c = filepath.Join(gitDir, c)
	}
	return c
}

// Add excludes files given by their paths. Each is written as a pattern
// anchored at the work tree root, once. It returns the patterns it added.
func Add(paths ...string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	root, file, err := Repository(filepath.Dir(paths[0]))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	have := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		have[strings.TrimRight(line, "\r")] = true
	}
	var added []string
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("%s is outside the work tree %s", p, root)
		}
		pattern := Pattern(filepath.ToSlash(rel))
		if have[pattern] {
			continue
		}
		have[pattern] = true
		added = append(added, pattern)
	}
	if len(added) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	buf.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		buf.WriteByte('\n')
	}
	for _, p := range added {
		buf.WriteString(p)
		buf.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	return added, os.WriteFile(file, buf.Bytes(), 0o644)
}

// Pattern is the exclude line matching exactly one path relative to the
// work tree root, with gitignore's special characters escaped.
func Pattern(rel string) string {
	var b strings.Builder
	b.WriteByte('/')
	for i, r := range rel {
		switch r {
		case '*', '?', '[', '\\':
			b.WriteByte('\\')
		case ' ':
			if strings.TrimRight(rel[i:], " ") == "" {
				b.WriteByte('\\') // trailing spaces are dropped unless escaped
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}
