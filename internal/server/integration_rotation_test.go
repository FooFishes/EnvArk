package server

// Root key rotation (encryption#envelope). The test needs
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/FooFishes/EnvArk/internal/backup"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/instance"
)

type rotationView struct {
	RotationID string   `json:"rotation_id"`
	RootKey    string   `json:"root_key"`
	Shares     []string `json:"shares"`
	Threshold  int      `json:"threshold"`
	KitName    string   `json:"kit_file_name"`
	Kit        string   `json:"kit"`
}

func TestIntegrationRootKeyRotation(t *testing.T) {
	t.Parallel()
	srv, d, alice, o := certsSetup(t)
	dev := o + "/projects/web/environments/dev"
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "TOKEN", "value_type": "text", "value": "before-rotation"},
	}}, nil)
	var view envView
	alice.must("GET", dev, nil, &view)
	id, _ := view.secret("TOKEN")

	// A second server of the instance, still on the old root key.
	other := replica(t, srv)
	aliceThere := newClient(t, other)
	aliceThere.login("alice", certsPW)
	inst0, err := d.DB.GetInstance(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var rot rotationView
	alice.must("POST", "/instance/root-key/rotation", nil, &rot)
	if rot.RotationID == "" || rot.RootKey == "" || len(rot.Shares) != 0 || rot.KitName != "envark-recovery-kit.txt" {
		t.Fatalf("rotation = %+v", rot)
	}
	// Nothing changes before the confirmation, and a wrong key is refused.
	if got := alice.reveal(strings.TrimPrefix(o, "/orgs/"), id); got != "before-rotation" {
		t.Fatalf("value before confirming = %q", got)
	}
	alice.expect(http.StatusUnprocessableEntity, "validation_failed", "POST", "/instance/root-key/rotation/"+rot.RotationID,
		map[string]string{"root_key": crypto.NewKey().Base64()})
	if alice.fieldCode("body") != "rotation_key_mismatch" {
		t.Fatalf("wrong key: %s", alice.lastError)
	}
	// Another administrator cannot confirm alice's rotation.
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": certsPW}, nil)
	alice.must("POST", "/instance/admins", map[string]string{"username": "bob"}, nil)
	bob := newClient(t, srv)
	bob.login("bob", certsPW)
	bob.expect(http.StatusConflict, "rotation_expired", "POST", "/instance/root-key/rotation/"+rot.RotationID, map[string]string{"root_key": rot.RootKey})

	alice.must("POST", "/instance/root-key/rotation/"+rot.RotationID, map[string]string{"root_key": rot.RootKey}, nil)
	alice.expect(http.StatusConflict, "rotation_expired", "POST", "/instance/root-key/rotation/"+rot.RotationID, map[string]string{"root_key": rot.RootKey})

	// Everything stays readable; new projects are wrapped under the new key.
	if got := alice.reveal(strings.TrimPrefix(o, "/orgs/"), id); got != "before-rotation" {
		t.Fatalf("value after rotating = %q", got)
	}
	alice.must("POST", o+"/projects", map[string]any{"name": "after", "environments": []map[string]string{{"name": "dev", "color": "celadon"}}}, nil)
	newRoot, err := crypto.ParseKey(rot.RootKey)
	if err != nil {
		t.Fatal(err)
	}
	if k, _ := d.Keys.Root(); !k.Equal(newRoot) {
		t.Fatal("this server does not hold the new root key")
	}
	// The instance keeps its fingerprint; the new kit opens the new escrow.
	inst, err := d.DB.GetInstance(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if inst.Fingerprint != inst0.Fingerprint {
		t.Fatalf("fingerprint changed: %s -> %s", inst0.Fingerprint, inst.Fingerprint)
	}
	kit, err := backup.ParseKit(rot.Kit)
	if err != nil {
		t.Fatal(err)
	}
	escrowed, err := crypto.Unwrap(kit.Recovery, inst.RootKeyEscrow, instance.EscrowAAD)
	if err != nil || !escrowed.Equal(newRoot) {
		t.Fatalf("the new kit does not open the escrow: %v", err)
	}
	var rk struct {
		DeployStale bool `json:"deploy_stale"`
	}
	alice.must("GET", "/instance/root-key", nil, &rk)
	if !rk.DeployStale {
		t.Fatal("the deployment still sets the old key, yet the page does not say so")
	}

	// The other server notices when it next wraps a key, and seals itself;
	// the new root key unseals it.
	aliceThere.expect(http.StatusServiceUnavailable, "sealed", "POST", o+"/projects", map[string]any{"name": "there", "environments": []map[string]string{{"name": "dev", "color": "celadon"}}})
	aliceThere.expect(http.StatusServiceUnavailable, "sealed", "GET", o+"/projects", nil)
	aliceThere.must("POST", "/unseal/login", map[string]string{"username": "alice", "password": certsPW}, nil)
	aliceThere.must("POST", "/unseal", map[string]string{"key": rot.RootKey}, nil)
	if got := aliceThere.reveal(strings.TrimPrefix(o, "/orgs/"), id); got != "before-rotation" {
		t.Fatalf("value on the other server = %q", got)
	}

	if ev := auditEvents(alice, "/instance/audit", "instance.root_key_rotate"); len(ev) != 1 || ev[0].Actor != "alice" {
		t.Fatalf("rotation events = %+v", ev)
	}
}

func TestIntegrationRootKeyRotationShares(t *testing.T) {
	t.Parallel()
	srv, _, alice, _ := certsSetup(t)
	// Switch to manual unseal by 5 shares, 3 of which unseal.
	var sw struct {
		SwitchID string `json:"switch_id"`
	}
	alice.must("POST", "/instance/root-key/switch", map[string]any{"custody": "manual", "shares": 5, "threshold": 3}, &sw)
	alice.must("POST", "/instance/root-key/switch/"+sw.SwitchID, nil, nil)

	var rot rotationView
	alice.must("POST", "/instance/root-key/rotation", nil, &rot)
	if rot.RootKey != "" || len(rot.Shares) != 5 || rot.Threshold != 3 {
		t.Fatalf("rotation with shares = %+v", rot)
	}
	alice.must("POST", "/instance/root-key/rotation/"+rot.RotationID, map[string]any{"shares": rot.Shares[1:4]}, nil)
	var rk struct {
		Shares      int  `json:"shares"`
		Threshold   int  `json:"threshold"`
		DeployStale bool `json:"deploy_stale"`
	}
	alice.must("GET", "/instance/root-key", nil, &rk)
	if rk.Shares != 5 || rk.Threshold != 3 || rk.DeployStale {
		t.Fatalf("root key after rotating = %+v", rk)
	}
	_ = srv
}
