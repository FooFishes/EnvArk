package providers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/nacl/box"
)

type recorded struct {
	Method, Path, Auth, Type string
	Body                     []byte
}

type fake struct {
	mu   sync.Mutex
	reqs []recorded
	srv  *httptest.Server
}

func newFake(t *testing.T, h func(w http.ResponseWriter, r *http.Request, body []byte)) *fake {
	f := &fake{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs = append(f.reqs, recorded{r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), r.Header.Get("Content-Type"), b})
		f.mu.Unlock()
		h(w, r, b)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func open(t *testing.T, p Provider, config any, credential string) Pusher {
	t.Helper()
	raw, _ := json.Marshal(config)
	norm, bad := p.Validate(raw)
	if bad != nil {
		t.Fatalf("validate: %v", bad)
	}
	ps, err := p.Open(norm, credential)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func TestGitHubSealsValuesToTheRepositoryKey(t *testing.T) {
	pub, priv, _ := box.GenerateKey(rand.Reader)
	var got []byte
	f := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/public-key"):
			_ = json.NewEncoder(w).Encode(map[string]string{"key_id": "k1", "key": base64.StdEncoding.EncodeToString(pub[:])})
		case r.Method == http.MethodPut:
			var b struct{ EncryptedValue, KeyID string }
			_ = json.Unmarshal(body, &struct {
				E *string `json:"encrypted_value"`
				K *string `json:"key_id"`
			}{&b.EncryptedValue, &b.KeyID})
			sealed, _ := base64.StdEncoding.DecodeString(b.EncryptedValue)
			got, _ = box.OpenAnonymous(nil, sealed, pub, priv)
			if b.KeyID != "k1" {
				t.Errorf("key_id = %q", b.KeyID)
			}
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	p := open(t, GitHub{}, GitHubConfig{Repository: "octo/app", Environment: "production", APIURL: f.srv.URL}, "tok")
	ctx := context.Background()
	if err := p.Put(ctx, Value{Name: "API_KEY", Data: []byte("s3cret")}); err != nil {
		t.Fatal(err)
	}
	if string(got) != "s3cret" {
		t.Fatalf("decrypted %q", got)
	}
	if err := p.Put(ctx, Value{Name: "CERT", Data: []byte{0, 1, 2}, File: true}); err != nil {
		t.Fatal(err)
	}
	if string(got) != "AAEC" {
		t.Fatalf("file value sent as %q, want Base64", got)
	}
	if err := p.Delete(ctx, "GONE"); err != nil {
		t.Fatalf("deleting a missing secret: %v", err)
	}
	want := "/repos/octo/app/environments/production/secrets/API_KEY"
	if f.reqs[1].Path != want || f.reqs[1].Auth != "Bearer tok" {
		t.Fatalf("request %+v, want path %s", f.reqs[1], want)
	}
	// The public key is fetched once per pusher.
	n := 0
	for _, r := range f.reqs {
		if strings.HasSuffix(r.Path, "/public-key") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("public key fetched %d times", n)
	}
}

func TestGitHubNameAndValueRules(t *testing.T) {
	g := GitHub{}
	for name, want := range map[string]string{"API_KEY": "", "github_token": "name_reserved", "GITHUB_X": "name_reserved"} {
		if got := g.CheckName(name); got != want {
			t.Errorf("CheckName(%q) = %q, want %q", name, got, want)
		}
	}
	if g.CheckValue(Value{Data: make([]byte, githubMaxValue+1)}) != "value_too_large" {
		t.Error("oversized value accepted")
	}
	if _, bad := g.Validate(json.RawMessage(`{"repository":"no-slash"}`)); bad["repository"] == "" {
		t.Error("repository without owner accepted")
	}
}

func TestGitHubMapsStatusesToReasons(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) { w.WriteHeader(http.StatusForbidden) })
	p := open(t, GitHub{}, GitHubConfig{Repository: "octo/app", APIURL: f.srv.URL}, "tok")
	if err := p.Test(context.Background()); ReasonOf(err) != ReasonDenied {
		t.Fatalf("reason %q (%v)", ReasonOf(err), err)
	}
	// Without an environment, secrets belong to the repository.
	if got := f.reqs[0].Path; got != "/repos/octo/app/actions/secrets/public-key" {
		t.Fatalf("repository secrets at %s", got)
	}
}

