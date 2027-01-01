package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestMatchRedirect(t *testing.T) {
	registered := []string{"https://claude.ai/api/mcp/auth_callback", "http://localhost/callback", "http://127.0.0.1:3000/cb?x=1", "cursor://anysphere.cursor-mcp/oauth/callback"}
	for raw, want := range map[string]bool{
		"https://claude.ai/api/mcp/auth_callback":       true,
		"https://claude.ai/api/mcp/auth_callback/":      false,
		"https://claude.ai:8443/api/mcp/auth_callback":  false,
		"https://claude.ai.evil.example/api/mcp":        false,
		"http://localhost:51234/callback":               true,
		"http://localhost:51234/other":                  false,
		"http://127.0.0.1:51234/callback":               false,
		"http://127.0.0.1:9/cb?x=1":                     true,
		"http://127.0.0.1:9/cb":                         false,
		"http://localhost.evil.example/callback":        false,
		"http://localhost@evil.example/callback":        false,
		"cursor://anysphere.cursor-mcp/oauth/callback":  true,
		"cursor://anysphere.cursor-mcp/oauth/callback2": false,
		"": false,
	} {
		if got := matchRedirect(registered, raw); got != want {
			t.Errorf("matchRedirect(%q) = %v", raw, got)
		}
	}
	for _, raw := range []string{"javascript:alert(1)", "data:text/html,x", "http://example.com/cb", "https://a.example/#f", "https://u@a.example/", "/relative", "https:///x", "https://a.example/\n"} {
		if validRedirect(raw) || matchRedirect([]string{raw}, raw) {
			t.Errorf("%q is accepted", raw)
		}
	}
}

func TestIsPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"160.79.104.10": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"0.0.0.0": false, "224.0.0.1": false, "255.255.255.255": false, "::1": false, "::": false, "fe80::1": false, "fd00::1": false,
		"::ffff:127.0.0.1": false, "::ffff:10.0.0.1": false, "64:ff9b::a00:1": false, "2002:a00:1::": false,
	} {
		if got := isPublic(netip.MustParseAddr(addr)); got != want {
			t.Errorf("isPublic(%s) = %v", addr, got)
		}
	}
}

func TestPublicClientRefusesOwnNetwork(t *testing.T) {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(k, "")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the server was reached") }))
	defer srv.Close()
	if _, err := publicClient().Get(srv.URL); !errors.Is(err, errNotPublic) {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchClient(t *testing.T) {
	docs := map[string]any{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/good", http.StatusFound)
			return
		}
		_ = json.NewEncoder(w).Encode(docs[r.URL.Path])
	}))
	defer srv.Close()
	hc := srv.Client()
	hc.CheckRedirect = noRedirect
	s := &Service{Fetch: hc}
	doc := func(path, id string, uris ...string) {
		docs[path] = map[string]any{"client_id": srv.URL + id, "client_name": "Cl\u202eaude", "redirect_uris": uris}
	}
	doc("/good", "/good", "https://claude.ai/cb")
	doc("/moved", "/moved", "https://claude.ai/cb")
	doc("/other", "/good", "https://claude.ai/cb")
	doc("/bad-redirect", "/bad-redirect", "javascript:alert(1)")
	docs["/large"] = strings.Repeat("x", maxDocument+1)

	c, err := s.findClient(context.Background(), srv.URL+"/good")
	if err != nil || c.Name != "Claude" || c.Host != strings.TrimPrefix(srv.URL, "https://") || c.ID != srv.URL+"/good" {
		t.Fatalf("client = %+v, %v", c, err)
	}
	for _, path := range []string{"/moved", "/other", "/bad-redirect", "/large", "/missing", "", "/", "/a/../good", "/good#x"} {
		if _, err := s.findClient(context.Background(), srv.URL+path); !errors.Is(err, errUnknownClient) {
			t.Errorf("%q: %v", path, err)
		}
	}
}

func TestCleanText(t *testing.T) {
	if got := cleanText("  a\n\tb\u200b\u202e\x00 c  ", 10); got != "a b c" {
		t.Errorf("%q", got)
	}
	if got := cleanText("密钥密钥", 2); got != "密钥" {
		t.Errorf("%q", got)
	}
}
