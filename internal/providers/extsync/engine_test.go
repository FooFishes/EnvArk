package extsync

import (
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

func TestPlanLeavesOutClashesAndRefusedKeys(t *testing.T) {
	values := []secrets.ScopeValue{
		{Folder: "/", Key: "B", ValueType: "text", Plain: []byte("b")},
		{Folder: "/", Key: "A", ValueType: "file", Plain: []byte{1}, FileName: "a.bin"},
		{Folder: "/x", Key: "DUP", ValueType: "text", Plain: []byte("1")},
		{Folder: "/y", Key: "DUP", ValueType: "text", Plain: []byte("2")},
		{Folder: "/", Key: "GITHUB_X", ValueType: "text", Plain: []byte("r")},
		{Folder: "/", Key: "REF", Problem: "ref_invalid"},
		{Folder: "/", Key: "BIG", ValueType: "text", Plain: make([]byte, 49*1024)},
	}
	p := Plan(providers.GitHub{}, values)
	var names []string
	for _, v := range p.Push {
		names = append(names, v.Name)
	}
	if !slices.Equal(names, []string{"A", "B"}) {
		t.Fatalf("push %v", names)
	}
	if !p.Push[0].File || p.Push[0].FileName != "a.bin" {
		t.Fatalf("file key %+v", p.Push[0])
	}
	reasons := map[string]string{}
	for _, s := range p.Skipped {
		reasons[s.Folder+s.Key] = s.Reason
	}
	want := map[string]string{"/xDUP": SkipDuplicate, "/yDUP": SkipDuplicate, "/GITHUB_X": "name_reserved", "/REF": SkipBrokenRef, "/BIG": "value_too_large"}
	for k, r := range want {
		if reasons[k] != r {
			t.Errorf("%s: reason %q, want %q", k, reasons[k], r)
		}
	}
	// Skipped keys keep what was pushed before; only keys gone from scope are deleted.
	for _, k := range []string{"A", "B", "DUP", "GITHUB_X", "REF", "BIG"} {
		if !p.Keep[k] {
			t.Errorf("%s would be deleted", k)
		}
	}
	if p.Keep["GONE"] {
		t.Error("a key outside the scope is kept")
	}
}

func TestDigestCoversNameTypeAndValue(t *testing.T) {
	k := digestKey(crypto.NewKey())
	id := uuid.New()
	base := providers.Value{Name: "A", Data: []byte("v")}
	d := digest(k, id, base)
	for _, v := range []providers.Value{
		{Name: "B", Data: []byte("v")},
		{Name: "A", Data: []byte("w")},
		{Name: "A", Data: []byte("v"), File: true},
		{Name: "A", Data: []byte("v"), File: true, FileName: "x"},
	} {
		if string(digest(k, id, v)) == string(d) {
			t.Errorf("%+v has the same digest as %+v", v, base)
		}
	}
	if string(digest(k, uuid.New(), base)) == string(d) {
		t.Error("digest does not depend on the target")
	}
}

func TestRetryAfterDoublesUpToAnHour(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour}
	for i, w := range want {
		if got := RetryAfter(i + 1); got != w {
			t.Errorf("RetryAfter(%d) = %v, want %v", i+1, got, w)
		}
	}
}

func TestCredentialIsBoundToTheTarget(t *testing.T) {
	k := crypto.NewKey()
	id := uuid.New()
	sealed := SealCredential(k, id, "ghp_x")
	if got, err := OpenCredential(k, id, sealed); err != nil || got != "ghp_x" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := OpenCredential(k, uuid.New(), sealed); err == nil {
		t.Fatal("credential opened for another target")
	}
}
