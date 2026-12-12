package certfiles

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDue(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := Entry{NotBefore: start, NotAfter: start.Add(100 * time.Hour)}
	if e.Due(start.Add(69*time.Hour)) || !e.Due(start.Add(71*time.Hour)) {
		t.Fatal("renews at 30% left")
	}
	if !e.RenewAfter().Equal(start.Add(70 * time.Hour)) {
		t.Fatal(e.RenewAfter())
	}
}

func TestDefaultName(t *testing.T) {
	for want, in := range map[string][3][]string{
		"api":            {{"api"}, nil, nil},
		"_.svc.internal": {{""}, {"*.svc.internal"}, nil},
		"10.0.0.1":       {{""}, nil, {"10.0.0.1"}},
		"cert":           {{""}, nil, nil},
		"fe80--1":        {{""}, nil, {"fe80::1"}},
	} {
		if got := DefaultName(in[0][0], in[1], in[2]); got != want {
			t.Errorf("%v: %q", in, got)
		}
	}
}

func TestList(t *testing.T) {
	l := &List{Path: filepath.Join(t.TempDir(), "certs.json")}
	a := Entry{Request: Request{Dir: "/tls", Name: "a"}}
	b := Entry{Request: Request{Dir: "/tls", Name: "b"}}
	for _, e := range []Entry{b, a, a} {
		if err := l.Put(e); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := l.Load()
	if len(all) != 2 || all[0].Name != "a" {
		t.Fatalf("%+v", all)
	}
	if ok, _ := l.Remove(a.Files().Cert); !ok {
		t.Fatal("not removed")
	}
	if ok, _ := l.Remove(a.Files().Cert); ok {
		t.Fatal("removed twice")
	}
}
