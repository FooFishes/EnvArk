package server

// Invitations by email, and people registering their own account while an
// instance administrator allows it (identity#org, identity#registration).

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// mailedLink returns the path of the one mail sent since the last look and
// the token in it. Mail bodies may be quoted-printable.
func mailedLink(t *testing.T, smtp *certsSMTP, to, page string) string {
	t.Helper()
	mails := smtp.take()
	if len(mails) != 1 || len(mails[0].To) != 1 || !strings.Contains(mails[0].To[0], to) {
		t.Fatalf("mails = %+v, want one to %s", mails, to)
	}
	body := strings.NewReplacer("=\r\n", "", "=\n", "").Replace(mails[0].Data)
	m := regexp.MustCompile(`/` + page + `/([A-Za-z0-9_-]{43})`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no %s link in %s", page, body)
	}
	return m[1]
}

type invited struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	MailSent bool   `json:"mail_sent"`
	Token    string `json:"token"`
}

func useSMTP(alice *client, smtp *certsSMTP) {
	alice.must("PUT", "/instance/mail", map[string]any{"host": "127.0.0.1", "port": smtp.port(), "security": "none", "from": "EnvArk <envark@example.com>"}, nil)
}

func TestIntegrationInviteByEmail(t *testing.T) {
	t.Parallel()
	e := identityServer(t)
	alice, acme := e.setup(t)
	alice.must("POST", acme+"/members", map[string]any{"username": "bob", "email": "bob@example.com", "password": identityPW}, nil)
	invite := func(email string, more ...string) invited {
		t.Helper()
		body := map[string]any{"email": email}
		if len(more) > 0 {
			body["roles"] = more
		}
		return certsCall[invited](alice, "POST", acme+"/invitations", body)
	}
	for email, code := range map[string]string{"nobody": "invalid_email", "a b@example.com": "invalid_email", "Eve <eve@example.com>": "invalid_email", "BOB@example.com": "already_member"} {
		certsExpectField(alice, 422, "body.email", code, "POST", acme+"/invitations", map[string]any{"email": email})
	}
	certsExpectField(alice, 422, "body.username", "email_or_username", "POST", acme+"/invitations", map[string]any{"email": "eve@example.com", "username": "bob"})

	// Without a mail server the administrator gets the link to hand over.
	dana := invite("dana@example.com")
	if dana.MailSent || dana.Token == "" {
		t.Fatalf("without a mail server = %+v", dana)
	}

	smtp := startCertsSMTP(t, "", "")
	useSMTP(alice, smtp)
	erin := invite("Erin@example.com", "auditor")
	if !erin.MailSent || erin.Token != "" {
		t.Fatalf("with a mail server = %+v", erin)
	}
	old := mailedLink(t, smtp, "Erin@example.com", "invite")
	certsExpectField(alice, 422, "body.email", "already_invited", "POST", acme+"/invitations", map[string]any{"email": "erin@example.com"})

	// Sending again replaces the link.
	alice.must("POST", acme+"/invitations/"+erin.ID+"/resend", nil, nil)
	token := mailedLink(t, smtp, "Erin@example.com", "invite")
	guest := newClient(t, e.srv)
	guest.expect(http.StatusNotFound, "not_found", "POST", "/invitations/open", map[string]string{"token": old})
	seen := certsCall[struct {
		OrgName    string `json:"org_name"`
		Email      string `json:"email"`
		HasAccount bool   `json:"has_account"`
		InvitedBy  string `json:"invited_by"`
	}](guest, "POST", "/invitations/open", map[string]string{"token": token})
	if seen.OrgName != "Acme" || seen.Email != "Erin@example.com" || seen.HasAccount || seen.InvitedBy != "alice" {
		t.Fatalf("invitation = %+v", seen)
	}

	// The invited person creates an account; a refusal leaves the link usable.
	account := func(token, username, password string) map[string]string {
		return map[string]string{"token": token, "username": username, "password": password}
	}
	guest.expect(http.StatusUnauthorized, "unauthenticated", "POST", "/invitations/join", map[string]string{"token": token})
	certsExpectField(guest, 422, "body.password", "password_too_short", "POST", "/invitations/register", account(token, "erin", "short"))
	guest.expect(http.StatusConflict, "name_taken", "POST", "/invitations/register", account(token, "BOB", identityPW))
	guest.must("POST", "/invitations/register", account(token, "erin", identityPW), nil)
	var access struct {
		Permissions map[string]string `json:"permissions"`
	}
	guest.must("GET", acme, nil, &access)
	if access.Permissions["audit.logs"] != "view" {
		t.Fatalf("erin = %v", access.Permissions)
	}
	newClient(t, e.srv).expect(http.StatusNotFound, "not_found", "POST", "/invitations/register", account(token, "mallory", identityPW))

	// An existing account joins with the link, whatever email it carries;
	// a member cannot use it up.
	alice.expect(http.StatusConflict, "already_member", "POST", "/invitations/join", map[string]string{"token": dana.Token})
	var made struct {
		Slug string `json:"slug"`
	}
	alice.must("POST", "/orgs", map[string]string{"name": "Harbor Labs"}, &made)
	dave := certsMember(t, e.srv, alice, "/orgs/"+made.Slug, "dave", "dana@example.com")
	if mine := dave.invitations("/me/invitations"); len(mine) != 0 {
		t.Fatalf("an unproven email shows %+v", mine)
	}
	dave.must("POST", "/invitations/join", map[string]string{"token": dana.Token}, nil)
	dave.must("GET", acme, nil, nil)
	if ev := auditEvents(alice, acme+"/audit", "member.join"); len(ev) != 2 || ev[0].Resource != "dave" || ev[0].Actor != "dave" || ev[0].Detail["invited_email"] != "dana@example.com" {
		t.Fatalf("joins = %+v", ev)
	}

	// Declined or expired, the link is dead.
	invite("frank@example.com")
	token = mailedLink(t, smtp, "frank@example.com", "invite")
	newClient(t, e.srv).must("POST", "/invitations/decline", map[string]string{"token": token}, nil)
	if open := alice.invitations(acme + "/invitations"); len(open) != 0 {
		t.Fatalf("open = %+v", open)
	}
	invite("frank@example.com")
	token = mailedLink(t, smtp, "frank@example.com", "invite")
	if _, err := e.deps.DB.Pool.Exec(t.Context(), "update org_invitations set expires_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]any{"open": map[string]string{"token": token}, "decline": map[string]string{"token": token}, "register": account(token, "frank", identityPW)} {
		newClient(t, e.srv).expect(http.StatusNotFound, "not_found", "POST", "/invitations/"+path, body)
	}
	alice.expect(http.StatusNotFound, "not_found", "POST", acme+"/invitations/"+erin.ID+"/resend", nil)

	// Inviting an existing user by username tells them by mail.
	alice.must("POST", "/orgs/"+made.Slug+"/invitations", map[string]any{"username": "bob"}, nil)
	if mails := smtp.take(); len(mails) != 1 || !strings.Contains(mails[0].To[0], "bob@example.com") {
		t.Fatalf("mails = %+v", mails)
	}
}

