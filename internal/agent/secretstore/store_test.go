package secretstore

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func testStore(t *testing.T) *Store {
	return &Store{root: t.TempDir()}
}

func TestWriteReplacesAtomically(t *testing.T) {
	s := testStore(t)
	if err := s.Write(filepath.Join("ab", ".env"), []byte("A='1'\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(filepath.Join("ab", ".env"), []byte("A='2'\n")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.Path("ab", ".env"))
	if err != nil || string(data) != "A='2'\n" {
		t.Fatalf("read %q, %v", data, err)
	}
	entries, _ := os.ReadDir(s.Path("ab"))
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(s.Path("ab", ".env"))
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode())
		}
	}
	if err := s.Write(filepath.Join("..", "escape"), []byte("x")); err == nil {
		t.Fatal("wrote outside the store")
	}
}

func TestRewriteKeepsTheFile(t *testing.T) {
	s := testStore(t)
	rel := filepath.Join("ab", "compose", "DB_PASSWORD")
	if err := s.Rewrite(rel, []byte("a-long-first-value")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(s.Path(rel))
	if err := s.Rewrite(rel, []byte("short")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.Path(rel))
	if err != nil || string(data) != "short" {
		t.Fatalf("read %q, %v", data, err)
	}
	after, _ := os.Stat(s.Path(rel))
	if !os.SameFile(before, after) {
		t.Fatal("the file was replaced; a container that mounted it keeps the old value")
	}
	if err := s.Rewrite(filepath.Join("..", "escape"), []byte("x")); err == nil {
		t.Fatal("wrote outside the store")
	}
}

func TestWipe(t *testing.T) {
	s := testStore(t)
	for _, p := range []string{"a/.env", "a/files/TLS/tls.pem", "b/.env"} {
		if err := s.Write(filepath.FromSlash(p), []byte("secret")); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.WipeDir("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path("a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a still exists: %v", err)
	}
	if _, err := os.Stat(s.Path("b", ".env")); err != nil {
		t.Fatalf("b was wiped too: %v", err)
	}
	if err := s.WipeDir(".."); err == nil {
		t.Fatal("wiped outside the store")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(s.Root()); len(entries) != 0 {
		t.Fatalf("store not empty after Close: %v", entries)
	}
}

func TestOverwriteZeroesBeforeDelete(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := overwrite(p); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	if string(data) != "\x00\x00\x00\x00\x00\x00" {
		t.Fatalf("content %q", data)
	}
}

func TestLinkNeverReplacesAFile(t *testing.T) {
	if runtime.GOOS == "windows" && SymlinksAllowed() != nil {
		t.Skip("Developer Mode is off: symbolic links need it")
	}
	s := testStore(t)
	if err := s.Write(filepath.Join("ab", ".env"), []byte("A='1'\n")); err != nil {
		t.Fatal(err)
	}
	target := s.Path("ab", ".env")
	proj := t.TempDir()
	link := filepath.Join(proj, ".env")
	if err := Link(target, link); err != nil {
		t.Fatal(err)
	}
	if err := Link(target, link); err != nil {
		t.Fatalf("relinking: %v", err)
	}
	data, err := os.ReadFile(link)
	if err != nil || string(data) != "A='1'\n" {
		t.Fatalf("through the link: %q, %v", data, err)
	}
	if err := Unlink(link, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("link not removed")
	}

	if err := os.WriteFile(link, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Link(target, link); !errors.Is(err, ErrFileInTheWay) {
		t.Fatalf("Link over a file = %v", err)
	}
	if err := Unlink(link, target); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(link); string(data) != "mine" {
		t.Fatal("the developer's own .env was touched")
	}
}
