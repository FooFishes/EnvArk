package crypto

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	k := NewKey()
	msg := []byte("postgres://user:pass@db:5432/app")
	sealed := Seal(k, msg, []byte("secret:1:v1"))

	got, err := Open(k, sealed, []byte("secret:1:v1"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("got %q, want %q", got, msg)
	}
}

func TestOpenRejectsWrongContext(t *testing.T) {
	k := NewKey()
	sealed := Seal(k, []byte("value"), []byte("secret:1:v1"))

	if _, err := Open(k, sealed, []byte("secret:2:v1")); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong aad: err = %v, want ErrDecrypt", err)
	}
	if _, err := Open(NewKey(), sealed, []byte("secret:1:v1")); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong key: err = %v, want ErrDecrypt", err)
	}
	if _, err := Open(k, sealed[:5], nil); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("short input: err = %v, want ErrDecrypt", err)
	}
}

func TestSealUsesFreshNonce(t *testing.T) {
	k := NewKey()
	a := Seal(k, []byte("same"), nil)
	b := Seal(k, []byte("same"), nil)
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same plaintext must differ")
	}
}

func TestWrapUnwrap(t *testing.T) {
	root, project := NewKey(), NewKey()
	wrapped := Wrap(root, project, []byte("project:p1"))
	got, err := Unwrap(root, wrapped, []byte("project:p1"))
	if err != nil {
		t.Fatalf("unwrap: %v", err)
	}
	if !got.Equal(project) {
		t.Fatal("unwrapped key differs")
	}
}

func TestParseKey(t *testing.T) {
	k := NewKey()
	got, err := ParseKey("  " + k.Base64() + "\n")
	if err != nil || !got.Equal(k) {
		t.Fatalf("ParseKey(base64) = %v, %v", got, err)
	}
	if _, err := ParseKey("c2hvcnQ="); err == nil {
		t.Fatal("short key must be rejected")
	}
	if _, err := ParseKey("not base64!"); err == nil {
		t.Fatal("invalid base64 must be rejected")
	}
}

func TestFingerprintFormat(t *testing.T) {
	fp := Fingerprint(NewKey())
	if len(fp) != len("SHA256:9c41 7ad2 03fe 6b18") || fp[:7] != "SHA256:" {
		t.Fatalf("unexpected fingerprint %q", fp)
	}
	if k := NewKey(); Fingerprint(k) != Fingerprint(k) {
		t.Fatal("fingerprint must be stable")
	}
}
