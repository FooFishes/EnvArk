package seal

import (
	"strings"
	"testing"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

func TestSplitCombine(t *testing.T) {
	root := crypto.NewKey()
	shares, err := Split(root, 5, 3)
	if err != nil || len(shares) != 5 {
		t.Fatalf("split: %v %d", err, len(shares))
	}
	parse := func(ss ...string) []Share {
		var out []Share
		for _, s := range ss {
			b, err := ParseShare(s)
			if err != nil {
				t.Fatalf("parse %q: %v", s, err)
			}
			out = append(out, b)
		}
		return out
	}
	// Any three, typed loosely, rebuild the key.
	got, err := Combine(parse(strings.ToLower(shares[4]), strings.ReplaceAll(shares[0], "-", " "), shares[2]))
	if err != nil || got != root {
		t.Fatalf("combine: %v", err)
	}
	// Two are too few for their set.
	if _, err := Combine(parse(shares[0], shares[1])); err != ErrTooFewShares {
		t.Fatalf("two shares: %v", err)
	}
	if parse(shares[1])[0].ID() == parse(shares[3])[0].ID() {
		t.Fatal("shares share an ID")
	}
	// A set split later, with another threshold, still rebuilds the key on
	// its own; mixing the two sets is refused instead of giving a wrong key.
	later, err := Split(root, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Combine(parse(later[2], later[0])); err != nil || got != root {
		t.Fatalf("later set: %v", err)
	}
	if got, err := Combine(parse(shares[0], shares[1], shares[2])); err != nil || got != root {
		t.Fatalf("earlier set: %v", err)
	}
	if _, err := Combine(parse(shares[0], later[1], shares[2])); err != ErrShareSetMismatch {
		t.Fatalf("mixed sets: %v", err)
	}
	if p := parse(later[0])[0]; p.Threshold != 2 || p.Set == parse(shares[0])[0].Set {
		t.Fatalf("later share: %+v", p)
	}
	for _, bad := range []string{"", "ABCD", shares[0][:len(shares[0])-4], "!!!!"} {
		if _, err := ParseShare(bad); err == nil {
			t.Fatalf("parsed %q", bad)
		}
	}
	for _, c := range [][2]int{{1, 1}, {11, 3}, {5, 1}, {3, 4}} {
		if _, err := Split(root, c[0], c[1]); err == nil {
			t.Fatalf("split %v", c)
		}
	}
}

func TestSealedKeyring(t *testing.T) {
	kr := NewSealedKeyring()
	if !kr.Sealed() {
		t.Fatal("not sealed")
	}
	if _, err := kr.Root(); err != ErrSealed {
		t.Fatalf("root: %v", err)
	}
	select {
	case <-kr.Unsealed():
		t.Fatal("unsealed early")
	default:
	}
	kr.Unseal(crypto.NewKey())
	kr.Unseal(crypto.NewKey()) // twice is fine
	if kr.Sealed() || !kr.Wait(t.Context()) {
		t.Fatal("still sealed")
	}
}
