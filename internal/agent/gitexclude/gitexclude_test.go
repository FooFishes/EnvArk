package gitexclude

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAddWritesAnchoredPatternsOnce(t *testing.T) {
	root := t.TempDir()
	mkdir(t, root, ".git", "info")
	exclude := filepath.Join(root, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte("# git ls-files --others --exclude-from=.git/info/exclude\n*.log"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitignore := filepath.Join(root, ".gitignore")
	if err := os.WriteFile(gitignore, []byte("node_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := mkdir(t, root, "services", "api")

	added, err := Add(filepath.Join(app, ".env"), filepath.Join(app, "certs", "tls.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 || added[0] != "/services/api/.env" || added[1] != "/services/api/certs/tls.pem" {
		t.Fatalf("added %q", added)
	}
	again, err := Add(filepath.Join(app, ".env"))
	if err != nil || len(again) != 0 {
		t.Fatalf("second Add = %q, %v", again, err)
	}
	data, _ := os.ReadFile(exclude)
	want := "# git ls-files --others --exclude-from=.git/info/exclude\n*.log\n/services/api/.env\n/services/api/certs/tls.pem\n"
	if string(data) != want {
		t.Fatalf("exclude file:\n%s", data)
	}
	if g, _ := os.ReadFile(gitignore); string(g) != "node_modules/\n" {
		t.Fatalf(".gitignore changed: %q", g)
	}
}

func TestAddCreatesInfoDirectory(t *testing.T) {
	root := t.TempDir()
	mkdir(t, root, ".git")
	if _, err := Add(filepath.Join(root, ".env")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil || string(data) != "/.env\n" {
		t.Fatalf("exclude = %q, %v", data, err)
	}
}

func TestLinkedWorkTreeUsesCommonDirectory(t *testing.T) {
	main := t.TempDir()
	gitDir := mkdir(t, main, ".git", "worktrees", "feature")
	if err := os.WriteFile(filepath.Join(gitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(filepath.Join(tree, ".env")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(main, ".git", "info", "exclude"))
	if err != nil || string(data) != "/.env\n" {
		t.Fatalf("common exclude = %q, %v", data, err)
	}
}

func TestOutsideRepository(t *testing.T) {
	if _, err := Add(filepath.Join(t.TempDir(), ".env")); !errors.Is(err, ErrNoRepository) {
		t.Fatalf("Add outside a repository = %v", err)
	}
}

func TestPatternEscapes(t *testing.T) {
	cases := map[string]string{
		".env":           "/.env",
		"a b/.env":       "/a b/.env",
		"conf/[x]*.pem":  `/conf/\[x]\*.pem`,
		"trailing  ":     `/trailing\ \ `,
		"#hash/!bang":    "/#hash/!bang",
		`back\slash.pem`: `/back\\slash.pem`,
	}
	for in, want := range cases {
		if got := Pattern(in); got != want {
			t.Errorf("Pattern(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestGitHonoursIt asks a real git, when installed, whether the file is ignored.
func TestGitHonoursIt(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	if out, err := exec.Command(git, "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	app := mkdir(t, root, "app")
	env := filepath.Join(app, ".env")
	if err := os.WriteFile(env, []byte("A='1'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(env); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(git, "-C", root, "status", "--porcelain", "--untracked-files=all").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), ".env") {
		t.Fatalf("git still lists .env:\n%s", out)
	}
}
