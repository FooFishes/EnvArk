package gateway

// These tests run a gateway port and a gateway against PostgreSQL and Redis.
// They run only when ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL are
// set; the database is wiped.

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/hashicorp/yamux"

	agentgw "github.com/FooFishes/EnvArk/internal/agent/gateway"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/gateway/wire"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
	"github.com/FooFishes/EnvArk/internal/seal"
)

type rig struct {
	db    *db.DB
	hub   *Hub
	svc   *Service
	org   uuid.UUID
	redis string
	rdb   *redis.Client
	log   *slog.Logger
}

func setup(t *testing.T) *rig {
	t.Helper()
	dbURL, redisURL := os.Getenv("ENVARK_TEST_DATABASE_URL"), os.Getenv("ENVARK_TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("set ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL to run integration tests")
	}
	ctx := t.Context()
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	d, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if _, err := d.Pool.Exec(ctx, "drop schema public cascade; create schema public"); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	root := crypto.NewKey()
	keys := seal.NewKeyring(root)
	sys, err := keys.WrapSystemKey(crypto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CreateInstance(ctx, gen.CreateInstanceParams{
		Fingerprint: "test", RootKeyCheck: seal.CheckValue(root), RootKeyEscrow: []byte{}, SystemKey: sys, Settings: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	org := uuid.NewV7()
	if err := d.CreateOrg(ctx, gen.CreateOrgParams{ID: org, Slug: "acme", Name: "Acme", MasterKey: []byte{}, Settings: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	ru, err := url.Parse(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	addr := freeAddr(t)
	hub := &Hub{DB: d, Keys: keys, Log: log, Redis: rdb, PublicAddr: addr}
	sctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := hub.Serve(sctx, addr); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return &rig{db: d, hub: hub, svc: &Service{DB: d, Hub: hub}, org: org, redis: ru.Host, rdb: rdb, log: log}
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// enroll registers a gateway and writes its registration file.
func (r *rig) enroll(t *testing.T, name string) (string, uuid.UUID) {
	t.Helper()
	key, csr, err := agentgw.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	reg, err := r.svc.register(t.Context(), r.org, name, nil, csr, nil, "alice")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "gateway.json")
	if err := (&agentgw.Registration{Name: name, Addr: reg.Addr, CA: reg.CA, Cert: reg.Cert, Key: key}).Save(path); err != nil {
		t.Fatal(err)
	}
	g, err := r.db.GetGateway(t.Context(), gen.GetGatewayParams{OrgID: r.org, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return path, g.ID
}

func (r *rig) waitOnline(t *testing.T, id uuid.UUID, want bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if on, _ := r.hub.Online(id); on == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("gateway online = %v, want %v", !want, want)
}

func TestGatewayCarriesConnections(t *testing.T) {
	r := setup(t)
	path, id := r.enroll(t, "office")
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	gw := &agentgw.Gateway{Path: path, Log: log, Version: "test", Allow: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- gw.Run(ctx) }()
	r.waitOnline(t, id, true)

	// The hello records where the gateway runs.
	deadline := time.Now().Add(5 * time.Second)
	for {
		g, err := r.db.GetGatewayByID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if g.Version == "test" && g.LastConnectedAt != nil && g.OnlineUntil != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gateway not recorded: %+v", g)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Redis answers through the tunnel.
	c, err := r.hub.Dial(t.Context(), id, "office", r.redis)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("PING\r\n")); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "+PONG" {
		t.Fatalf("PING through the gateway: %q, %v", line, err)
	}
	_ = c.Close()

	// PostgreSQL logs in through the tunnel; the gateway resolves the host.
	pu, err := url.Parse(os.Getenv("ENVARK_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := pu.User.Password()
	port, _ := strconv.Atoi(pu.Port())
	e, err := dbcred.Open(dbcred.Config{
		Kind: dbcred.Postgres, Host: "localhost", Port: port, Database: strings.TrimPrefix(pu.Path, "/"),
		Username: pu.User.Username(), Password: pw, TLS: dbcred.TLSDisable,
	}, r.hub.Dialer(id, "office"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Test(t.Context()); err != nil {
		t.Fatalf("PostgreSQL through the gateway: %v", err)
	}

	// The gateway refuses addresses outside --allow.
	if _, err := r.hub.Dial(t.Context(), id, "office", "192.0.2.10:6379"); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("dial outside --allow: %v", err)
	}
	// A closed port fails with the gateway's error.
	if _, err := r.hub.Dial(t.Context(), id, "office", freeAddr(t)); err == nil {
		t.Fatal("dial to a closed port succeeded")
	}
	if got := r.hub.Local(); len(got) != 1 || got[0] != id {
		t.Fatalf("local gateways = %v", got)
	}

	// Deleting the gateway disconnects it, and its certificate stops working.
	if err := r.db.DeleteGateway(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	r.hub.Drop(id)
	select {
	case err := <-ran:
		if err == nil || !strings.Contains(err.Error(), "register it again") {
			t.Fatalf("Run after delete: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("gateway kept running after it was deleted")
	}
	cancel()
	if _, err := r.hub.Dial(t.Context(), id, "office", r.redis); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("dial through a deleted gateway: %v", err)
	}
}

// run starts the gateway registered at path; the channel gets Run's error.
func (r *rig) run(t *testing.T, path string, id uuid.UUID) <-chan error {
	t.Helper()
	gw := &agentgw.Gateway{Path: path, Log: r.log, Version: "test", Allow: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	ran := make(chan error, 1)
	go func() { ran <- gw.Run(ctx) }()
	r.waitOnline(t, id, true)
	return ran
}

func expectStopped(t *testing.T, ran <-chan error, within time.Duration) {
	t.Helper()
	select {
	case err := <-ran:
		if err == nil || !strings.Contains(err.Error(), "register it again") {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(within):
		t.Fatal("gateway kept running")
	}
}

func TestGatewayDroppedOnEveryReplica(t *testing.T) {
	r := setup(t)
	// The gateway is connected to r.hub; another replica deletes it.
	other := &Hub{DB: r.db, Keys: r.hub.Keys, Log: r.log, Redis: r.rdb}
	path, id := r.enroll(t, "office")
	ran := r.run(t, path, id)
	if err := r.db.DeleteGateway(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	other.Drop(id)
	expectStopped(t, ran, 15*time.Second)

	// Without the message, the next heartbeat finds a replaced certificate.
	path, id = r.enroll(t, "lab")
	ran = r.run(t, path, id)
	if _, err := r.db.Pool.Exec(t.Context(), "update gateways set serial = 'replaced', prev_serial = null where id = $1", id); err != nil {
		t.Fatal(err)
	}
	r.hub.recheck(t.Context(), r.hub.Local())
	expectStopped(t, ran, 15*time.Second)
}

// hello connects with a certificate and says hello, as a gateway does.
func hello(t *testing.T, addr string, ca, cert, key []byte) error {
	t.Helper()
	caCert, err := x509.ParseCertificate(ca)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.ParsePKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	c, err := tls.Dial("tcp", addr, &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: k}},
		RootCAs:      pool, ServerName: wire.ServerName, NextProtos: []string{wire.ALPN}, MinVersion: tls.VersionTLS13,
	})
	if err != nil {
		return err
	}
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	mux, err := yamux.Server(c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer mux.Close()
	st, err := mux.OpenStream()
	if err != nil {
		return err
	}
	defer st.Close()
	_ = st.SetDeadline(time.Now().Add(5 * time.Second))
	if err := wire.Write(st, wire.Request{Op: wire.OpHello, Version: "test"}); err != nil {
		return err
	}
	var rep wire.Reply
	if err := wire.Read(st, &rep); err != nil {
		return err
	}
	if !rep.OK {
		return errors.New(rep.Error)
	}
	return nil
}

func TestGatewayCertificates(t *testing.T) {
	r := setup(t)
	path, id := r.enroll(t, "office")
	reg, err := agentgw.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := hello(t, reg.Addr, reg.CA, reg.Cert, reg.Key); err != nil {
		t.Fatalf("first certificate: %v", err)
	}

	// A renewal: the old certificate keeps working until the new one is used.
	key, csr, err := agentgw.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	next, err := r.hub.renew(t.Context(), id, csr)
	if err != nil {
		t.Fatal(err)
	}
	if err := hello(t, reg.Addr, reg.CA, reg.Cert, reg.Key); err != nil {
		t.Fatalf("old certificate during renewal: %v", err)
	}
	if err := hello(t, reg.Addr, reg.CA, next, key); err != nil {
		t.Fatalf("new certificate: %v", err)
	}
	if err := hello(t, reg.Addr, reg.CA, reg.Cert, reg.Key); err == nil {
		t.Fatal("old certificate works after the new one was used")
	}

	// Registering the name again replaces the certificate.
	key2, csr2, err := agentgw.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.svc.register(t.Context(), r.org, "office", &id, csr2, nil, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := hello(t, reg.Addr, reg.CA, next, key); err == nil {
		t.Fatal("replaced certificate still works")
	}
	if err := hello(t, reg.Addr, again.CA, again.Cert, key2); err != nil {
		t.Fatalf("re-registered certificate: %v", err)
	}

	// Requests that are not ECDSA, or not signed by their key, are refused.
	if _, err := r.svc.register(t.Context(), r.org, "office", &id, []byte("junk"), nil, "alice"); err == nil {
		t.Fatal("junk request accepted")
	}
	if _, err := r.svc.register(t.Context(), r.org, "Bad Name", nil, csr2, nil, "alice"); err == nil {
		t.Fatal("invalid name accepted")
	}
}

func TestGatewayTokens(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	user := uuid.NewV7()
	acc := &policy.Access{Org: gen.Org{ID: r.org, Slug: "acme"}, Principal: &auth.Principal{UserID: user, Username: "alice"}}
	use := func(token string, csr []byte) (*RegisterOutput, error) {
		in := &RegisterInput{}
		in.Body.Token, in.Body.CSR = token, csr
		return r.svc.registerWithToken(ctx, in)
	}
	_, csr, err := agentgw.NewKey()
	if err != nil {
		t.Fatal(err)
	}

	tok, err := r.svc.issueToken(ctx, acc, "office", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok.Body.Token, "egw_") || time.Until(tok.Body.ExpiresAt) > TokenTTL {
		t.Fatalf("token %+v", tok.Body)
	}
	// A bad request leaves the token for the next try.
	if _, err := use(tok.Body.Token, []byte("junk")); err == nil {
		t.Fatal("junk request accepted")
	}
	out, err := use(tok.Body.Token, csr)
	if err != nil {
		t.Fatal(err)
	}
	if out.Body.Name != "office" || out.Body.Org != "acme" || out.Body.Addr != r.hub.PublicAddr || len(out.Body.Cert) == 0 {
		t.Fatalf("registered %+v", out.Body)
	}
	// Used once only.
	if _, err := use(tok.Body.Token, csr); err == nil || !strings.Contains(err.Error(), "unknown, used or expired") {
		t.Fatalf("second use: %v", err)
	}
	// A token for a new gateway cannot take an existing name.
	dup, err := r.svc.issueToken(ctx, acc, "office", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := use(dup.Body.Token, csr); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("new token for an existing name: %v", err)
	}
	// A token for the gateway replaces its certificate.
	g, err := r.db.GetGateway(ctx, gen.GetGatewayParams{OrgID: r.org, Name: "office"})
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.svc.issueToken(ctx, acc, "office", &g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := use(again.Body.Token, csr); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	after, err := r.db.GetGateway(ctx, gen.GetGatewayParams{OrgID: r.org, Name: "office"})
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != g.ID || after.Serial == g.Serial {
		t.Fatalf("re-register kept %s, serial %s -> %s", after.ID, g.Serial, after.Serial)
	}
	// Expired tokens are refused.
	old, err := r.svc.issueToken(ctx, acc, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Pool.Exec(ctx, "update gateway_tokens set expires_at = now() - interval '1 second' where name = 'lab'"); err != nil {
		t.Fatal(err)
	}
	if _, err := use(old.Body.Token, csr); err == nil {
		t.Fatal("expired token accepted")
	}
	// Tokens of a deleted gateway go with it.
	gone, err := r.svc.issueToken(ctx, acc, "office", &g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.db.DeleteGateway(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := use(gone.Body.Token, csr); err == nil {
		t.Fatal("token of a deleted gateway accepted")
	}
}
