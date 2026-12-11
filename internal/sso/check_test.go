package sso

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func checkReason(t *testing.T, f *fakeIdP, cfg providerConfig) *CheckError {
	t.Helper()
	err := checkProvider(context.Background(), f.srv.Client(), cfg, testCallback)
	if err == nil {
		return nil
	}
	var ce *CheckError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v, want a CheckError", err)
	}
	return ce
}

func TestCheckAcceptsAWorkingProvider(t *testing.T) {
	f := newFakeIdP(t)
	if ce := checkReason(t, f, f.config()); ce != nil {
		t.Fatalf("check failed: %v", ce)
	}
}

func TestCheckReasons(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(f *fakeIdP, cfg *providerConfig)
		reason string
		field  string
		value  any
	}{
		{name: "no discovery document", setup: func(f *fakeIdP, _ *providerConfig) { f.discoveryStatus = http.StatusNotFound }, reason: ReasonDiscoveryStatus, field: "issuer", value: 404},
		{name: "unreachable", setup: func(_ *fakeIdP, cfg *providerConfig) { cfg.Issuer = "http://127.0.0.1:1" }, reason: ReasonDiscoveryUnreachable, field: "issuer"},
		{name: "issuer differs", setup: func(f *fakeIdP, _ *providerConfig) { f.issuerOverride = "https://sso.example.com/realms/main" }, reason: ReasonIssuerMismatch, field: "issuer", value: "https://sso.example.com/realms/main"},
		{name: "no PKCE", setup: func(f *fakeIdP, _ *providerConfig) { f.noPKCE = true }, reason: ReasonPKCEUnsupported, field: "issuer"},
		{name: "wrong secret", setup: func(_ *fakeIdP, cfg *providerConfig) { cfg.ClientSecret = "nope" }, reason: ReasonInvalidClient, field: "client_secret"},
		{name: "unknown client", setup: func(_ *fakeIdP, cfg *providerConfig) { cfg.ClientID = "nope" }, reason: ReasonInvalidClient, field: "client_secret"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeIdP(t)
			cfg := f.config()
			c.setup(f, &cfg)
			ce := checkReason(t, f, cfg)
			if ce == nil {
				t.Fatal("check passed")
			}
			if ce.Reason != c.reason || ce.Field != c.field || (c.value != nil && ce.Value != c.value) {
				t.Fatalf("got %s on %s (%v), want %s on %s (%v)", ce.Reason, ce.Field, ce.Value, c.reason, c.field, c.value)
			}
		})
	}
}

func TestValidIssuer(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://auth.example.com/application/o/envark/": true,
		"http://127.0.0.1:9000":                          true,
		"http://localhost:9091":                          true,
		"http://auth.example.com":                        false,
		"ftp://auth.example.com":                         false,
		"https://auth.example.com/?x=1":                  false,
		"auth.example.com":                               false,
	} {
		if got := validIssuer(raw); got != want {
			t.Errorf("validIssuer(%q) = %v, want %v", raw, got, want)
		}
	}
}
