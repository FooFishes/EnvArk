// Package runenv turns the values of an environment into environment
// variables for `envark run` and `envark activate`, and starts the program
// or sub-shell that receives them.
package runenv

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/dotenv"
	"github.com/FooFishes/EnvArk/internal/agent/project"
)

// Skipped is a key that did not become a variable, and why.
type Skipped struct {
	Folder, Key string
	// ShadowedBy is the folder whose key of the same name won.
	ShadowedBy string
}

// Vars is the variables of an environment.
type Vars struct {
	Vars    []dotenv.Var
	Skipped []Skipped
	// Files maps a key holding a file value to the file's content and name.
	Files map[string]File
}

// File is a file value, such as a certificate.
type File struct {
	Name    string
	Content []byte
}

// FromValues turns values into variables. When folders hold the same key,
// the shallowest folder wins, then the first folder in path order; the
// others are reported as skipped. A file value's variable holds the path
// fileDir/<KEY>/<file name>; the caller writes the files with WriteFiles.
func FromValues(values []api.Value, fileDir string) Vars {
	sorted := slices.Clone(values)
	slices.SortStableFunc(sorted, func(a, b api.Value) int {
		return cmp.Or(cmp.Compare(depth(a.Folder), depth(b.Folder)), cmp.Compare(a.Folder, b.Folder), cmp.Compare(a.Key, b.Key))
	})
	out := Vars{Files: map[string]File{}}
	winner := map[string]string{}
	for _, v := range sorted {
		if !project.ValidKey(v.Key) {
			continue // the server only accepts variable names; be safe all the same
		}
		if f, ok := winner[v.Key]; ok {
			out.Skipped = append(out.Skipped, Skipped{Folder: v.Folder, Key: v.Key, ShadowedBy: f})
			continue
		}
		winner[v.Key] = v.Folder
		value := v.Text()
		if v.IsFile() {
			name := v.Key
			if v.FileName != nil {
				if b := safeName(*v.FileName); b != "" {
					name = b
				}
			}
			value = filepath.Join(fileDir, v.Key, name)
			out.Files[v.Key] = File{Name: name, Content: v.File}
		}
		out.Vars = append(out.Vars, dotenv.Var{Name: v.Key, Value: value})
	}
	slices.SortFunc(out.Vars, func(a, b dotenv.Var) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func depth(folder string) int {
	if folder == "/" {
		return 0
	}
	return strings.Count(folder, "/")
}

// safeName keeps the last element of an uploaded file name, without
// anything that could leave the directory.
func safeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == ".." || name == "/" || strings.ContainsAny(name, "/\\:\x00") {
		return ""
	}
	return name
}

// WriteFiles writes the file values under dir, readable by the owner only.
func WriteFiles(dir string, files map[string]File) error {
	for key, f := range files {
		sub := filepath.Join(dir, key)
		if err := os.MkdirAll(sub, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(sub, f.Name), f.Content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Environ is base with the variables set, overriding variables of the same
// name, and without the names in drop (machine credentials the program must
// not inherit).
func Environ(base []string, vars []dotenv.Var, drop ...string) []string {
	key := func(name string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(name) // Windows variable names ignore case
		}
		return name
	}
	remove := map[string]bool{}
	for _, d := range drop {
		remove[key(d)] = true
	}
	for _, v := range vars {
		remove[key(v.Name)] = true
	}
	out := make([]string, 0, len(base)+len(vars))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if name == "" && strings.HasPrefix(kv, "=") {
			out = append(out, kv) // Windows per-drive directories, "=C:=C:\dir"
			continue
		}
		if !remove[key(name)] {
			out = append(out, kv)
		}
	}
	for _, v := range vars {
		out = append(out, v.Name+"="+v.Value)
	}
	return out
}

// TempDir makes a private directory for the file values of one run, in
// memory where the system offers a per-user one.
func TempDir() (string, error) {
	base := ""
	if runtime.GOOS == "linux" {
		if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
			base = d
		}
	}
	dir, err := os.MkdirTemp(base, "envark-")
	if err != nil {
		return "", fmt.Errorf("temporary directory: %w", err)
	}
	return dir, nil
}

// Warnings tells which keys did not become variables: those whose value did
// not come back (unreadable names them) and those a shallower folder
// shadowed. leftOut says what happened to them, for example "not injected".
func Warnings(unreadable []string, skipped []Skipped, leftOut i18n.Text) []i18n.Text {
	var out []i18n.Text
	if n := len(unreadable); n > 0 {
		out = append(out, i18n.Textf(
			i18n.Count(n, "secret", "secrets")+" %s (no permission to read the value, or a broken reference): %s",
			fmt.Sprintf("%d 个键没有读取值的权限或引用已失效，", n)+"%s：%s", leftOut, i18n.List(unreadable)))
	}
	for _, s := range skipped {
		out = append(out, i18n.Textf("%s%s has the same name as a secret in %s, which is used instead", "%s%s 与 %s 中的同名键冲突，使用后者", folderPrefix(s.Folder), s.Key, s.ShadowedBy))
	}
	return out
}

func folderPrefix(folder string) string {
	if folder == "/" {
		return "/"
	}
	return folder + "/"
}
