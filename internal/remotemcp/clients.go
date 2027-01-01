package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"
	"uuid"

	"golang.org/x/net/http/httpproxy"

	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// client is an MCP client as it asks for authorization.
type client struct {
	ID   string
	Name string
	// Host is set when the client identified itself by a metadata document
	// it publishes there; the name of any other client is only its claim.
	Host         string
	RedirectURIs []string
}

var errUnknownClient = errors.New("unknown client")

// maxDocument caps a client metadata document.
const maxDocument = 64 << 10

// findClient resolves a client_id: the address of a client metadata document,
// or the id of a client that registered itself.
func (s *Service) findClient(ctx context.Context, id string) (client, error) {
	if strings.HasPrefix(id, "https://") {
		return s.fetchClient(ctx, id)
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return client{}, errUnknownClient
	}
	c, err := s.DB.GetAgentClient(ctx, u)
	if db.IsNotFound(err) {
		return client{}, errUnknownClient
	}
	if err != nil {
		return client{}, err
	}
	return client{ID: id, Name: c.Name, RedirectURIs: c.RedirectUris}, nil
}

// metadata is what EnvArk reads of a client's metadata, whether published as
// a document or sent to register.
type metadata struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
	AuthMethod   string   `json:"token_endpoint_auth_method"`
}

// validDocumentURL checks the form the specification requires of a client_id
// that is an address.
func validDocumentURL(id string) (*url.URL, bool) {
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Contains(id, "#") ||
		u.Path == "" || u.Path == "/" || len(id) > 2048 {
		return nil, false
	}
	for seg := range strings.SplitSeq(u.Path, "/") {
		if seg == "." || seg == ".." {
			return nil, false
		}
	}
	return u, true
}

// fetchClient reads a client metadata document. What exactly went wrong is
// logged, not shown: the address comes from whoever opened the link.
func (s *Service) fetchClient(ctx context.Context, id string) (client, error) {
	u, ok := validDocumentURL(id)
	if !ok {
		return client{}, errUnknownClient
	}
	refuse := func(why string, err error) (client, error) {
		if s.Log != nil {
			s.Log.WarnContext(ctx, "mcp: client metadata document refused", "client_id", id, "reason", why, "err", err)
		}
		return client{}, errUnknownClient
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return client{}, errUnknownClient
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.Fetch.Do(req)
	if err != nil {
		return refuse("fetch", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return refuse("status "+resp.Status, nil)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDocument+1))
	if err != nil || len(raw) > maxDocument {
		return refuse("size", err)
	}
	var m metadata
	if err := json.Unmarshal(raw, &m); err != nil {
		return refuse("not JSON", err)
	}
	if m.ClientID != id {
		return refuse("the document names another client_id", nil)
	}
	if !slices.ContainsFunc(m.RedirectURIs, validRedirect) {
		return refuse("no usable redirect_uris", nil)
	}
	name := cleanText(m.ClientName, 80)
	if name == "" {
		name = u.Host
	}
	return client{ID: id, Name: name, Host: u.Host, RedirectURIs: m.RedirectURIs}, nil
}

// Redirect addresses.

// isLoopback reports whether a redirect leads back to a program on the
// user's own computer: a loopback address, or a scheme a program registered.
func isLoopback(u *url.URL) bool {
	if u.Scheme != "http" {
		return false
	}
	h := u.Hostname()
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// webSchemes are handled by the browser itself and never name a program.
var webSchemes = []string{"http", "https", "javascript", "data", "vbscript", "file", "blob", "about", "ws", "wss", "ftp", "view-source", "filesystem"}

func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || strings.Contains(raw, "#") || u.User != nil || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return false
	}
	switch {
	case u.Scheme == "https":
		return u.Hostname() != ""
	case isLoopback(u):
		return true
	}
	// A private-use scheme of an installed app, e.g. cursor://…
	return u.Scheme != "" && !slices.Contains(webSchemes, u.Scheme)
}

