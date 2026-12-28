package server

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

type ownEmail struct {
	Email    *string `json:"email"`
	Verified bool    `json:"email_verified"`
}

func (c *client) wantEmail(email string, verified bool) {
	c.t.Helper()
	var out struct {
		User ownEmail `json:"user"`
	}
	c.must("GET", "/me", nil, &out)
	got := ""
	if out.User.Email != nil {
		got = *out.User.Email
	}
	if got != email || out.User.Verified != verified {
		c.t.Fatalf("own email = %q, verified %v; want %q, %v", got, out.User.Verified, email, verified)
	}
}

// mailedCode returns the code in the one mail sent since the last look.
func mailedCode(t *testing.T, smtp *certsSMTP, to string) string {
	t.Helper()
	mails := smtp.take()
	if len(mails) != 1 || len(mails[0].To) != 1 || !strings.Contains(mails[0].To[0], to) {
		t.Fatalf("mails = %+v, want one to %s", mails, to)
	}
	m := regexp.MustCompile(`(?m)^([0-9]{6})\r?$`).FindStringSubmatch(mails[0].Data)
	if m == nil {
		t.Fatalf("no code in %s", mails[0].Data)
	}
	return m[1]
}

func otherCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

// Setting the own email takes the code mailed to it, and two accounts cannot
// verify the same one.
func TestIntegrationOwnEmail(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	for _, u := range []string{"bob", "nina"} {
		alice.must("POST", o+"/members", map[string]any{"username": u, "password": identityPW, "email": u + "@example.com"}, nil)
	}
	// Lets the next code go out without waiting for the minute.
	ctx := context.Background()
	again := func(email string) {
		t.Helper()
		keys, err := env.deps.Redis.Keys(ctx, "envark:email-code-mail:*").Result()
		if err != nil || len(keys) == 0 {
			t.Fatalf("no wait after a code to %s: %v", email, err)
		}
		env.deps.Redis.Del(ctx, keys...)
	}
	to := func(email string) map[string]string { return map[string]string{"email": email} }
	with := func(code string) map[string]string { return map[string]string{"code": code} }

	bob := env.browser(t, "bob", identityPW)
	bobElsewhere := env.browser(t, "bob", identityPW)
	bobCLI := newClient(t, env.srv)
	bobCLI.http.Transport = bearer{token: cliLogin(t, env.srv, bob)}
	// What an administrator filled in is not verified.
	bob.wantEmail("bob@example.com", false)

	bob.expect(http.StatusConflict, "mail_not_configured", "POST", "/me/email/code", to("bob@new.example"))
	smtp := startCertsSMTP(t, "", "")
	useSMTP(alice, smtp)
	bob.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "invalid_email", "POST", "/me/email/code", to("bob@example .com"))
	env.staleVerification(bob)
	bob.expect(http.StatusForbidden, "reauth_required", "POST", "/me/email/code", to("bob@new.example"))
	bob.expect(http.StatusForbidden, "reauth_required", "DELETE", "/me/email", nil)
	bob.expect(http.StatusConflict, "email_code_expired", "PUT", "/me/email", with("123456"))
	bob.must("POST", "/auth/reauth", map[string]string{"password": identityPW}, nil)

	// The email changes with the right code only, once.
	bob.must("POST", "/me/email/code", to(" bob@new.example "), nil)
	code := mailedCode(t, smtp, "bob@new.example")
	bob.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/me/email/code", to("BOB@new.example"))
	bob.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.code", "invalid_email_code", "PUT", "/me/email", with(otherCode(code)))
	bob.wantEmail("bob@example.com", false)
	// Another user has no use for the code.
	nina := env.browser(t, "nina", identityPW)
	nina.expect(http.StatusConflict, "email_code_expired", "PUT", "/me/email", with(code))
	bob.must("PUT", "/me/email", with(code), nil)
	bob.wantEmail("bob@new.example", true)
	bob.expect(http.StatusConflict, "email_code_expired", "PUT", "/me/email", with(code))
	if m := alice.member(o, "bob"); m.Email != "bob@new.example" {
		t.Fatalf("bob's email on his detail page = %q", m.Email)
	}
	// Changing the email logs nobody out, and an unverified one is told nothing.
	bobElsewhere.me()
	bobCLI.must("GET", "/auth/cli/whoami", nil, nil)
	if mails := smtp.take(); len(mails) != 0 {
		t.Fatalf("mails after verifying = %+v", mails)
	}

	// That bob has the email is told to who reads its mail only.
	again("bob@new.example")
	nina.must("POST", "/me/email/code", to("Bob@New.example"), nil)
	nina.expect(http.StatusConflict, "email_in_use", "PUT", "/me/email", with(mailedCode(t, smtp, "Bob@New.example")))
	nina.wantEmail("nina@example.com", false)

	// Five guesses, then not even the right code works.
	nina.must("POST", "/me/email/code", to("nina@example.com"), nil)
	code = mailedCode(t, smtp, "nina@example.com")
	for range 5 {
		nina.expect(http.StatusUnprocessableEntity, "validation_failed", "PUT", "/me/email", with(otherCode(code)))
	}
	nina.expect(http.StatusConflict, "email_code_expired", "PUT", "/me/email", with(code))
	again("nina@example.com")
	nina.must("POST", "/me/email/code", to("nina@example.com"), nil)
	nina.must("PUT", "/me/email", with(mailedCode(t, smtp, "nina@example.com")), nil)
	nina.wantEmail("nina@example.com", true)

	// The former verified email hears of a change.
	bob.must("POST", "/me/email/code", to("bob@third.example"), nil)
	bob.must("PUT", "/me/email", with(mailedCode(t, smtp, "bob@third.example")), nil)
	if mails := smtp.take(); len(mails) != 1 || !strings.Contains(mails[0].To[0], "bob@new.example") {
		t.Fatalf("mails after a change = %+v, want one to the former email", mails)
	}

	// Removing it also drops a code on its way; an administrator's change is unverified.
	bob.must("POST", "/me/email/code", to("bob@fourth.example"), nil)
	code = mailedCode(t, smtp, "bob@fourth.example")
	bob.must("DELETE", "/me/email", nil, nil)
	bob.must("DELETE", "/me/email", nil, nil)
	bob.wantEmail("", false)
	bob.expect(http.StatusConflict, "email_code_expired", "PUT", "/me/email", with(code))
	alice.must("PUT", o+"/members/nina/email", to("nina@new.example"), nil)
	nina.wantEmail("nina@new.example", false)

	var events struct {
		Events []struct {
			Actor  string         `json:"actor"`
			Detail map[string]any `json:"detail"`
		} `json:"events"`
	}
	alice.must("GET", o+"/audit?action=member.email_change&actor=bob", nil, &events)
	if len(events.Events) != 3 {
		t.Fatalf("bob's email changes audited: %+v, want 3", events.Events)
	}
	if d := events.Events[2].Detail; d["from_email"] != "bob@example.com" || d["to_email"] != "bob@new.example" {
		t.Fatalf("bob's first change audited as %+v", d)
	}
}
