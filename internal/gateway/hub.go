// Package gateway serves gateways inside private networks (内网网关): an
// envarkd started with --gateway keeps one mTLS connection to the gateway
// port of the server, and the server reaches databases in that network
// through it. The private network opens no inbound port.
//
// The gateway port has its own certificate authority. A gateway registers
// once to get a client certificate, then connects with it alone and renews
// it while connected. Deleting a gateway voids its certificate.
package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/hashicorp/yamux"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/gateway/wire"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Presence: a replica marks its gateways online this long, every heartbeat.
const (
	heartbeat = 30 * time.Second
	onlineFor = 90 * time.Second
)

// Hub accepts gateways on the gateway port and dials through them.
type Hub struct {
	DB   *db.DB
	Keys *seal.Keyring
	Log  *slog.Logger
	// Redis tells the other replicas to drop a gateway's connections; nil
	// with a single replica in tests.
	Redis *redis.Client
	// PublicAddr is host:port where gateways reach the gateway port; it is
	// given to a gateway when it registers. Empty means the port is off.
	PublicAddr string

	caMu sync.Mutex
	ca   *authority

	mu       sync.Mutex
	sessions map[uuid.UUID][]*session
}

type session struct {
	mux   *yamux.Session
	since time.Time
	// serial is the certificate the gateway connected with.
	serial string
}

// dropChannel carries the IDs of gateways deleted or registered again, so
// every replica ends their connections.
const dropChannel = "envark:gateway-drop"

// Enabled reports whether gateways can connect.
func (h *Hub) Enabled() bool { return h != nil && h.PublicAddr != "" }

func (h *Hub) authority(ctx context.Context) (*authority, error) {
	h.caMu.Lock()
	defer h.caMu.Unlock()
	if h.ca != nil {
		return h.ca, nil
	}
	a, err := loadCA(ctx, h.DB, h.Keys)
	if err != nil {
		return nil, err
	}
	h.ca = a
	return a, nil
}

// Serve accepts gateways on addr until ctx ends.
func (h *Hub) Serve(ctx context.Context, addr string) error {
	// Before the instance is set up there is no system key to seal the CA
	// with: wait for it.
	ca, err := h.authority(ctx)
	// A sealed server retries as soon as it is unsealed.
	unsealed := h.Keys.Unsealed()
	for err != nil {
		h.Log.Warn("gateway port waits for the instance", "error", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(30 * time.Second):
		case <-unsealed:
			unsealed = nil
		}
		ca, err = h.authority(ctx)
	}
	cfg := &tls.Config{
		GetCertificate: ca.serverCert,
		ClientAuth:     tls.RequireAndVerifyClientCert,
		ClientCAs:      ca.pool,
		NextProtos:     []string{wire.ALPN},
		MinVersion:     tls.VersionTLS13,
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	h.Log.Info("gateway port listening", "addr", ln.Addr().String())
	go h.beat(ctx)
	go h.listenDrops(ctx)
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		h.closeAll()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		go h.handle(ctx, tls.Server(c, cfg))
	}
}

// handle checks a connecting gateway and serves its session.
func (h *Hub) handle(ctx context.Context, c *tls.Conn) {
	remote := c.RemoteAddr().String()
	hctx, cancel := context.WithTimeout(ctx, wire.HeaderTimeout)
	err := c.HandshakeContext(hctx)
	cancel()
	if err != nil {
		h.Log.Debug("gateway handshake failed", "remote", remote, "error", err)
		_ = c.Close()
		return
	}
	g, err := h.admit(ctx, c.ConnectionState())
	if err != nil {
		h.Log.Warn("gateway refused", "remote", remote, "error", err)
		_ = c.Close()
		return
	}
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.KeepAliveInterval = 30 * time.Second
	mux, err := yamux.Client(c, cfg)
	if err != nil {
		_ = c.Close()
		return
	}
	s := &session{mux: mux, since: time.Now(), serial: serialText(c.ConnectionState().PeerCertificates[0].SerialNumber)}
	h.add(g.ID, s)
	h.Log.Info("gateway connected", "gateway", g.Name, "remote", remote)
	h.mark([]uuid.UUID{g.ID})
	if err := h.DB.GatewayConnected(ctx, gen.GatewayConnectedParams{ID: g.ID, LastAddress: hostOf(remote)}); err != nil {
		h.Log.Error("record gateway connection", "error", err)
	}
	defer func() {
		if h.remove(g.ID, s) {
			// Detach from ctx: the server may be stopping.
			if err := h.DB.GatewayOffline(context.WithoutCancel(ctx), g.ID); err != nil {
				h.Log.Error("record gateway offline", "error", err)
			}
		}
		_ = mux.Close()
		h.Log.Info("gateway disconnected", "gateway", g.Name, "remote", remote)
	}()
	for {
		st, err := mux.AcceptStreamWithContext(ctx)
		if err != nil {
			return
		}
		go h.serveStream(ctx, g.ID, remote, st)
	}
}