// matchRedirect reports whether the client may be sent back to raw. It must
// equal a registered address, but the port of a loopback address is free, as
// programs listen on whichever port is open (RFC 8252).
func matchRedirect(registered []string, raw string) bool {
	if !validRedirect(raw) {
		return false
	}
	if slices.Contains(registered, raw) {
		return true
	}
	u, _ := url.Parse(raw)
	if !isLoopback(u) {
		return false
	}
	return slices.ContainsFunc(registered, func(r string) bool {
		v, err := url.Parse(r)
		return err == nil && isLoopback(v) && v.Hostname() == u.Hostname() && v.EscapedPath() == u.EscapedPath() && v.RawQuery == u.RawQuery
	})
}

// Registration.

func (s *Service) register(w http.ResponseWriter, r *http.Request) {
	ctx, ip := s.withRequest(r)
	over, err := s.limited(ctx, "register:"+ip, 20, 10*time.Minute)
	if err != nil {
		s.oauthFailed(w, r, err)
		return
	}
	if over {
		oauthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many registrations")
		return
	}
	var m metadata
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxDocument)).Decode(&m); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "the body must be a JSON object")
		return
	}
	if len(m.RedirectURIs) == 0 || len(m.RedirectURIs) > 20 || !allValid(m.RedirectURIs) {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "give 1 to 20 https, loopback or app redirect_uris")
		return
	}
	name := cleanText(m.ClientName, 80)
	if name == "" {
		name = "MCP client"
	}
	id := uuid.NewV7()
	if err := s.DB.DeleteUnusedAgentClients(ctx); err != nil {
		s.oauthFailed(w, r, err)
		return
	}
	if err := s.DB.CreateAgentClient(ctx, gen.CreateAgentClientParams{ID: id, Name: name, RedirectUris: m.RedirectURIs}); err != nil {
		s.oauthFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id": id.String(), "client_id_issued_at": time.Now().Unix(), "client_name": name, "redirect_uris": m.RedirectURIs,
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none", "scope": scopeRead + " " + scopeWrite,
	})
}

func allValid(uris []string) bool {
	return !slices.ContainsFunc(uris, func(u string) bool { return !validRedirect(u) })
}

// Fetching documents.

var errNotPublic = errors.New("not a public address")

// reserved are ranges that netip has no method for and that never hold a
// public server.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	// IPv6 forms that embed an IPv4 address reach what it names.
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("::/96"),
}

func isPublic(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	return !slices.ContainsFunc(reserved, func(p netip.Prefix) bool { return p.Contains(a) })
}

// publicClient fetches from public addresses only, so that a client_id cannot
// make the server read from its own network. The address is checked when
// connecting, after the name was resolved. Redirects are not followed.
//
// Where the deployment sets HTTPS_PROXY, connections go through that proxy
// and it decides what can be reached.
func publicClient() *http.Client {
	direct := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !isPublic(ap.Addr()) {
			return errNotPublic
		}
		return nil
	}}
	t := &http.Transport{DialContext: direct.DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second, DisableKeepAlives: true, ForceAttemptHTTP2: true}
	if p := httpproxy.FromEnvironment(); p.HTTPSProxy != "" {
		proxyFor := p.ProxyFunc()
		plain := &net.Dialer{Timeout: 5 * time.Second}
		proxied := t.Clone()
		proxied.DialContext = plain.DialContext
		proxied.Proxy = func(r *http.Request) (*url.URL, error) { return proxyFor(r.URL) }
		return &http.Client{Transport: &viaProxy{proxied: proxied, direct: t, proxyFor: proxyFor}, CheckRedirect: noRedirect}
	}
	return &http.Client{Transport: t, CheckRedirect: noRedirect}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// viaProxy sends requests through the deployment's proxy, and those that
// NO_PROXY exempts from it directly, still to public addresses only.
type viaProxy struct {
	proxied, direct http.RoundTripper
	proxyFor        func(*url.URL) (*url.URL, error)
}

func (v *viaProxy) RoundTrip(r *http.Request) (*http.Response, error) {
	p, err := v.proxyFor(r.URL)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return v.direct.RoundTrip(r)
	}
	if a, err := netip.ParseAddr(r.URL.Hostname()); err == nil && !isPublic(a) {
		return nil, errNotPublic
	}
	return v.proxied.RoundTrip(r)
}
