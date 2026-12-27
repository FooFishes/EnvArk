// Package gateway is the gateway side of envarkd --gateway: it keeps one
// mTLS connection to the gateway port of the server and connects to
// databases in its network when the server asks.
//
// The registration (address of the gateway port, the gateway CA, the
// certificate and its key) is kept in one file readable only by its owner.
package gateway

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/hashicorp/yamux"

	"github.com/FooFishes/EnvArk/internal/gateway/wire"
)

// Registration is what a gateway keeps after registering.
type Registration struct {
	// Server is the EnvArk server the gateway registered with.
	Server string `json:"server"`
	Org    string `json:"org"`
	Name   string `json:"name"`
	// Addr is host:port of the gateway port.
	Addr string `json:"addr"`
	// CA is the DER certificate of the gateway CA.
	CA []byte `json:"ca"`
	// Cert and Key are the DER client certificate and its PKCS #8 key.
	Cert []byte `json:"cert"`
	Key  []byte `json:"key"`
}

// Load reads a registration.
func Load(path string) (*Registration, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Registration
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

// Save writes a registration atomically, readable only by its owner.
func (r *Registration) Save(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// NewKey makes the key of a certificate and the DER request for it.
func NewKey() (key, csr []byte, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	csr, err = x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "envark-gateway"}}, k)
	if err != nil {
		return nil, nil, err
	}
	key, err = x509.MarshalPKCS8PrivateKey(k)
	return key, csr, err
}

// Gateway runs a registered gateway.
type Gateway struct {
	// Path is the registration file; renewals are written back to it.
	Path    string
	Log     *slog.Logger
	Version string
	// Allow limits the addresses the server may ask for; empty allows any.
	Allow []netip.Prefix

	mu  sync.Mutex
	reg *Registration
}

// Run connects and reconnects until ctx ends. It returns at once when the
// server refuses the certificate for good.
func (g *Gateway) Run(ctx context.Context) error {
	reg, err := Load(g.Path)
	if err != nil {
		return err
	}
	g.reg = reg
	backoff := time.Second
	for {
		start := time.Now()
		err := g.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrRefused) {
			return err
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		g.Log.Warn("gateway disconnected", "error", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

// ErrRefused ends Run: the server no longer accepts the gateway's certificate.
var ErrRefused = i18n.NewError(
	"the server refused this gateway's certificate; the gateway may have been deleted. Register it again",
	"服务端拒绝了这个网关的证书，网关可能已被删除，请重新注册")

func (g *Gateway) current() *Registration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reg
}

func (g *Gateway) tlsConfig(reg *Registration) (*tls.Config, error) {
	ca, err := x509.ParseCertificate(reg.CA)
	if err != nil {
		return nil, err
	}
	key, err := x509.ParsePKCS8PrivateKey(reg.Key)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{reg.Cert}, PrivateKey: key}},
		RootCAs:      pool,
		ServerName:   wire.ServerName,
		NextProtos:   []string{wire.ALPN},
		MinVersion:   tls.VersionTLS13,
	}, nil
}

// session runs one connection until it breaks.
func (g *Gateway) session(ctx context.Context) error {
	reg := g.current()
	cfg, err := g.tlsConfig(reg)
	if err != nil {
		return err
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}, Config: cfg}
	c, err := d.DialContext(ctx, "tcp", reg.Addr)
	if err != nil {
		return err
	}
	mcfg := yamux.DefaultConfig()
	mcfg.LogOutput = io.Discard
	mcfg.KeepAliveInterval = 30 * time.Second
	mux, err := yamux.Server(c, mcfg)
	if err != nil {
		_ = c.Close()
		return err
	}
	defer mux.Close()
	// The server checks the certificate after the handshake and closes the
	// connection when it refuses it: the hello is where that shows.
	if err := g.hello(mux); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, yamux.ErrSessionShutdown) {
			return ErrRefused
		}
		return err
	}
	g.Log.Info("gateway connected", "name", reg.Name, "server", reg.Addr)

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go g.renewLoop(sctx, mux)
	go func() {
		<-sctx.Done()
		_ = mux.Close()
	}()
	for {
		st, err := mux.AcceptStream()
		if err != nil {
			return err
		}
		go g.serve(ctx, st)
	}
}

func (g *Gateway) hello(mux *yamux.Session) error {
	host, _ := os.Hostname()
	_, err := g.call(mux, wire.Request{Op: wire.OpHello, Version: g.Version, Hostname: host})
	return err
}

func (g *Gateway) call(mux *yamux.Session, req wire.Request) (wire.Reply, error) {
	st, err := mux.OpenStream()
	if err != nil {
		return wire.Reply{}, err
	}
	defer st.Close()
	_ = st.SetDeadline(time.Now().Add(wire.HeaderTimeout))
	var rep wire.Reply
	if err := wire.Write(st, req); err != nil {
		return rep, err
	}
	if err := wire.Read(st, &rep); err != nil {
		return rep, err
	}
	if !rep.OK {
		return rep, errors.New(rep.Error)
	}
	return rep, nil
}