// admit finds the gateway of a verified client certificate. The certificate
// must be the gateway's current one, or the one it replaced.
func (h *Hub) admit(ctx context.Context, st tls.ConnectionState) (gen.Gateway, error) {
	if st.NegotiatedProtocol != wire.ALPN || len(st.PeerCertificates) == 0 {
		return gen.Gateway{}, errors.New("not a gateway")
	}
	leaf := st.PeerCertificates[0]
	id, err := uuid.Parse(leaf.Subject.CommonName)
	if err != nil {
		return gen.Gateway{}, errors.New("certificate names no gateway")
	}
	g, err := h.DB.GetGatewayByID(ctx, id)
	if db.IsNotFound(err) {
		return g, errors.New("gateway deleted")
	}
	if err != nil {
		return g, err
	}
	serial := serialText(leaf.SerialNumber)
	switch {
	case serial == g.Serial:
		if g.PrevSerial != nil {
			if err := h.DB.ConfirmGatewaySerial(ctx, gen.ConfirmGatewaySerialParams{ID: g.ID, Serial: serial}); err != nil {
				return g, err
			}
		}
	case g.PrevSerial != nil && serial == *g.PrevSerial:
	default:
		return g, errors.New("certificate replaced")
	}
	return g, nil
}

// serveStream answers a stream the gateway opened.
func (h *Hub) serveStream(ctx context.Context, id uuid.UUID, remote string, st net.Conn) {
	defer st.Close()
	_ = st.SetDeadline(time.Now().Add(wire.HeaderTimeout))
	var req wire.Request
	if err := wire.Read(st, &req); err != nil {
		return
	}
	switch req.Op {
	case wire.OpHello:
		err := h.DB.GatewayConnected(ctx, gen.GatewayConnectedParams{
			ID: id, LastAddress: hostOf(remote), Hostname: clip(req.Hostname, 255), Version: clip(req.Version, 64),
		})
		reply(st, err)
	case wire.OpRenew:
		cert, err := h.renew(ctx, id, req.CSR)
		if err != nil {
			reply(st, err)
			return
		}
		_ = wire.Write(st, wire.Reply{OK: true, Cert: cert})
	default:
		reply(st, fmt.Errorf("unknown op %q", req.Op))
	}
}

func reply(w io.Writer, err error) {
	if err != nil {
		_ = wire.Write(w, wire.Reply{Error: err.Error()})
		return
	}
	_ = wire.Write(w, wire.Reply{OK: true})
}

// renew issues the next certificate of a connected gateway. Until the
// gateway connects with it, the current one keeps working.
func (h *Hub) renew(ctx context.Context, id uuid.UUID, csr []byte) ([]byte, error) {
	ca, err := h.authority(ctx)
	if err != nil {
		return nil, err
	}
	der, serial, notAfter, err := ca.signGateway(csr, id, time.Now())
	if err != nil {
		return nil, err
	}
	if err := h.DB.RenewGateway(ctx, gen.RenewGatewayParams{ID: id, Serial: serial, NotAfter: notAfter}); err != nil {
		return nil, err
	}
	return der, nil
}

func (h *Hub) add(id uuid.UUID, s *session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions == nil {
		h.sessions = map[uuid.UUID][]*session{}
	}
	h.sessions[id] = append(h.sessions[id], s)
}

// remove forgets a session; true when it was the gateway's last here.
func (h *Hub) remove(id uuid.UUID, s *session) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := h.sessions[id]
	for i, x := range list {
		if x == s {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(h.sessions, id)
		return true
	}
	h.sessions[id] = list
	return false
}

// Local lists the gateways connected to this replica.
func (h *Hub) Local() []uuid.UUID {
	if h == nil {
		return []uuid.UUID{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]uuid.UUID, 0, len(h.sessions))
	for id := range h.sessions {
		ids = append(ids, id)
	}
	return ids
}

// beat keeps the gateways connected here marked online.
func (h *Hub) beat(ctx context.Context) {
	t := time.NewTicker(heartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ids := h.Local()
			h.recheck(ctx, ids)
			h.mark(h.Local())
		}
	}
}

func (h *Hub) mark(ids []uuid.UUID) {
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.DB.GatewaysHeartbeat(ctx, gen.GatewaysHeartbeatParams{Seconds: onlineFor.Seconds(), Ids: ids}); err != nil {
		h.Log.Error("gateway heartbeat", "error", err)
	}
}

