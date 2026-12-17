package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/FooFishes/EnvArk/internal/agent/project"
)

func TestUnlinkOfflineRemovesLinksAndForgetsTheProject(t *testing.T) {
	root := t.TempDir()
	dir, other := filepath.Join(root, "web"), filepath.Join(root, "api")
	store := filepath.Join(root, "store")
	for _, d := range []string{dir, other, filepath.Join(store, linkID(dir))} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(store, linkID(dir), ".env")
	if err := os.WriteFile(secret, []byte("KEY=v\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, ".env")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// A regular file the developer keeps is left alone.
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(root, "links.json")
	data, _ := json.Marshal(state{Links: []string{other, dir}})
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := &project.Config{Certs: []project.CertExport{{Path: "cert.pem"}}}
	found, err := UnlinkOffline(statePath, dir, cfg)
	if err != nil || !found {
		t.Fatalf("UnlinkOffline = %v, %v", found, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(".env link left behind")
	}
	if _, err := os.Stat(filepath.Join(store, linkID(dir))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("secret files left in the store")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "cert.pem")); string(b) != "mine" {
		t.Fatal("a regular file was touched")
	}
	var s state
	b, _ := os.ReadFile(statePath)
	_ = json.Unmarshal(b, &s)
	if !slices.Equal(s.Links, []string{other}) {
		t.Fatalf("linked projects after unlink = %v", s.Links)
	}
	if found, err := UnlinkOffline(statePath, dir, cfg); err != nil || found {
		t.Fatalf("second UnlinkOffline = %v, %v", found, err)
	}
}
