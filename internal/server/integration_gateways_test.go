package server

// End-to-end test of gateways: an administrator adds a gateway in the Web
// console, envarkd registers with the one-time token and connects, and a
// database connection reaches PostgreSQL through it. It skips without
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	agentgw "github.com/FooFishes/EnvArk/internal/agent/gateway"
	"github.com/FooFishes/EnvArk/internal/testenv"
)

type gatewayRow struct {
	Name      string `json:"name"`
	Online    bool   `json:"online"`
	Version   string `json:"version"`
	Databases int    `json:"databases"`
}

func (c *client) gateways(o string) (bool, map[string]gatewayRow) {
	c.t.Helper()
	var out struct {
		Enabled  bool         `json:"enabled"`
		Gateways []gatewayRow `json:"gateways"`
	}
	c.must("GET", o+"/gateways", nil, &out)
	m := map[string]gatewayRow{}
	for _, g := range out.Gateways {
		m[g.Name] = g
	}
	return out.Enabled, m
}

func TestIntegrationGateways(t *testing.T) {
	t.Parallel()
	srv, d := testServerDeps(t)
	admin := setupBackupAdmin(t, srv)
	c, o := admin.c, admin.o
	target, _ := url.Parse(testenv.Get(t).DatabaseURL)
	port, _ := strconv.Atoi(target.Port())
	adminPW, _ := target.User.Password()

	// The port is off: adding a gateway is refused.
	if on, _ := c.gateways(o); on {
		t.Fatal("gateway port on without ENVARK_GATEWAY_ADDR")
	}
	c.expect(http.StatusConflict, "gateway_port_off", "POST", o+"/gateways", map[string]any{"name": "office"})

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	d.Gateways.PublicAddr = addr
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = d.Gateways.Serve(ctx, addr)
	}()
	t.Cleanup(func() {
		stop()
		<-served
	})

	// 添加内网网关: a one-time token, then envarkd registers with it.
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.name", "invalid_gateway_name", "POST", o+"/gateways", map[string]any{"name": "Office"})
	var tok struct {
		Name      string    `json:"name"`
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	c.must("POST", o+"/gateways", map[string]any{"name": "office"}, &tok)
	if !strings.HasPrefix(tok.Token, "egw_") {
		t.Fatalf("token %q", tok.Token)
	}
	reg, err := agentgw.Register(t.Context(), srv.URL, tok.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentgw.Register(t.Context(), srv.URL, tok.Token); err == nil || !strings.Contains(err.Error(), "used or expired") {
		t.Fatalf("token used twice: %v", err)
	}
	path := filepath.Join(t.TempDir(), "gateway.json")
	if err := reg.Save(path); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	gctx, gstop := context.WithCancel(context.Background())
	ran := make(chan error, 1)
	go func() {
		ran <- (&agentgw.Gateway{Path: path, Log: log, Version: "it"}).Run(gctx)
	}()
	defer gstop()
	waitGateway(t, c, o, "office", true)

	// A connection through the gateway; the gateway resolves the host.
	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	dbs := o + "/projects/web/databases"
	conn := map[string]any{
		"kind": "postgres", "host": "localhost", "port": port, "database": strings.TrimPrefix(target.Path, "/"),
		"username": target.User.Username(), "password": adminPW, "gateway": "office",
	}
	c.must("POST", dbs+"/test", conn, nil)
	bad := map[string]any{}
	for k, v := range conn {
		bad[k] = v
	}
	bad["gateway"] = "nowhere"
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.gateway", "gateway_not_found", "POST", dbs+"/test", bad)
	conn["name"] = "main"
	var created struct {
		Gateway string `json:"gateway"`
	}
	c.must("POST", dbs, conn, &created)
	if created.Gateway != "office" {
		t.Fatalf("gateway of the connection: %q", created.Gateway)
	}
	if _, m := c.gateways(o); m["office"].Databases != 1 || m["office"].Version != "it" {
		t.Fatalf("gateways: %+v", m)
	}
	c.expect(http.StatusConflict, "gateway_in_use", "DELETE", o+"/gateways/office", nil)

	// 重新注册 replaces the certificate; the running gateway is refused from then on.
	var again struct {
		Token string `json:"token"`
	}
	c.must("POST", o+"/gateways/office/token", nil, &again)
	next, err := agentgw.Register(t.Context(), srv.URL, again.Token)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ran:
		if err == nil || !strings.Contains(err.Error(), "Register it again") {
			t.Fatalf("old gateway: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the replaced gateway kept running")
	}
	// Offline: the connection fails with the reason.
	c.expect(http.StatusUnprocessableEntity, "platform_unreachable", "POST", dbs+"/test", map[string]any{"kind": "postgres", "name": "main", "host": "localhost", "port": port,
		"database": strings.TrimPrefix(target.Path, "/"), "username": target.User.Username(), "gateway": "office"})
	if !strings.Contains(c.lastError, "office is offline") {
		t.Fatalf("offline detail: %s", c.lastError)
	}
	if err := next.Save(path); err != nil {
		t.Fatal(err)
	}
	g2, g2stop := context.WithCancel(context.Background())
	defer g2stop()
	go func() { _ = (&agentgw.Gateway{Path: path, Log: log, Version: "it"}).Run(g2) }()
	waitGateway(t, c, o, "office", true)
	c.must("POST", dbs+"/test", map[string]any{"kind": "postgres", "name": "main", "host": "localhost", "port": port,
		"database": strings.TrimPrefix(target.Path, "/"), "username": target.User.Username(), "gateway": "office"}, nil)

	// Delete: first the connection, then the gateway, which disconnects.
	c.must("DELETE", dbs+"/main", nil, nil)
	c.must("DELETE", o+"/gateways/office", nil, nil)
	if _, m := c.gateways(o); len(m) != 0 {
		t.Fatalf("gateways after delete: %+v", m)
	}
	for _, want := range []string{"gateway.token_create", "gateway.register", "gateway.delete"} {
		if len(auditEvents(c, o+"/audit", want)) == 0 {
			t.Fatalf("audit lacks %s", want)
		}
	}
}

func waitGateway(t *testing.T, c *client, o, name string, online bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, m := c.gateways(o); m[name].Online == online {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("gateway %s online != %v", name, online)
}
