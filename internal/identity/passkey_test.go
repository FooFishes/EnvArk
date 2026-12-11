package identity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

const testOrigin = "https://envark.example"

func testPasskeys(t *testing.T) *Passkeys {
	t.Helper()
	p, err := NewPasskeys(config.Public{URL: testOrigin, Origin: testOrigin, RPID: "envark.example", Origins: []string{testOrigin}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNoPasskeysWithoutPublicURL(t *testing.T) {
	p, err := NewPasskeys(config.Public{})
	if err != nil || p != nil {
		t.Fatalf("NewPasskeys without a public address = %v, %v; want nil, nil", p, err)
	}
}

// authenticator is a software Passkey: one P-256 key with a signature counter.
type authenticator struct {
	key     *ecdsa.PrivateKey
	credID  []byte
	counter uint32
	rpID    string
	origin  string
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &authenticator{key: key, credID: id, rpID: "envark.example", origin: testOrigin}
}

var b64 = base64.RawURLEncoding

func (a *authenticator) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	return b
}

func (a *authenticator) authData(flags byte, attested []byte) []byte {
	rp := sha256.Sum256([]byte(a.rpID))
	out := append([]byte{}, rp[:]...)
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, a.counter)
	return append(out, attested...)
}

// register answers navigator.credentials.create with a "none" attestation.
func (a *authenticator) register(challenge string) []byte {
	x, y := a.key.PublicKey.X.FillBytes(make([]byte, 32)), a.key.PublicKey.Y.FillBytes(make([]byte, 32))
	cose := cborMap([][2][]byte{
		{cborInt(1), cborInt(2)}, {cborInt(3), cborInt(-7)}, {cborInt(-1), cborInt(1)},
		{cborInt(-2), cborBytes(x)}, {cborInt(-3), cborBytes(y)},
	})
	attested := make([]byte, 16) // AAGUID of zeros
	attested = binary.BigEndian.AppendUint16(attested, uint16(len(a.credID)))
	attested = append(attested, a.credID...)
	attested = append(attested, cose...)
	ad := a.authData(0x45, attested) // UP | UV | AT
	ao := cborMap([][2][]byte{
		{cborText("fmt"), cborText("none")},
		{cborText("attStmt"), cborMap(nil)},
		{cborText("authData"), cborBytes(ad)},
	})
	b, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(a.clientData("webauthn.create", challenge)),
			"attestationObject": b64.EncodeToString(ao),
			"transports":        []string{"internal"},
		},
		"clientExtensionResults": map[string]any{},
	})
	return b
}

// assert answers navigator.credentials.get, signing with the current counter.
func (a *authenticator) assert(t *testing.T, challenge string, userHandle []byte) []byte {
	t.Helper()
	cd := a.clientData("webauthn.get", challenge)
	ad := a.authData(0x05, nil) // UP | UV
	h := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"authenticatorData": b64.EncodeToString(ad),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(userHandle),
		},
		"clientExtensionResults": map[string]any{},
	})
	return b
}

// Minimal CBOR encoding for the structures above.
func cborHead(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	default:
		return binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
	}
}
func cborInt(v int) []byte {
	if v >= 0 {
		return cborHead(0, uint64(v))
	}
	return cborHead(1, uint64(-1-v))
}
func cborBytes(b []byte) []byte { return append(cborHead(2, uint64(len(b))), b...) }
func cborText(s string) []byte  { return append(cborHead(3, uint64(len(s))), s...) }
func cborMap(pairs [][2][]byte) []byte {
	out := cborHead(5, uint64(len(pairs)))
	for _, p := range pairs {
		out = append(out, p[0]...)
		out = append(out, p[1]...)
	}
	return out
}

// store is the passkeys table of one user.
type store struct {
	user gen.User
	rows []gen.Passkey
}

