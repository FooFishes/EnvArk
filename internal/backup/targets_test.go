package backup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/webdav"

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

	name := ObjectName(sampleTime, testTag, true)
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

// davServer is a WebDAV collection. With a password it answers requests
// without the right credentials with 401 before reading their body, as
// WebDAV servers do. puts counts the uploads that reached the collection.
func davServer(t *testing.T, password string) (url string, fs webdav.FileSystem, puts *atomic.Int32) {
	fs, puts = webdav.NewMemFS(), new(atomic.Int32)
	h := &webdav.Handler{FileSystem: fs, LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); password != "" && (u != "envark" || p != password) {
			w.Header().Set("WWW-Authenticate", `Basic realm="dav"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPut {
			puts.Add(1)
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/", fs, puts
}

func TestWebDAVStorePutsLargeSnapshotsOnce(t *testing.T) {
	ctx := context.Background()
	data := bytes.Repeat([]byte("0123456789abcdef"), 64<<10) // 1 MiB
	for _, password := range []string{"dav-password", ""} {
		url, fs, puts := davServer(t, password)
		store, err := OpenStore(KindWebDAV, Location{Endpoint: url, Username: "envark"}, password)
		if err != nil {
			t.Fatal(err)
		}
		name := ObjectName(sampleTime, testTag, false)
		if err := store.Put(ctx, name, io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), int64(len(data))); err != nil {
			t.Fatalf("password %q: put: %v", password, err)
		}
		if n := puts.Load(); n != 1 {
			t.Fatalf("password %q: the snapshot was uploaded %d times", password, n)
		}
		f, err := fs.OpenFile(ctx, "/"+name, os.O_RDONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(f)
		_ = f.Close()
		if !bytes.Equal(got, data) {
			t.Fatalf("password %q: stored %d bytes, want %d", password, len(got), len(data))
		}
		names, err := store.List(ctx)
		if err != nil || len(names) != 1 || names[0] != name {
			t.Fatalf("list = %v, %v", names, err)
		}
		if err := store.Delete(ctx, name); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if err := store.Probe(ctx); err != nil {
			t.Fatalf("probe: %v", err)
		}
	}

	url, _, _ := davServer(t, "dav-password")
	store, _ := OpenStore(KindWebDAV, Location{Endpoint: url, Username: "envark"}, "wrong")
	if err := store.Put(ctx, ObjectName(sampleTime, testTag, false), bytes.NewReader(data), int64(len(data))); ReasonOf(err) != ReasonDenied {
		t.Fatalf("wrong password: %v, want %s", err, ReasonDenied)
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