func TestIntegrationRegistration(t *testing.T) {
	t.Parallel()
	e := identityServer(t)
	alice, acme := e.setup(t)
	bob := certsMember(t, e.srv, alice, acme, "bob", "bob@example.com")
	const setting = "/instance/registration"
	type view struct {
		Open    bool   `json:"open"`
		Missing string `json:"missing"`
		Version string `json:"version"`
	}
	public := func() bool {
		return certsCall[struct {
			Registration bool `json:"registration"`
		}](newClient(t, e.srv), "GET", "/meta", nil).Registration
	}
	guest := newClient(t, e.srv)
	start := map[string]string{"email": "gina@example.com"}

	// Closed at first, and it cannot open without a mail server.
	guest.expect(http.StatusForbidden, "registration_closed", "POST", "/auth/register", start)
	bob.expect(http.StatusForbidden, "forbidden", "PUT", setting, map[string]any{"open": true})
	if v := certsCall[view](alice, "GET", setting, nil); v.Open || v.Missing != "mail_not_configured" {
		t.Fatalf("setting = %+v", v)
	}
	alice.expect(http.StatusConflict, "mail_not_configured", "PUT", setting, map[string]any{"open": true})
	smtp := startCertsSMTP(t, "", "")
	useSMTP(alice, smtp)
	if public() {
		t.Fatal("open before anyone opened it")
	}
	v := certsCall[view](alice, "PUT", setting, map[string]any{"open": true})
	if !v.Open || !public() {
		t.Fatalf("opened = %+v", v)
	}

	certsExpectField(guest, 422, "body.email", "invalid_email", "POST", "/auth/register", map[string]string{"email": "gina"})
	guest.must("POST", "/auth/register", start, nil)
	guest.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/register", map[string]string{"email": "GINA@example.com"})
	token := mailedLink(t, smtp, "gina@example.com", "register")
	if got := certsCall[struct {
		Email string `json:"email"`
	}](guest, "POST", "/auth/register/check", map[string]string{"token": token}); got.Email != "gina@example.com" {
		t.Fatalf("link of %+v", got)
	}
	account := func(username string) map[string]string {
		return map[string]string{"token": token, "username": username, "password": identityPW}
	}
	guest.expect(http.StatusConflict, "name_taken", "POST", "/auth/register/complete", account("bob"))
	guest.must("POST", "/auth/register/complete", account("gina"), nil)
	me := certsCall[struct {
		User struct {
			Username        string `json:"username"`
			Email           string `json:"email"`
			IsInstanceAdmin bool   `json:"is_instance_admin"`
		} `json:"user"`
		Orgs []any `json:"orgs"`
	}](guest, "GET", "/me", nil)
	if me.User.Username != "gina" || me.User.Email != "gina@example.com" || me.User.IsInstanceAdmin || len(me.Orgs) != 0 {
		t.Fatalf("gina = %+v", me)
	}
	newClient(t, e.srv).expect(http.StatusNotFound, "not_found", "POST", "/auth/register/complete", account("gina2"))
	if ev := auditEvents(alice, "/instance/audit", "user.register"); len(ev) != 1 || ev[0].Actor != "gina" {
		t.Fatalf("registrations = %+v", ev)
	}

	// Closing it also stops links already mailed; invitations still work.
	guest.must("POST", "/auth/register", map[string]string{"email": "hugo@example.com"}, nil)
	token = mailedLink(t, smtp, "hugo@example.com", "register")
	alice.must("PUT", setting, map[string]any{"open": false}, nil)
	newClient(t, e.srv).expect(http.StatusForbidden, "registration_closed", "POST", "/auth/register/complete", account("hugo"))
	alice.must("POST", acme+"/invitations", map[string]any{"email": "hugo@example.com"}, nil)
	token = mailedLink(t, smtp, "hugo@example.com", "invite")
	newClient(t, e.srv).must("POST", "/invitations/register", account("hugo"), nil)
	if ev := auditEvents(alice, "/instance/audit", "instance.registration_update"); len(ev) != 2 {
		t.Fatalf("changes = %+v", ev)
	}

	// Without the mail server it is closed whatever the setting says.
	alice.must("PUT", setting, map[string]any{"open": true}, nil)
	alice.must("DELETE", "/instance/mail", nil, nil)
	if public() {
		t.Fatal("open without a mail server")
	}
	newClient(t, e.srv).expect(http.StatusForbidden, "registration_closed", "POST", "/auth/register", map[string]string{"email": "ivy@example.com"})

	// One client address cannot send any number of mails.
	useSMTP(alice, smtp)
	limited := false
	for i := range 30 {
		status, _ := newClient(t, e.srv).do("POST", "/auth/register", map[string]string{"email": strings.Repeat("x", i+1) + "@example.com"}, nil)
		limited = limited || status == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("30 mails from one address went through")
	}
	if ttl := e.deps.Redis.TTL(t.Context(), "envark:register-ip:127.0.0.1").Val(); ttl <= 0 || ttl > time.Hour {
		t.Fatalf("the limit lasts %v", ttl)
	}
}
