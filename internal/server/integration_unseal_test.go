package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/seal"
)

type rootKeyView struct {
	Custody     string `json:"custody"`
	Source      string `json:"source"`
	Fingerprint string `json:"fingerprint"`
	Shares      int    `json:"shares"`
	Threshold   int    `json:"threshold"`
}

type unsealView struct {
	Sealed    bool   `json:"sealed"`
	Threshold int    `json:"threshold"`
	Provided  int    `json:"provided"`
	Admin     string `json:"admin"`
}

type switchView struct {
	SwitchID string   `json:"switch_id"`
	RootKey  string   `json:"root_key"`
	Shares   []string `json:"shares"`
}

// restart opens the instance again with cfg, as a server restart would.
func restart(t *testing.T, cfg config.Config) (*httptest.Server, error) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	d, closeAll, err := Open(context.Background(), cfg, log)
	if err != nil {
		return nil, err
	}
	h, _ := Routes(d)
	srv := httptest.NewServer(h)
	testConfigs.Store(srv.URL, cfg)
	t.Cleanup(func() {
		srv.Close()
		closeAll()
	})
	return srv, nil
}

func TestIntegrationManualUnseal(t *testing.T) {
	t.Parallel()
	srv, deps := testServerDeps(t)
	cfg, _ := testConfigs.Load(srv.URL)
	auto := cfg.(config.Config)
	admin := setupBackupAdmin(t, srv)
	c, o := admin.c, admin.o
	c.must("POST", o+"/projects", map[string]any{"name": "web", "environments": []map[string]string{{"name": "prod", "color": "indigo"}}}, nil)
	prod := o + "/projects/web/environments/prod"
	c.must("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "TOKEN", "value_type": "text", "value": "tok"},
	}}, nil)

	var rk rootKeyView
	c.must("GET", "/instance/root-key", nil, &rk)
	if rk.Custody != "auto" || rk.Source != "env" || rk.Fingerprint != admin.fingerprint || rk.Shares != 0 {
		t.Fatalf("root key: %+v", rk)
	}
	newClient(t, srv).expect(http.StatusUnauthorized, "unauthenticated", "GET", "/instance/root-key", nil)
	c.expect(http.StatusConflict, "custody_unchanged", "POST", "/instance/root-key/switch", map[string]any{"custody": "auto"})
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.shares", "invalid_shares", "POST", "/instance/root-key/switch", map[string]any{"custody": "manual", "shares": 11, "threshold": 3})
	c.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.threshold", "invalid_shares", "POST", "/instance/root-key/switch", map[string]any{"custody": "manual", "shares": 3, "threshold": 4})

	// Switching needs a recent proof of identity.
	env := &identityEnv{deps: deps}
	env.staleVerification(c)
	c.expect(http.StatusForbidden, "reauth_required", "POST", "/instance/root-key/switch", map[string]any{"custody": "manual", "shares": 5, "threshold": 3})
	c.must("POST", "/auth/reauth", map[string]string{"password": backupPW}, nil)

	// Preparing changes nothing until confirmed.
	var sw switchView
	c.must("POST", "/instance/root-key/switch", map[string]any{"custody": "manual", "shares": 5, "threshold": 3}, &sw)
	if len(sw.Shares) != 5 || sw.RootKey != "" || sw.SwitchID == "" {
		t.Fatalf("switch: %d shares, key %v", len(sw.Shares), sw.RootKey != "")
	}
	sw0 := sw
	c.must("GET", "/instance/root-key", nil, &rk)
	if rk.Custody != "auto" {
		t.Fatalf("switched before confirming: %+v", rk)
	}
	c.expect(http.StatusConflict, "switch_expired", "POST", "/instance/root-key/switch/nope", nil)
	c.must("POST", "/instance/root-key/switch/"+sw.SwitchID, nil, &rk)
	if rk.Custody != "manual" || rk.Shares != 5 || rk.Threshold != 3 || rk.Source != "env" {
		t.Fatalf("after switch: %+v", rk)
	}
	c.expect(http.StatusConflict, "switch_expired", "POST", "/instance/root-key/switch/"+sw.SwitchID, nil)
	if ev := auditEvents(c, "/instance/audit", "instance.custody"); len(ev) != 1 || ev[0].Detail["custody"] != "manual" || ev[0].Detail["threshold"] != float64(3) {
		t.Fatalf("custody audit: %+v", ev)
	}

	// The key may not stay in the deployment.
	if _, err := restart(t, auto); !errors.Is(err, ErrKeyWithManualUnseal) {
		t.Fatalf("restart with the key: %v", err)
	}
	manual := auto
	manual.MasterKey = ""
	sealed, err := restart(t, manual)
	if err != nil {
		t.Fatal(err)
	}
	s := newClient(t, sealed)
	var meta struct {
		Sealed bool `json:"sealed"`
	}
	s.must("GET", "/meta", nil, &meta)
	if !meta.Sealed {
		t.Fatal("not sealed")
	}
	s.expect(http.StatusServiceUnavailable, "sealed", "POST", "/auth/login", map[string]string{"username": "alice", "password": backupPW})
	var st unsealView
	s.must("GET", "/unseal", nil, &st)
	if !st.Sealed || st.Threshold != 3 || st.Provided != 0 || st.Admin != "" {
		t.Fatalf("status: %+v", st)
	}

	// Only an instance administrator, signed in with the password, enters
	// or drops shares.
	s.expect(http.StatusUnauthorized, "unseal_login_required", "POST", "/unseal", map[string]string{"share": sw.Shares[0]})
	s.expect(http.StatusUnauthorized, "unseal_login_required", "DELETE", "/unseal", nil)
	s.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/unseal/login", map[string]string{"username": "alice", "password": "wrong-password"})
	s.must("POST", "/unseal/login", map[string]string{"username": "alice", "password": backupPW}, &st)
	if st.Admin != "alice" || st.Provided != 0 {
		t.Fatalf("after sign-in: %+v", st)
	}
	s.must("GET", "/unseal", nil, &st)
	if st.Admin != "alice" {
		t.Fatalf("sign-in not kept: %+v", st)
	}

	// Shares of another key are found out once enough are entered.
	other, _ := seal.Split(crypto.NewKey(), 3, 3)
	for i, sh := range other {
		if i < 2 {
			s.must("POST", "/unseal", map[string]string{"share": sh}, &st)
			continue
		}
		s.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.share", "wrong_root_key", "POST", "/unseal", map[string]string{"share": sh})
	}
	s.must("GET", "/unseal", nil, &st)
	if st.Provided != 0 {
		t.Fatalf("wrong shares kept: %+v", st)
	}
	s.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.share", "invalid_share", "POST", "/unseal", map[string]string{"share": "ABCD-EFGH"})
	s.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.key", "key_or_share", "POST", "/unseal", map[string]string{})

	s.must("POST", "/unseal", map[string]string{"share": sw.Shares[4]}, &st)
	s.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.share", "share_duplicate", "POST", "/unseal", map[string]string{"share": sw.Shares[4]})
	s.must("DELETE", "/unseal", nil, &st)
	if st.Provided != 0 {
		t.Fatalf("reset: %+v", st)
	}
	for i, sh := range []string{sw.Shares[4], sw.Shares[0], sw.Shares[2]} {
		s.must("POST", "/unseal", map[string]string{"share": sh}, &st)
		if st.Sealed != (i < 2) || (i < 2 && st.Provided != i+1) {
			t.Fatalf("after share %d: %+v", i, st)
		}
	}
	s.expect(http.StatusConflict, "not_sealed", "POST", "/unseal", map[string]string{"share": sw.Shares[1]})
	s.login("alice", backupPW)
	// Failures: the password, the shares of another key, the malformed share.
	var failed []string
	for _, ev := range auditEvents(s, "/instance/audit", "instance.unseal") {
		if ev.Result == "failure" {
			failed = append(failed, ev.Detail["method"].(string)+":"+ev.Actor)
		}
	}
	slices.Sort(failed)
	if want := []string{"login:alice", "shares:alice", "shares:alice"}; !slices.Equal(failed, want) {
		t.Fatalf("failed unseal events = %v, want %v", failed, want)
	}
	var e envView
	s.must("GET", prod, nil, &e)
	var revealed struct {
		Value string `json:"value"`
	}
	tok, _ := e.secret("TOKEN")
	s.must("POST", o+"/secrets/"+tok+"/reveal", map[string]any{"purpose": "show"}, &revealed)
	if revealed.Value != "tok" {
		t.Fatalf("value after unseal: %q", revealed.Value)
	}

	// The whole key unseals too.
	sealed2, err := restart(t, manual)
	if err != nil {
		t.Fatal(err)
	}
	s2 := newClient(t, sealed2)
	s2.must("POST", "/unseal/login", map[string]string{"username": "alice", "password": backupPW}, nil)
	s2.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.key", "invalid_root_key", "POST", "/unseal", map[string]string{"key": "nope"})
	s2.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.key", "wrong_root_key", "POST", "/unseal", map[string]string{"key": crypto.NewKey().Base64()})
	s2.must("POST", "/unseal", map[string]string{"key": auto.MasterKey}, &st)
	if st.Sealed {
		t.Fatal("whole key did not unseal")
	}
	results := func() []string {
		var out []string
		for _, ev := range auditEvents(s, "/instance/audit", "instance.unseal") {
			out = append(out, ev.Result+":"+ev.Detail["method"].(string))
		}
		return out
	}()
	if !slices.Equal(results, []string{"success:key", "failure:key", "failure:key", "success:shares", "failure:shares", "failure:shares", "failure:login"}) {
		t.Fatalf("unseal audit: %v", results)
	}

	// Back to automatic custody: the key is handed out to set in the deployment.
	sw = switchView{}
	s.must("POST", "/instance/root-key/switch", map[string]any{"custody": "auto"}, &sw)
	if sw.RootKey != auto.MasterKey || len(sw.Shares) != 0 {
		t.Fatal("switch to auto did not hand out the root key")
	}
	s.must("POST", "/instance/root-key/switch/"+sw.SwitchID, nil, &rk)
	if rk.Custody != "auto" || rk.Source != "none" || rk.Shares != 0 {
		t.Fatalf("after switching back: %+v", rk)
	}
	if _, err := restart(t, manual); err == nil {
		t.Fatal("automatic custody started without a key")
	}
	back, err := restart(t, auto)
	if err != nil {
		t.Fatalf("restart with the key: %v", err)
	}

	// Kept whole now, the shares handed out before still unseal, with the
	// number of shares their own set needs.
	shares := sw0.Shares
	b := newClient(t, back)
	b.login("alice", backupPW)
	b.must("POST", "/auth/reauth", map[string]string{"password": backupPW}, nil)
	sw = switchView{}
	b.must("POST", "/instance/root-key/switch", map[string]any{"custody": "manual"}, &sw)
	b.must("POST", "/instance/root-key/switch/"+sw.SwitchID, nil, &rk)
	if rk.Custody != "manual" || rk.Shares != 0 {
		t.Fatalf("manual, whole key: %+v", rk)
	}
	sealed3, err := restart(t, manual)
	if err != nil {
		t.Fatal(err)
	}
	s3 := newClient(t, sealed3)
	s3.must("POST", "/unseal/login", map[string]string{"username": "alice", "password": backupPW}, nil)
	s3.must("POST", "/unseal", map[string]string{"share": shares[1]}, &st)
	if !st.Sealed || st.Provided != 1 || st.Threshold != 3 {
		t.Fatalf("earlier share: %+v", st)
	}
	// A share of another set is refused and the entered ones stay.
	foreign, _ := seal.Split(crypto.NewKey(), 2, 2)
	s3.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.share", "share_other_set", "POST", "/unseal", map[string]string{"share": foreign[0]})
	s3.must("POST", "/unseal", map[string]string{"share": shares[3]}, &st)
	s3.must("POST", "/unseal", map[string]string{"share": shares[2]}, &st)
	if st.Sealed {
		t.Fatalf("earlier shares did not unseal: %+v", st)
	}
}
