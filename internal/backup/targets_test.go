package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

func TestLocalStorePutAndProbe(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(KindLocal, Location{Path: dir}, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.Probe(ctx); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("probe left %d files", len(entries))
	}

	name := ObjectName(sampleTime, true)
	if err := store.Put(ctx, name, strings.NewReader("snapshot bytes"), 14); err != nil {
		t.Fatalf("put: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || string(b) != "snapshot bytes" {
		t.Fatalf("file = %q, %v", b, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("directory holds %d entries, want only the snapshot", len(entries))
	}
}

func TestLocalStoreMissingDirectory(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "missing"), file} {
		store, _ := OpenStore(KindLocal, Location{Path: path}, "")
		err := store.Probe(context.Background())
		if ReasonOf(err) != ReasonNotFound {
			t.Fatalf("probe %s: %v, want %s", path, err, ReasonNotFound)
		}
	}
}

func TestLocalStoreStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store, _ := OpenStore(KindLocal, Location{Path: t.TempDir()}, "")
	if err := store.Put(ctx, "x", strings.NewReader("data"), 4); err == nil {
		t.Fatal("cancelled put succeeded")
	}
}

func TestValidateTarget(t *testing.T) {
	spec, err := validate(TargetBody{
		Name: "minio-backup", Kind: KindS3, Endpoint: "http://minio:9000/", Bucket: "/envark-backup/prod/eu/",
		AccessKeyID: "AKIA", Secret: "s3cret",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Loc.Bucket != "envark-backup" || spec.Loc.Prefix != "prod/eu" || spec.Loc.Endpoint != "http://minio:9000" {
		t.Fatalf("location = %+v", spec.Loc)
	}
	if got := spec.Loc.Describe(KindS3); got != "s3://envark-backup/prod/eu" {
		t.Fatalf("describe = %s", got)
	}

	// Changing a target without a new secret keeps the stored one, unless the kind changes.
	stored := &gen.BackupTarget{Kind: KindS3, Secret: []byte{1}}
	body := TargetBody{Name: "minio-backup", Kind: KindS3, Endpoint: "https://s3.example.com", Bucket: "bkt", AccessKeyID: "AKIA"}
	if spec, err := validate(body, stored); err != nil || !spec.Keep {
		t.Fatalf("keep: %+v %v", spec, err)
	}
	body.Kind = KindR2
	if _, err := validate(body, stored); fieldCode(err, "body.secret") != CodeRequired {
		t.Fatalf("kind change without secret: %v", err)
	}

	bad := TargetBody{Name: "has space", Kind: KindS3, Endpoint: "ftp://x", Bucket: "A"}
	_, err = validate(bad, nil)
	for loc, code := range map[string]string{
		"body.name": CodeInvalidTargetName, "body.endpoint": CodeInvalidEndpoint, "body.bucket": CodeInvalidBucket,
		"body.access_key_id": CodeRequired, "body.secret": CodeRequired,
	} {
		if got := fieldCode(err, loc); got != code {
			t.Errorf("%s: %q, want %q", loc, got, code)
		}
	}
	if _, err := validate(TargetBody{Name: "local", Kind: KindLocal, Path: "relative/dir"}, nil); fieldCode(err, "body.path") != CodeInvalidPath {
		t.Fatalf("relative path: %v", err)
	}
	if _, err := validate(TargetBody{Name: "dav", Kind: KindWebDAV, Endpoint: "https://dav.example.com/remote.php/dav/files/u/backups"}, nil); err != nil {
		t.Fatalf("webdav without password: %v", err)
	}
}

func fieldCode(err error, loc string) string {
	var p *apierr.Problem
	if !errors.As(err, &p) {
		return ""
	}
	for _, f := range p.Errors {
		if f.Location == loc {
			return f.Code
		}
	}
	return ""
}

var sampleTime = time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)
