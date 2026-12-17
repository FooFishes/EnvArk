package envark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

// fake serves acme/web/dev the way the EnvArk server does.
type fake struct {
	mu       sync.Mutex
	ttl      time.Duration
	renewMax int
	logins   []string
	renewals int
	issued   map[string]time.Time
	revoked  []string
	reads    [][]string
	oidcJWT  []string
}

func newFake(t *testing.T) (*fake, *httptest.Server) {
	f := &fake{ttl: time.Hour, renewMax: 10, issued: map[string]time.Time{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fake) issue(w http.ResponseWriter, kind string, renewable bool) {
	f.logins = append(f.logins, kind)
	tok := fmt.Sprintf("evm_%d", len(f.logins))
	exp := time.Now().Add(f.ttl)
	f.issued[tok] = exp
	json.NewEncoder(w).Encode(map[string]any{
		"access_token": tok, "token_type": "Bearer", "expires_at": exp, "expires_in": int64(f.ttl / time.Second),
		"org": "acme", "renewable": renewable, "identity": map[string]string{"id": "1", "name": "ci", "kind": kind},
	})
}

func problem(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"status": status, "code": code, "title": code})
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	bearer := r.Header.Get("Authorization")
	authed := false
	if len(bearer) > 7 {
		exp, ok := f.issued[bearer[7:]]
		authed = ok && time.Now().Before(exp)
	}
	switch r.URL.Path {
	case "/api/v1/auth/machine/approle":
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		if in["client_id"] != "id" || in["secret"] != "s3cret" {
			problem(w, 401, "invalid_credentials")
			return
		}
		f.issue(w, "approle", true)
	case "/api/v1/auth/machine/oidc":
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		f.oidcJWT = append(f.oidcJWT, in["token"])
		f.issue(w, "oidc", false)
	case "/api/v1/auth/machine/renew":
		if !authed {
			problem(w, 401, "unauthenticated")
			return
		}
		if f.renewals >= f.renewMax {
			problem(w, 409, "renewal_limit")
			return
		}
		f.renewals++
		exp := time.Now().Add(time.Hour)
		f.issued[bearer[7:]] = exp
		json.NewEncoder(w).Encode(map[string]any{"expires_at": exp, "expires_in": 3600, "renewals": f.renewals, "max_renewals": f.renewMax})
	case "/api/v1/auth/machine/token":
		f.revoked = append(f.revoked, bearer[7:])
		delete(f.issued, bearer[7:])
		w.WriteHeader(http.StatusNoContent)
	case "/api/v1/orgs/acme/projects/web/environments/dev/values":
		if !authed {
			problem(w, 401, "unauthenticated")
			return
		}
		var in struct {
			Folder string   `json:"folder"`
			Keys   []string `json:"keys"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		f.reads = append(f.reads, in.Keys)
		all := []map[string]any{
			{"folder": "/", "key": "PORT", "version": 1, "value_type": "text", "value": "8080"},
			{"folder": "/db", "key": "DATABASE_URL", "version": 3, "value_type": "text", "value": "postgres://db"},
			{"folder": "/db/replica", "key": "DATABASE_URL", "version": 1, "value_type": "text", "value": "postgres://replica"},
			{"folder": "/", "key": "TLS", "version": 2, "value_type": "file", "file": []byte("PEM"), "file_name": "tls.pem"},
		}
		unreadable := []map[string]string{{"folder": "/", "key": "ADMIN_TOKEN", "reason": "forbidden"}}
		out := map[string]any{"project": "web", "environment": "dev", "folder": "/", "values": []any{}, "unreadable": []any{}}
		var vals, unr []any
		for _, v := range all {
			if len(in.Keys) == 0 || slices.Contains(in.Keys, v["key"].(string)) {
				vals = append(vals, v)
			}
		}
		for _, u := range unreadable {
			if len(in.Keys) == 0 || slices.Contains(in.Keys, u["key"]) {
				unr = append(unr, u)
			}
		}
		if vals != nil {
			out["values"] = vals
		}
		if unr != nil {
			out["unreadable"] = unr
		}
		json.NewEncoder(w).Encode(out)
	default:
		problem(w, 404, "not_found")
	}
}

var dev = Ref{Project: "web", Environment: "dev"}

func TestAppRoleReadsValues(t *testing.T) {
	f, srv := newFake(t)
	c, err := New(srv.URL, AppRole("id", "s3cret"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	vs, err := c.Values(ctx, dev)
	if err != nil {
		t.Fatal(err)
	}
	m := vs.Map()
	if m["PORT"] != "8080" || m["DATABASE_URL"] != "postgres://db" || len(vs.Unreadable) != 1 {
		t.Fatalf("values = %+v", vs)
	}
	if _, ok := m["TLS"]; ok {
		t.Fatal("Map holds a file value")
	}
	got, err := c.Get(ctx, dev, "DATABASE_URL")
	if err != nil || got != "postgres://db" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	tls, err := c.Value(ctx, dev, "TLS")
	if err != nil || string(tls.File) != "PEM" || tls.FileName != "tls.pem" {
		t.Fatalf("Value(TLS) = %+v, %v", tls, err)
	}
	if _, err := c.Get(ctx, dev, "TLS"); err == nil {
		t.Fatal("Get read a file value")
	}
	if _, err := c.Get(ctx, dev, "MISSING"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
	var e *Error
	if _, err := c.Get(ctx, dev, "ADMIN_TOKEN"); !errors.As(err, &e) || e.Status != 403 || e.Code != "forbidden" {
		t.Fatalf("unreadable key: %v", err)
	}
	// One sign-in serves every read; single reads ask for their key only.
	if !slices.Equal(f.logins, []string{"approle"}) {
		t.Fatalf("logins = %v", f.logins)
	}
	if f.reads[1] == nil || f.reads[1][0] != "DATABASE_URL" {
		t.Fatalf("reads = %v", f.reads)
	}
	if err := c.Close(ctx); err != nil || len(f.revoked) != 1 {
		t.Fatalf("close: %v, revoked %v", err, f.revoked)
	}
}

func TestTokenIsRenewedBeforeExpiry(t *testing.T) {
	f, srv := newFake(t)
	f.ttl = 3 * time.Second // renewed within its last 0.3 seconds
	c, _ := New(srv.URL, AppRole("id", "s3cret"))
	ctx := context.Background()
	if _, err := c.Values(ctx, dev); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2800 * time.Millisecond)
	if _, err := c.Values(ctx, dev); err != nil {
		t.Fatal(err)
	}
	if f.renewals != 1 || len(f.logins) != 1 {
		t.Fatalf("renewals %d, logins %v", f.renewals, f.logins)
	}

	// At the renewal limit, the client signs in again.
	f.mu.Lock()
	f.renewMax = 1
	for k := range f.issued {
		f.issued[k] = time.Now().Add(100 * time.Millisecond)
	}
	f.mu.Unlock()
	c.mu.Lock()
	c.tok.expires = time.Now().Add(100 * time.Millisecond)
	c.mu.Unlock()
	if _, err := c.Values(ctx, dev); err != nil {
		t.Fatal(err)
	}
	if len(f.logins) != 2 {
		t.Fatalf("logins after the limit = %v", f.logins)
	}
}

func TestRevokedTokenSignsInAgain(t *testing.T) {
	f, srv := newFake(t)
	c, _ := New(srv.URL, AppRole("id", "s3cret"))
	ctx := context.Background()
	if _, err := c.Values(ctx, dev); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	clear(f.issued)
	f.mu.Unlock()
	if _, err := c.Values(ctx, dev); err != nil {
		t.Fatal(err)
	}
	if len(f.logins) != 2 {
		t.Fatalf("logins = %v", f.logins)
	}
}

func TestWrongCredentials(t *testing.T) {
	_, srv := newFake(t)
	c, _ := New(srv.URL, AppRole("id", "wrong"))
	var e *Error
	if _, err := c.Values(context.Background(), dev); !errors.As(err, &e) || e.Code != "invalid_credentials" {
		t.Fatalf("wrong secret: %v", err)
	}
}

func TestOIDCAsksForAFreshTokenAtEachSignIn(t *testing.T) {
	f, srv := newFake(t)
	n := 0
	c, _ := New(srv.URL, OIDC("acme", func(context.Context) (string, error) {
		n++
		return fmt.Sprintf("jwt-%d", n), nil
	}, ""))
	ctx := context.Background()
	if _, err := c.Values(ctx, Ref{Org: "acme", Project: "web", Environment: "dev"}); err != nil {
		t.Fatal(err)
	}
	// OIDC tokens are not renewable: near expiry the client signs in again.
	c.mu.Lock()
	c.tok.expires = time.Now().Add(time.Millisecond)
	c.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	if _, err := c.Values(ctx, dev); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.oidcJWT, []string{"jwt-1", "jwt-2"}) || f.renewals != 0 {
		t.Fatalf("oidc tokens %v, renewals %d", f.oidcJWT, f.renewals)
	}
}

func TestNewRefusesBadInput(t *testing.T) {
	if _, err := New("ftp://x", AppRole("a", "b")); err == nil {
		t.Fatal("ftp server accepted")
	}
	if _, err := New("https://x", nil); err == nil {
		t.Fatal("nil credentials accepted")
	}
	c, _ := New("https://x", AppRole("a", "b"))
	if _, err := c.Values(context.Background(), Ref{Project: "web"}); err == nil {
		t.Fatal("Ref without environment accepted")
	}
}

func TestLookupPrefersTheShallowestFolder(t *testing.T) {
	vs := &Values{Values: []Value{
		{Folder: "/a/b", Key: "K", Text: "deep"}, {Folder: "/a", Key: "K", Text: "mid"}, {Folder: "/z", Key: "K", Text: "other"},
	}}
	if v, _ := vs.Lookup("K"); v.Text != "mid" {
		t.Fatalf("Lookup = %+v", v)
	}
}
