package identity

import (
	"strings"
	"testing"

	"github.com/FooFishes/EnvArk/internal/instance"
)

func TestUsernameFrom(t *testing.T) {
	for _, c := range []struct{ name, email, want string }{
		{"Grace.Hopper", "g@example.com", "grace.hopper"},
		{"grace@corp.example", "g@example.com", "grace"},
		{"", "grace+envark@example.com", "graceenvark"},
		{"李雷", "li.lei@example.com", "li.lei"},
		{"李雷", "李雷@example.com", "user"},
		{"._-", "-ada-@example.com", "ada"},
		{strings.Repeat("a", 80), "", strings.Repeat("a", 56)},
	} {
		got := UsernameFrom(c.name, c.email)
		if got != c.want || !instance.ValidUsername(got) {
			t.Errorf("UsernameFrom(%q, %q) = %q, want %q", c.name, c.email, got, c.want)
		}
	}
}

func TestCheckLoginPolicy(t *testing.T) {
	p, err := checkLoginPolicy(instance.LoginPolicy{SSO: true, AllowedDomains: []string{" @Example.com", "a.example", "example.com"}})
	if err != nil || strings.Join(p.AllowedDomains, " ") != "a.example example.com" {
		t.Errorf("domains = %v, %v", p.AllowedDomains, err)
	}
	for _, d := range []string{"", "localhost", "*.example.com", "a@example.com", "-a.example", "a..example"} {
		if _, err := checkLoginPolicy(instance.LoginPolicy{SSO: true, AllowedDomains: []string{d}}); err == nil {
			t.Errorf("domain %q accepted", d)
		}
	}
	if _, err := checkLoginPolicy(instance.LoginPolicy{}); err == nil {
		t.Error("a policy that allows nothing accepted")
	}
}

func TestLoginPolicyDefaults(t *testing.T) {
	p, err := instance.LoginPolicyOf([]byte(`{}`))
	if err != nil || !p.Password || !p.SSO || !p.Passkey || p.EmailLink || p.AllowedDomains == nil || len(p.AllowedDomains) != 0 {
		t.Errorf("defaults = %+v, %v", p, err)
	}
	p, err = instance.LoginPolicyOf([]byte(`{"login":{"password":false,"sso":true,"passkey":false,"email_link":true,"allowed_domains":["example.com"]}}`))
	if err != nil || p.Password || !p.SSO || p.Passkey || !p.EmailLink || !p.MayCreateAccount("Ada@EXAMPLE.com") || p.MayCreateAccount("ada@sub.example.com") {
		t.Errorf("policy = %+v, %v", p, err)
	}
}