// renewLoop replaces the certificate when it nears expiry, checking hourly.
func (g *Gateway) renewLoop(ctx context.Context, mux *yamux.Session) {
	for {
		if err := g.maybeRenew(mux); err != nil {
			g.Log.Warn("renew gateway certificate", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func (g *Gateway) maybeRenew(mux *yamux.Session) error {
	reg := g.current()
	leaf, err := x509.ParseCertificate(reg.Cert)
	if err != nil {
		return err
	}
	if time.Until(leaf.NotAfter) > wire.RenewBefore {
		return nil
	}
	key, csr, err := NewKey()
	if err != nil {
		return err
	}
	rep, err := g.call(mux, wire.Request{Op: wire.OpRenew, CSR: csr})
	if err != nil {
		return err
	}
	next := *reg
	next.Cert, next.Key = rep.Cert, key
	if err := next.Save(g.Path); err != nil {
		return err
	}
	g.mu.Lock()
	g.reg = &next
	g.mu.Unlock()
	g.Log.Info("gateway certificate renewed")
	return nil
}

// serve answers a stream the server opened.
func (g *Gateway) serve(ctx context.Context, st net.Conn) {
	_ = st.SetDeadline(time.Now().Add(wire.HeaderTimeout))
	var req wire.Request
	if err := wire.Read(st, &req); err != nil || req.Op != wire.OpDial {
		_ = st.Close()
		return
	}
	target, err := g.dial(ctx, req.Addr)
	if err != nil {
		g.Log.Info("gateway dial failed", "addr", req.Addr, "error", err)
		_ = wire.Write(st, wire.Reply{Error: err.Error()})
		_ = st.Close()
		return
	}
	if err := wire.Write(st, wire.Reply{OK: true}); err != nil {
		_ = st.Close()
		_ = target.Close()
		return
	}
	_ = st.SetDeadline(time.Time{})
	g.Log.Debug("gateway carrying", "addr", req.Addr)
	pipe(st, target)
}

// dial connects to addr, refusing addresses outside Allow.
func (g *Gateway) dial(ctx context.Context, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, wire.DialTimeout)
	defer cancel()
	var r net.Resolver
	ips, err := r.LookupNetIP(dctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var last error = fmt.Errorf("%s is not allowed by this gateway", host)
	for _, ip := range ips {
		if !g.allowed(ip.Unmap()) {
			continue
		}
		var d net.Dialer
		c, err := d.DialContext(dctx, "tcp", net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

func (g *Gateway) allowed(ip netip.Addr) bool {
	if len(g.Allow) == 0 {
		return true
	}
	for _, p := range g.Allow {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		// TCP half-closes with CloseWrite; closing a yamux stream is a
		// half-close too, and its reads go on.
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
	_ = a.Close()
	_ = b.Close()
}

// Register exchanges a one-time token for the gateway's certificate at the
// EnvArk server at serverURL. Plain http is refused except on this machine,
// since the token would travel in the clear.
func Register(ctx context.Context, serverURL, token string) (*Registration, error) {
	base, err := url.Parse(strings.TrimRight(strings.TrimSpace(serverURL), "/"))
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, i18n.NewError("--server must be the address of the EnvArk server, e.g. https://envark.example.com", "--server 要写 EnvArk 服务端的地址，例如 https://envark.example.com")
	}
	if base.Scheme == "http" && !loopback(base.Hostname()) {
		return nil, i18n.NewError("--server must use https; otherwise the registration token would be sent in plain text", "--server 要用 https，否则注册令牌会以明文传输")
	}
	key, csr, err := NewKey()
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{"token": strings.TrimSpace(token), "csr": csr})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String()+"/api/v1/gateways/register", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		var p struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}
		_ = json.Unmarshal(raw, &p)
		switch p.Code {
		case "invalid_gateway_token":
			return nil, i18n.NewError("the registration token is invalid, used or expired; generate a new one in the web console", "注册令牌无效、已使用或已过期，请在 Web 控制台重新生成")
		case "gateway_port_off":
			return nil, i18n.NewError("the gateway port of the server is not enabled (ENVARK_GATEWAY_ADDR)", "服务端没有开启网关端口（ENVARK_GATEWAY_ADDR）")
		case "name_taken":
			return nil, i18n.NewError("a gateway with this name already exists; choose “Register again” for it in the web console", "同名的内网网关已存在，请在 Web 控制台对它「重新注册」")
		}
		return nil, i18n.Errorf("registration failed: %s %s", "注册失败：%s %s", res.Status, p.Detail)
	}
	var out struct {
		Name string `json:"name"`
		Org  string `json:"org"`
		Addr string `json:"addr"`
		CA   []byte `json:"ca"`
		Cert []byte `json:"cert"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &Registration{Server: base.String(), Org: out.Org, Name: out.Name, Addr: out.Addr, CA: out.CA, Cert: out.Cert, Key: key}, nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// ParseAllow reads --allow values: CIDR ranges or single addresses.
func ParseAllow(values []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if p, err := netip.ParsePrefix(part); err == nil {
				out = append(out, p.Masked())
				continue
			}
			a, err := netip.ParseAddr(part)
			if err != nil {
				return nil, i18n.Errorf("--allow %q is not a CIDR range or an IP address", "--allow 的 %q 不是 CIDR 或 IP 地址", part)
			}
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out, nil
}