func (s *store) passkeyUser(t *testing.T) *passkeyUser {
	t.Helper()
	u, err := newPasskeyUser(s.user, s.rows)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// apply writes back a successful use the way UpdatePasskeyUse does: the
// counter must move forward unless the authenticator has none.
func (s *store) apply(use gen.UpdatePasskeyUseParams) bool {
	for i, r := range s.rows {
		if r.ID != use.ID {
			continue
		}
		if !(r.SignCount < use.SignCount || (r.SignCount == 0 && use.SignCount == 0)) {
			return false
		}
		now := time.Now()
		s.rows[i].Credential, s.rows[i].SignCount, s.rows[i].LastUsedAt = use.Credential, use.SignCount, &now
		return true
	}
	return false
}

func bind(t *testing.T, pk *Passkeys, st *store, a *authenticator, name string) {
	t.Helper()
	u := st.passkeyUser(t)
	_, sess, err := pk.beginRegistration(u)
	if err != nil {
		t.Fatal(err)
	}
	row, err := pk.finishRegistration(u, *sess, name, a.register(sess.Challenge))
	if err != nil {
		t.Fatalf("finishRegistration: %v", err)
	}
	if row.RpID != "envark.example" || string(row.CredentialID) != string(a.credID) || row.UserID != st.user.ID {
		t.Fatalf("stored row = %+v", row)
	}
	st.rows = append(st.rows, gen.Passkey{
		ID: row.ID, UserID: row.UserID, RpID: row.RpID, CredentialID: row.CredentialID,
		Credential: row.Credential, SignCount: row.SignCount, Name: row.Name, CreatedAt: time.Now(),
	})
}

// login runs one assertion ceremony and writes back the result.
func login(t *testing.T, pk *Passkeys, st *store, a *authenticator) error {
	t.Helper()
	u := st.passkeyUser(t)
	_, sess, err := pk.beginAssertion(u)
	if err != nil {
		t.Fatal(err)
	}
	use, err := pk.finishAssertion(u, *sess, a.assert(t, sess.Challenge, u.WebAuthnID()))
	if err != nil {
		return err
	}
	if !st.apply(use) {
		return errors.New("counter did not move forward")
	}
	return nil
}

func newStore() *store {
	return &store{user: gen.User{ID: uuid.NewV7(), Username: "alice"}}
}

func TestPasskeyBindAndUse(t *testing.T) {
	pk := testPasskeys(t)
	st := newStore()
	a := newAuthenticator(t)
	bind(t, pk, st, a, "MacBook Pro")

	for i := uint32(1); i <= 3; i++ {
		a.counter = i
		if err := login(t, pk, st, a); err != nil {
			t.Fatalf("use %d: %v", i, err)
		}
		if st.rows[0].SignCount != int64(i) {
			t.Fatalf("stored counter = %d, want %d", st.rows[0].SignCount, i)
		}
	}
	if st.rows[0].LastUsedAt == nil {
		t.Fatal("last use not recorded")
	}
}

func TestPasskeyCounterMustMoveForward(t *testing.T) {
	pk := testPasskeys(t)
	st := newStore()
	a := newAuthenticator(t)
	a.counter = 5
	bind(t, pk, st, a, "YubiKey 5C")

	a.counter = 6
	if err := login(t, pk, st, a); err != nil {
		t.Fatal(err)
	}
	// A copy of the key that is behind, or a replayed counter, is refused.
	for _, c := range []uint32{6, 3} {
		a.counter = c
		if err := login(t, pk, st, a); !errors.Is(err, errPasskeyClone) {
			t.Fatalf("counter %d: err = %v, want errPasskeyClone", c, err)
		}
	}
	if st.rows[0].SignCount != 6 {
		t.Fatalf("stored counter = %d after refused uses, want 6", st.rows[0].SignCount)
	}
}

func TestPasskeyWithoutCounter(t *testing.T) {
	pk := testPasskeys(t)
	st := newStore()
	a := newAuthenticator(t) // counter stays 0, like many synced passkeys
	bind(t, pk, st, a, "iPhone")
	for range 2 {
		if err := login(t, pk, st, a); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPasskeyAssertionBoundToItsChallenge(t *testing.T) {
	pk := testPasskeys(t)
	st := newStore()
	a := newAuthenticator(t)
	bind(t, pk, st, a, "MacBook Pro")
	u := st.passkeyUser(t)

	_, first, _ := pk.beginAssertion(u)
	_, second, _ := pk.beginAssertion(u)
	a.counter = 1
	answer := a.assert(t, first.Challenge, u.WebAuthnID())
	if _, err := pk.finishAssertion(u, *second, answer); err == nil {
		t.Fatal("an answer to another challenge was accepted")
	}
}

func TestPasskeyRejectsOtherOriginAndOtherUser(t *testing.T) {
	pk := testPasskeys(t)
	st := newStore()
	a := newAuthenticator(t)
	bind(t, pk, st, a, "MacBook Pro")
	u := st.passkeyUser(t)

	_, sess, _ := pk.beginAssertion(u)
	a.counter, a.origin = 1, "https://evil.example"
	if _, err := pk.finishAssertion(u, *sess, a.assert(t, sess.Challenge, u.WebAuthnID())); err == nil {
		t.Fatal("an assertion from another origin was accepted")
	}

	// Another user's ceremony cannot be answered with alice's Passkey.
	a.origin = testOrigin
	bob := &store{user: gen.User{ID: uuid.NewV7(), Username: "bob"}}
	b := newAuthenticator(t)
	bind(t, pk, bob, b, "bob's key")
	bu := bob.passkeyUser(t)
	_, sess, _ = pk.beginAssertion(bu)
	if _, err := pk.finishAssertion(bu, *sess, a.assert(t, sess.Challenge, u.WebAuthnID())); err == nil {
		t.Fatal("alice's passkey answered bob's ceremony")
	}
}

func TestPasskeyRegistrationExcludesBoundKeys(t *testing.T) {
	pk := testPasskeys(t)
	st := newStore()
	a := newAuthenticator(t)
	bind(t, pk, st, a, "MacBook Pro")

	u := st.passkeyUser(t)
	creation, sess, err := pk.beginRegistration(u)
	if err != nil {
		t.Fatal(err)
	}
	if ex := creation.Response.CredentialExcludeList; len(ex) != 1 || string(ex[0].CredentialID) != string(a.credID) {
		t.Fatalf("exclude list = %+v, want the bound credential", ex)
	}
	if _, err := pk.finishRegistration(u, *sess, "again", a.register(sess.Challenge)); err == nil {
		t.Fatal("the same credential was bound twice")
	}
}

func TestPasskeyRowsRoundTrip(t *testing.T) {
	pk := testPasskeys(t)
	st := newStore()
	a := newAuthenticator(t)
	bind(t, pk, st, a, "MacBook Pro")
	var c webauthn.Credential
	if err := json.Unmarshal(st.rows[0].Credential, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.PublicKey) == 0 || string(c.ID) != string(a.credID) {
		t.Fatalf("stored credential lost its key: %+v", c)
	}
	if _, err := newPasskeyUser(st.user, []gen.Passkey{{Credential: []byte("{")}}); err == nil {
		t.Fatal("a corrupt row was loaded")
	}
}