func TestJenkinsReplacesOrCreatesCredentials(t *testing.T) {
	existing := map[string]bool{"OLD": true}
	f := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/config.xml"):
			id := strings.TrimSuffix(p[strings.LastIndex(p, "/credential/")+len("/credential/"):], "/config.xml")
			if !existing[id] {
				w.WriteHeader(http.StatusNotFound)
			}
		case strings.HasSuffix(p, "/doDelete"):
			w.WriteHeader(http.StatusNotFound)
		}
	})
	p := open(t, Jenkins{}, JenkinsConfig{URL: f.srv.URL + "/", Folder: "team/app"}, "bot:tok")
	ctx := context.Background()
	if err := p.Put(ctx, Value{Name: "OLD", Data: []byte("v")}); err != nil {
		t.Fatal(err)
	}
	if err := p.Put(ctx, Value{Name: "KEYSTORE", Data: []byte{9, 9}, File: true, FileName: "release.jks"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(ctx, "MISSING"); err != nil {
		t.Fatal(err)
	}
	store := "/job/team/job/app/credentials/store/folder/domain/_"
	wantPaths := []string{store + "/credential/OLD/config.xml", store + "/credential/KEYSTORE/config.xml", store + "/createCredentials", store + "/credential/MISSING/doDelete"}
	for i, w := range wantPaths {
		if f.reqs[i].Path != w {
			t.Fatalf("request %d: %s, want %s", i, f.reqs[i].Path, w)
		}
	}
	if !strings.HasPrefix(f.reqs[0].Auth, "Basic ") || f.reqs[0].Type != "application/xml" {
		t.Fatalf("headers %+v", f.reqs[0])
	}
	var file struct {
		FileName    string `xml:"fileName"`
		SecretBytes string `xml:"secretBytes"`
		ID          string `xml:"id"`
	}
	if err := xml.Unmarshal(f.reqs[2].Body, &file); err != nil {
		t.Fatal(err)
	}
	if file.ID != "KEYSTORE" || file.FileName != "release.jks" || file.SecretBytes != "CQk=" {
		t.Fatalf("file credential %+v", file)
	}
}

func TestCloudflarePutsWorkerSecrets(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {})
	old := cloudflareBase
	cloudflareBase = f.srv.URL
	t.Cleanup(func() { cloudflareBase = old })
	account := strings.Repeat("a", 32)
	p := open(t, Cloudflare{}, CloudflareConfig{AccountID: strings.ToUpper(account), Script: "api"}, "tok")
	if err := p.Put(context.Background(), Value{Name: "DB_URL", Data: []byte("postgres://")}); err != nil {
		t.Fatal(err)
	}
	r := f.reqs[0]
	if r.Method != http.MethodPut || r.Path != "/accounts/"+account+"/workers/scripts/api/secrets" {
		t.Fatalf("request %+v", r)
	}
	var body map[string]string
	_ = json.Unmarshal(r.Body, &body)
	if body["name"] != "DB_URL" || body["text"] != "postgres://" || body["type"] != "secret_text" {
		t.Fatalf("body %v", body)
	}
}

func TestUnreachablePlatform(t *testing.T) {
	p := open(t, Jenkins{}, JenkinsConfig{URL: "http://127.0.0.1:1"}, "u:t")
	err := p.Test(context.Background())
	if ReasonOf(err) != ReasonUnreachable {
		t.Fatalf("reason %q (%v)", ReasonOf(err), err)
	}
	// The detail is what the network said; the console words the reason itself.
	if d := DetailOf(err); strings.Contains(d, ReasonUnreachable) || !strings.Contains(d, "127.0.0.1:1") {
		t.Fatalf("detail %q", d)
	}
}