// pick is the newest live session of a gateway.
func (h *Hub) pick(id uuid.UUID) *session {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := h.sessions[id]
	for i := len(list) - 1; i >= 0; i-- {
		if !list[i].mux.IsClosed() {
			return list[i]
		}
	}
	return nil
}

// Online reports whether a gateway is connected, and since when.
func (h *Hub) Online(id uuid.UUID) (bool, time.Time) {
	if h == nil {
		return false, time.Time{}
	}
	s := h.pick(id)
	if s == nil {
		return false, time.Time{}
	}
	return true, s.since
}

// Drop ends the connections of a deleted or registered-again gateway, on
// every replica.
func (h *Hub) Drop(id uuid.UUID) {
	h.dropLocal(id)
	if h.Redis == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Redis.Publish(ctx, dropChannel, id.String()).Err(); err != nil {
		// The heartbeat finds the stale connection within a minute.
		h.Log.Error("tell replicas to drop a gateway", "gateway", id, "error", err)
	}
}

// listenDrops ends here the connections other replicas dropped.
func (h *Hub) listenDrops(ctx context.Context) {
	if h.Redis == nil {
		return
	}
	for ctx.Err() == nil {
		ps := h.Redis.Subscribe(ctx, dropChannel)
		for msg := range ps.Channel() {
			if id, err := uuid.Parse(msg.Payload); err == nil {
				h.dropLocal(id)
			}
		}
		_ = ps.Close()
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

// recheck ends connections whose gateway was deleted or whose certificate
// was replaced, in case a drop message did not arrive.
func (h *Hub) recheck(ctx context.Context, ids []uuid.UUID) {
	if len(ids) == 0 {
		return
	}
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := h.DB.GatewayCertificates(qctx, ids)
	if err != nil {
		h.Log.Error("check gateway certificates", "error", err)
		return
	}
	valid := make(map[uuid.UUID][]string, len(rows))
	for _, r := range rows {
		valid[r.ID] = []string{r.Serial}
		if r.PrevSerial != nil {
			valid[r.ID] = append(valid[r.ID], *r.PrevSerial)
		}
	}
	h.mu.Lock()
	var stale []*session
	for _, id := range ids {
		for _, s := range h.sessions[id] {
			if !slices.Contains(valid[id], s.serial) {
				stale = append(stale, s)
			}
		}
	}
	h.mu.Unlock()
	for _, s := range stale {
		_ = s.mux.Close()
	}
}

func (h *Hub) dropLocal(id uuid.UUID) {
	h.mu.Lock()
	list := h.sessions[id]
	delete(h.sessions, id)
	h.mu.Unlock()
	for _, s := range list {
		_ = s.mux.Close()
	}
}

func (h *Hub) closeAll() {
	h.mu.Lock()
	all := h.sessions
	h.sessions = nil
	h.mu.Unlock()
	for _, list := range all {
		for _, s := range list {
			_ = s.mux.Close()
		}
	}
}

// Dial connects to addr inside the network of a gateway.
func (h *Hub) Dial(ctx context.Context, id uuid.UUID, name, addr string) (net.Conn, error) {
	s := h.pick(id)
	if s == nil {
		g, err := h.DB.GetGatewayByID(ctx, id)
		if err == nil && g.OnlineUntil != nil && g.OnlineUntil.After(time.Now()) {
			return nil, providers.Fail(providers.ReasonUnreachable, fmt.Errorf("gateway %s is connected to another replica of the server", name))
		}
		return nil, providers.Fail(providers.ReasonUnreachable, fmt.Errorf("gateway %s is offline", name))
	}
	st, err := s.mux.OpenStream()
	if err != nil {
		return nil, providers.Fail(providers.ReasonUnreachable, fmt.Errorf("gateway %s: %w", name, err))
	}
	deadline := time.Now().Add(wire.HeaderTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = st.SetDeadline(deadline)
	var rep wire.Reply
	if err := wire.Write(st, wire.Request{Op: wire.OpDial, Addr: addr}); err == nil {
		err = wire.Read(st, &rep)
	}
	if err != nil {
		_ = st.Close()
		return nil, providers.Fail(providers.ReasonUnreachable, fmt.Errorf("gateway %s: %w", name, err))
	}
	if !rep.OK {
		_ = st.Close()
		return nil, providers.Fail(providers.ReasonUnreachable, fmt.Errorf("gateway %s: %s", name, rep.Error))
	}
	_ = st.SetDeadline(time.Time{})
	return st, nil
}

// Dialer reaches databases through a gateway.
func (h *Hub) Dialer(id uuid.UUID, name string) dbcred.Dialer {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		return h.Dial(ctx, id, name, addr)
	}
}

func hostOf(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}
