package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/studio-b12/gowebdav"
)

// Kinds of storage target.
const (
	KindS3     = "s3"
	KindR2     = "r2"
	KindWebDAV = "webdav"
	KindLocal  = "local"
)

// Kinds lists every kind of storage target in display order.
var Kinds = []string{KindS3, KindR2, KindWebDAV, KindLocal}

// Location is the non-secret configuration of a target, stored as JSON.
type Location struct {
	// Endpoint is the S3, R2 or WebDAV base URL.
	Endpoint string `json:"endpoint,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	// AccessKeyID is the S3 or R2 access key id.
	AccessKeyID string `json:"access_key_id,omitempty"`
	// Username is the WebDAV user.
	Username string `json:"username,omitempty"`
	// Path is the local directory on the server host.
	Path string `json:"path,omitempty"`
}

// Describe renders where snapshots go, e.g. s3://bucket/prefix.
func (l Location) Describe(kind string) string {
	switch kind {
	case KindS3, KindR2:
		s := kind + "://" + l.Bucket
		if l.Prefix != "" {
			s += "/" + l.Prefix
		}
		return s
	case KindWebDAV:
		return l.Endpoint
	default:
		return l.Path
	}
}

// Store writes snapshot files to one storage target.
type Store interface {
	// Put writes a file of the given size under name.
	Put(ctx context.Context, name string, r io.Reader, size int64) error
	// Probe proves the target accepts writes by writing and removing a small file.
	Probe(ctx context.Context) error
	// List returns the names of the snapshot files at the target, those
	// matching the names EnvArk gives them; other files are left out.
	List(ctx context.Context) ([]string, error)
	// Delete removes one snapshot file. Other names are refused, and a file
	// that is already gone is not an error.
	Delete(ctx context.Context, name string) error
}

// errNotSnapshot refuses to delete a file EnvArk did not name.
var errNotSnapshot = errors.New("not a snapshot file name")

// Reasons a target fails; each maps to an API code and a message in the console.
const (
	ReasonUnreachable = "target_unreachable"
	ReasonDenied      = "target_denied"
	ReasonNotFound    = "target_not_found"
	ReasonWriteFailed = "target_write_failed"
)

// TargetError is a failure of a storage target with its reason.
type TargetError struct {
	Reason string
	Err    error
}

func (e *TargetError) Error() string { return e.Reason + ": " + e.Err.Error() }
func (e *TargetError) Unwrap() error { return e.Err }

// ReasonOf returns the reason of a target failure, ReasonWriteFailed when unknown.
func ReasonOf(err error) string {
	var te *TargetError
	if errors.As(err, &te) {
		return te.Reason
	}
	return ReasonWriteFailed
}

func fail(reason string, err error) error { return &TargetError{Reason: reason, Err: err} }

// isNetwork reports whether err means the target could not be reached.
func isNetwork(err error) bool {
	var ne net.Error
	var ue *url.Error
	var oe *net.OpError
	var de *net.DNSError
	return errors.As(err, &ne) || errors.As(err, &oe) || errors.As(err, &de) ||
		(errors.As(err, &ue) && !errors.Is(err, context.Canceled)) ||
		errors.Is(err, context.DeadlineExceeded)
}

// OpenStore builds the store of a target.
func OpenStore(kind string, loc Location, secret string) (Store, error) {
	switch kind {
	case KindLocal:
		return localStore{dir: loc.Path}, nil
	case KindS3, KindR2:
		return newS3Store(kind, loc, secret)
	case KindWebDAV:
		return newWebDAVStore(loc, secret), nil
	}
	return nil, fmt.Errorf("unknown storage kind %q", kind)
}

func probeName() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return ".envark-write-test-" + hex.EncodeToString(b)
}

// localStore writes to a directory on the server host.
type localStore struct{ dir string }

func (l localStore) check() error {
	fi, err := os.Stat(l.dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fail(ReasonNotFound, err)
	case errors.Is(err, fs.ErrPermission):
		return fail(ReasonDenied, err)
	case err != nil:
		return fail(ReasonWriteFailed, err)
	case !fi.IsDir():
		return fail(ReasonNotFound, fmt.Errorf("%s is not a directory", l.dir))
	}
	return nil
}

func (l localStore) Put(ctx context.Context, name string, r io.Reader, _ int64) error {
	if err := l.check(); err != nil {
		return err
	}
	final := filepath.Join(l.dir, name)
	tmp := filepath.Join(l.dir, "."+name+".partial")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fail(ReasonDenied, err)
		}
		return fail(ReasonWriteFailed, err)
	}
	_, err = io.Copy(f, readerWithContext(ctx, r))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, final)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fail(ReasonWriteFailed, err)
	}
	return nil
}

func (l localStore) Probe(ctx context.Context) error {
	name := probeName()
	if err := l.Put(ctx, name, strings.NewReader("envark"), 6); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(l.dir, name)); err != nil {
		return fail(ReasonWriteFailed, err)
	}
	return nil
}

func (l localStore) List(ctx context.Context) ([]string, error) {
	if err := l.check(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return nil, fail(ReasonDenied, err)
		}
		return nil, fail(ReasonWriteFailed, err)
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && IsSnapshotName(e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names, ctx.Err()
}

func (l localStore) Delete(ctx context.Context, name string) error {
	if !IsSnapshotName(name) {
		return fail(ReasonWriteFailed, errNotSnapshot)
	}
	if err := ctx.Err(); err != nil {
		return fail(ReasonWriteFailed, err)
	}
	err := os.Remove(filepath.Join(l.dir, name))
	switch {
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.Is(err, fs.ErrPermission):
		return fail(ReasonDenied, err)
	}
	return fail(ReasonWriteFailed, err)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func readerWithContext(ctx context.Context, r io.Reader) io.Reader { return ctxReader{ctx, r} }

// s3Store writes to S3, MinIO, Cloudflare R2 or another S3-compatible store.
type s3Store struct {
	client *minio.Client
	bucket string
	prefix string
}

// ParseEndpoint validates an http(s) URL. Object stores take no path.
func ParseEndpoint(raw string, allowPath bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("endpoint must be an http or https URL")
	}
	if !allowPath && strings.Trim(u.Path, "/") != "" {
		return nil, errors.New("endpoint must not have a path")
	}
	return u, nil
}

func newS3Store(kind string, loc Location, secret string) (*s3Store, error) {
	u, err := ParseEndpoint(loc.Endpoint, false)
	if err != nil {
		return nil, err
	}
	opts := &minio.Options{
		Creds:     credentials.NewStaticV4(loc.AccessKeyID, secret, ""),
		Secure:    u.Scheme == "https",
		Transport: transport(),
	}
	if kind == KindR2 {
		opts.Region = "auto"
	}
	c, err := minio.New(u.Host, opts)
	if err != nil {
		return nil, err
	}
	return &s3Store{client: c, bucket: loc.Bucket, prefix: loc.Prefix}, nil
}

func (s *s3Store) key(name string) string {
	if s.prefix == "" {
		return name
	}
	return path.Join(s.prefix, name)
}

func (s *s3Store) classify(err error) error {
	resp := minio.ToErrorResponse(err)
	switch {
	case resp.Code == "AccessDenied" || resp.Code == "InvalidAccessKeyId" || resp.Code == "SignatureDoesNotMatch" ||
		resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fail(ReasonDenied, err)
	case resp.Code == "NoSuchBucket" || resp.StatusCode == http.StatusNotFound:
		return fail(ReasonNotFound, err)
	case resp.Code == "" && isNetwork(err):
		return fail(ReasonUnreachable, err)
	}
	return fail(ReasonWriteFailed, err)
}

func (s *s3Store) Put(ctx context.Context, name string, r io.Reader, size int64) error {
	_, err := s.client.PutObject(ctx, s.bucket, s.key(name), r, size, minio.PutObjectOptions{ContentType: "application/octet-stream"})
	if err != nil {
		return s.classify(err)
	}
	return nil
}

func (s *s3Store) Probe(ctx context.Context) error {
	name := probeName()
	if err := s.Put(ctx, name, bytes.NewReader([]byte("envark")), 6); err != nil {
		return err
	}
	if err := s.client.RemoveObject(ctx, s.bucket, s.key(name), minio.RemoveObjectOptions{}); err != nil {
		return s.classify(err)
	}
	return nil
}

func (s *s3Store) List(ctx context.Context) ([]string, error) {
	dir := ""
	if s.prefix != "" {
		dir = s.prefix + "/"
	}
	var names []string
	// Without Recursive the listing stops at "/", so files below the prefix's
	// subfolders stay out.
	for obj := range s.client.ListObjectsIter(ctx, s.bucket, minio.ListObjectsOptions{Prefix: dir + snapshotPrefix}) {
		if obj.Err != nil {
			return nil, s.classify(obj.Err)
		}
		if name, ok := strings.CutPrefix(obj.Key, dir); ok && IsSnapshotName(name) {
			names = append(names, name)
		}
	}
	return names, nil
}

func (s *s3Store) Delete(ctx context.Context, name string) error {
	if !IsSnapshotName(name) {
		return fail(ReasonWriteFailed, errNotSnapshot)
	}
	// Removing a missing object succeeds.
	if err := s.client.RemoveObject(ctx, s.bucket, s.key(name), minio.RemoveObjectOptions{}); err != nil {
		return s.classify(err)
	}
	return nil
}

// webdavStore writes to a WebDAV collection.
type webdavStore struct{ client *gowebdav.Client }

func newWebDAVStore(loc Location, secret string) *webdavStore {
	c := gowebdav.NewClient(loc.Endpoint, loc.Username, secret)
	c.SetTransport(transport())
	// gowebdav takes no context; a whole upload must finish within this time.
	c.SetTimeout(2 * time.Hour)
	return &webdavStore{client: c}
}

func (w *webdavStore) classify(err error) error {
	switch {
	case gowebdav.IsErrCode(err, http.StatusUnauthorized) || gowebdav.IsErrCode(err, http.StatusForbidden):
		return fail(ReasonDenied, err)
	case gowebdav.IsErrNotFound(err) || gowebdav.IsErrCode(err, http.StatusConflict):
		return fail(ReasonNotFound, err)
	case isNetwork(err):
		return fail(ReasonUnreachable, err)
	}
	return fail(ReasonWriteFailed, err)
}

func (w *webdavStore) Put(ctx context.Context, name string, r io.Reader, size int64) error {
	// The client learns how the server authenticates from the answer to its
	// first request, and sends that request again with credentials. Ask with
	// a request without a body first, so the upload goes once and with them:
	// a server that refuses an upload without credentials answers before
	// reading it, and the client could not send it again in full.
	if err := w.client.Connect(); err != nil && isNetwork(err) {
		return w.classify(err)
	}
	// A seekable body is read again from the start if the request must be
	// repeated; any other body is copied into memory while it is sent.
	body := readerWithContext(ctx, r)
	if rs, ok := r.(io.ReadSeeker); ok {
		body = ctxReadSeeker{ctx, rs}
	}
	if err := w.client.WriteStreamWithLength("/"+name, body, size, 0o600); err != nil {
		return w.classify(err)
	}
	return nil
}

type ctxReadSeeker struct {
	ctx context.Context
	r   io.ReadSeeker
}

func (c ctxReadSeeker) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (c ctxReadSeeker) Seek(offset int64, whence int) (int64, error) { return c.r.Seek(offset, whence) }

func (w *webdavStore) Probe(ctx context.Context) error {
	name := "/" + probeName()
	if err := w.Put(ctx, name[1:], bytes.NewReader([]byte("envark")), 6); err != nil {
		return err
	}
	if err := w.client.Remove(name); err != nil {
		return w.classify(err)
	}
	return nil
}

func (w *webdavStore) List(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fail(ReasonWriteFailed, err)
	}
	files, err := w.client.ReadDir("/")
	if err != nil {
		return nil, w.classify(err)
	}
	var names []string
	for _, f := range files {
		if !f.IsDir() && IsSnapshotName(f.Name()) {
			names = append(names, f.Name())
		}
	}
	return names, nil
}

func (w *webdavStore) Delete(ctx context.Context, name string) error {
	if !IsSnapshotName(name) {
		return fail(ReasonWriteFailed, errNotSnapshot)
	}
	if err := ctx.Err(); err != nil {
		return fail(ReasonWriteFailed, err)
	}
	// A missing file counts as removed.
	if err := w.client.Remove("/" + name); err != nil {
		return w.classify(err)
	}
	return nil
}

// transport bounds connecting, not the transfer itself.
func transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 10 * time.Second
	t.ResponseHeaderTimeout = 2 * time.Minute
	return t
}
