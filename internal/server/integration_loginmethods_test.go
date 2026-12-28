package server

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// verifyEmail makes a user's email count as verified.
func (e *identityEnv) verifyEmail(t *testing.T, user string) {
	t.Helper()
	if _, err := e.deps.DB.Pool.Exec(t.Context(), "update users set email_verified_at = now() where username = $1", user); err != nil {
		t.Fatal(err)
	}
}

// startBinding is the authorization URL to bind the provider to c's user.
func (c *client) startBinding(provider string) string {
	c.t.Helper()
	var out struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	c.must("POST", "/me/identities/"+provider+"/start", map[string]string{"redirect": "/settings/profile"}, &out)
	return out.AuthorizationURL
}

func (m identityMe) bound() []string {
	out := []string{}
	for _, d := range m.User.Identities {
		out = append(out, d.Name)
	}
	return out
}

type loginSettings struct {
	Password       bool     `json:"password"`
	SSO            bool     `json:"sso"`
	Passkey        bool     `json:"passkey"`
	EmailLink      bool     `json:"email_link"`
	AllowedDomains []string `json:"allowed_domains"`
	Missing        string   `json:"missing,omitempty"`
	Version        string   `json:"version,omitempty"`
}

// allowLogins changes the login settings of the instance.
func (c *client) allowLogins(change func(*loginSettings)) {
	c.t.Helper()
	var s loginSettings
	c.must("GET", "/instance/login", nil, &s)
	change(&s)
	s.Missing = ""
	c.must("PUT", "/instance/login", s, nil)
}

// A password and several identity providers log the same account in; the
// last one stays.
func TestIntegrationLoginMethodsSideBySide(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	idpA := newFakeOIDC(t, "envark-a", "secret-a", env.callbackURL())
	idpB := newFakeOIDC(t, "envark-b", "secret-b", env.callbackURL())
	a, b := alice.connect(idpA, "Authentik"), alice.connect(idpB, "Keycloak")
	for _, u := range []string{"bob", "nina"} {
		alice.must("POST", o+"/members", map[string]any{"username": u, "password": identityPW, "email": u + "@example.com"}, nil)
	}
	// The identity's email need not be the account's, nor be verified.
	bobAtA := oidcPerson{Sub: "a-bob", Email: "bob@home.example"}

	bob := env.browser(t, "bob", identityPW)
	if bob.me().User.NeedsReauth {
		t.Fatal("a fresh login has to prove the identity again")
	}
	env.staleVerification(bob)
	if !bob.me().User.NeedsReauth {
		t.Fatal("/me does not tell that the login is no longer recent")
	}
	bob.expect(http.StatusForbidden, "reauth_required", "POST", "/me/identities/"+a+"/start", map[string]string{})
	bob.must("POST", "/auth/reauth", map[string]string{"password": identityPW}, nil)
	bob.expect(http.StatusNotFound, "not_found", "POST", "/me/identities/0193a000-0000-7000-8000-00000000a001/start", map[string]string{})

	// Only the session that set out can finish.
	idpA.logIn(bobAtA)
	state, code := idpA.approve(bob.startBinding(a))
	if _, status, problem := newClient(t, env.srv).ssoFinish(state, code); status != http.StatusBadRequest || problem != "sso_state_invalid" {
		t.Fatalf("binding in another browser: %d %s", status, problem)
	}
	state, code = idpA.approve(bob.startBinding(a))
	res, status, problem := bob.ssoFinish(state, code)
	if status != http.StatusOK || !res.Bound || res.Reauth || res.Redirect != "/settings/profile" {
		t.Fatalf("binding: %d %s %+v", status, problem, res)
	}
	if me := bob.me(); !slices.Equal(me.bound(), []string{"Authentik"}) || !me.User.HasPassword || me.User.Identities[0].Email != "bob@home.example" || me.User.Identities[0].LastUsedAt != nil {
		t.Fatalf("bob after binding = %+v", me)
	}
	bob.expect(http.StatusConflict, "identity_bound", "POST", "/me/identities/"+a+"/start", map[string]string{})
	if m := alice.member(o, "bob"); !m.HasPassword || len(m.Identities) != 1 || m.Identities[0].Name != "Authentik" {
		t.Fatalf("bob on the detail page = %+v", m)
	}

	// Both ways lead to bob.
	env.browser(t, "bob", identityPW)
	bobElsewhere := newClient(t, env.srv)
	if res := bobElsewhere.ssoLogin(idpA, a); res.Username != "bob" {
		t.Fatalf("bob through Authentik = %+v", res)
	}
	if bob.me().User.Identities[0].LastUsedAt == nil {
		t.Fatal("the login through Authentik left no trace")
	}

	// The same identity cannot log a second account in.
	nina := env.browser(t, "nina", identityPW)
	state, code = idpA.approve(nina.startBinding(a))
	if _, status, problem := nina.ssoFinish(state, code); status != http.StatusConflict || problem != "identity_in_use" {
		t.Fatalf("binding bob's identity to nina: %d %s", status, problem)
	}

	// Reauth goes through the provider asked for.
	idpB.logIn(oidcPerson{Sub: "b-bob", Email: "bob@example.com", EmailVerified: true})
	state, code = idpB.approve(bob.startBinding(b))
	if _, status, _ := bob.ssoFinish(state, code); status != http.StatusOK {
		t.Fatalf("binding Keycloak: %d %s", status, bob.lastError)
	}
	env.staleVerification(bob)
	bob.expect(http.StatusForbidden, "reauth_required", "DELETE", "/me/password", nil)
	var started struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	bob.must("POST", "/auth/oidc/reauth", map[string]string{"provider": b}, &started)
	state, code = idpB.approve(started.AuthorizationURL)
	if res, status, _ := bob.ssoFinish(state, code); status != http.StatusOK || !res.Reauth {
		t.Fatalf("reauth through Keycloak: %d %+v", status, res)
	}

	// Giving methods up ends the other logins; the last method stays.
	bob.must("DELETE", "/me/password", nil, nil)
	bobElsewhere.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	newClient(t, env.srv).expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "bob", "password": identityPW})
	bob.must("DELETE", "/me/identities/"+a, nil, nil)
	bob.expect(http.StatusNotFound, "not_found", "DELETE", "/me/identities/"+a, nil)
	bob.expect(http.StatusConflict, "last_login_method", "DELETE", "/me/identities/"+b, nil)
	if me := bob.me(); !slices.Equal(me.bound(), []string{"Keycloak"}) || me.User.HasPassword {
		t.Fatalf("bob = %+v", me)
	}
	newClient(t, env.srv).ssoLoginFails(idpA, a, http.StatusForbidden, "sso_no_account")
	for _, action := range []string{"identity.bind", "identity.unbind"} {
		if ev := auditEvents(alice, o+"/audit", action); len(ev) == 0 || ev[0].Actor != "bob" {
			t.Fatalf("%s events = %+v", action, ev)
		}
	}

	// A first password needs a recent verification instead of the current one.
	env.staleVerification(bob)
	bob.expect(http.StatusForbidden, "reauth_required", "POST", "/me/password", map[string]string{"new": "another horse battery"})
	newBob := newClient(t, env.srv)
	newBob.ssoLogin(idpB, b)
	newBob.must("POST", "/me/password", map[string]string{"new": "another horse battery"}, nil)
	newBob.must("DELETE", "/me/identities/"+b, nil, nil)
	newBob.expect(http.StatusConflict, "last_login_method", "DELETE", "/me/password", nil)
	env.browser(t, "bob", "another horse battery")

	// Instance administrators keep the password that unseals the server.
	alice.expect(http.StatusConflict, "admin_password_required", "DELETE", "/me/password", nil)
}

// A verified email leads single sign-on to the account that has it, except to
// an instance administrator's.
func TestIntegrationSSOBindsByVerifiedEmail(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": identityPW, "email": "bob@example.com"}, nil)
	bobAtIdP := oidcPerson{Sub: "u-bob", Email: "Bob@example.com", EmailVerified: true}
	idp.logIn(bobAtIdP)
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_bind_required")
	env.verifyEmail(t, "bob")
	bob := newClient(t, env.srv)
	if res := bob.ssoLogin(idp, id); res.Username != "bob" || !bob.me().User.HasPassword {
		t.Fatalf("bob by verified email = %+v", res)
	}
	// Another identity at the provider with the same email is not added.
	idp.logIn(oidcPerson{Sub: "u-bob-2", Email: "bob@example.com", EmailVerified: true})
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_bind_required")

	if _, err := env.deps.DB.Pool.Exec(t.Context(), "update users set email = 'alice@example.com', email_verified_at = now() where username = 'alice'"); err != nil {
		t.Fatal(err)
	}
	idp.logIn(oidcPerson{Sub: "u-alice", Email: "alice@example.com", EmailVerified: true})
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_bind_required")
	state, code := idp.approve(alice.startBinding(id))
	if _, status, _ := alice.ssoFinish(state, code); status != http.StatusOK {
		t.Fatalf("alice binding by hand: %d %s", status, alice.lastError)
	}
	if res := newClient(t, env.srv).ssoLogin(idp, id); res.Username != "alice" {
		t.Fatalf("alice after binding = %+v", res)
	}

	// Removing the provider takes its identities along, not the passwords.
	if p := alice.providers()["Authentik"]; p.UserCount != 2 || !p.Users[0].OtherLogin || !p.Users[1].OtherLogin {
		t.Fatalf("provider = %+v", p)
	}
	alice.must("DELETE", "/instance/idps/"+id, nil, nil)
	bob.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	if me := env.browser(t, "bob", identityPW).me(); len(me.User.Identities) != 0 {
		t.Fatalf("bob after the removal = %+v", me)
	}
}

func TestIntegrationResetPassword(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	reset := func(user string) string { return o + "/members/" + user + "/password" }
	to := func(password string) map[string]string { return map[string]string{"password": password} }
	var role struct {
		ID string `json:"id"`
	}
	alice.must("POST", o+"/roles", map[string]any{"name": "user admins", "permissions": map[string]any{
		"groups": map[string]string{}, "items": map[string]string{"members.users": "edit"},
	}}, &role)
	for user, roles := range map[string][]string{"bob": {}, "olga": {"org_admin"}, "hugo": {role.ID}} {
		alice.must("POST", o+"/members", map[string]any{"username": user, "password": identityPW, "roles": roles}, nil)
	}
	alice.must("POST", o+"/members", map[string]any{"username": "carol", "email": "carol@example.com"}, nil)
	bob, olga, hugo := env.browser(t, "bob", identityPW), env.browser(t, "olga", identityPW), env.browser(t, "hugo", identityPW)

	bob.expect(http.StatusForbidden, "forbidden", "PUT", reset("carol"), to("third horse battery"))
	alice.expect(http.StatusConflict, "self_not_allowed", "PUT", reset("alice"), to("third horse battery"))
	olga.expect(http.StatusForbidden, "forbidden", "PUT", reset("alice"), to("third horse battery"))
	// A custom role that edits users could otherwise take an administrator over.
	hugo.expect(http.StatusForbidden, "forbidden", "PUT", reset("olga"), to("third horse battery"))
	alice.expect(http.StatusNotFound, "not_found", "PUT", reset("nobody"), to("third horse battery"))
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.password", "password_too_short", "PUT", reset("bob"), to("short"))
	env.staleVerification(hugo)
	hugo.expect(http.StatusForbidden, "reauth_required", "PUT", reset("bob"), to("third horse battery"))
	hugo.must("POST", "/auth/reauth", to(identityPW), nil)

	device := bob.enrolTOTP()
	hugo.must("PUT", reset("bob"), to("third horse battery"), nil)
	bob.expect(http.StatusUnauthorized, "unauthenticated", "GET", "/me", nil)
	newClient(t, env.srv).expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "bob", "password": identityPW})
	newClient(t, env.srv).loginTOTP("bob", "third horse battery", device) // the second factor stays
	// A user without a password gets one.
	var carol identityMember
	olga.must("PUT", reset("carol"), to("carol horse battery"), &carol)
	if !carol.HasPassword {
		t.Fatalf("carol = %+v", carol)
	}
	env.browser(t, "carol", "carol horse battery")
	if ev := auditEvents(alice, o+"/audit", "member.password_reset"); len(ev) != 2 || ev[0].Resource != "carol" || ev[0].Actor != "olga" {
		t.Fatalf("resets = %+v", ev)
	}
}

func TestIntegrationLoginSettings(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": identityPW, "email": "bob@example.com"}, nil)
	env.verifyEmail(t, "bob")
	bob := env.browser(t, "bob", identityPW)

	// The email logs in like the username, and shares its count of failures.
	env.browser(t, "BOB@example.com", identityPW)
	anon := newClient(t, env.srv)
	for i := range 10 {
		name := []string{"bob", "bob@example.com"}[i%2]
		anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": name, "password": "wrong password"})
	}
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/login", map[string]string{"username": "bob@example.com", "password": identityPW})
	env.deps.Redis.Del(t.Context(), "envark:login-fail:bob")

	var s loginSettings
	bob.expect(http.StatusForbidden, "forbidden", "GET", "/instance/login", nil)
	alice.must("GET", "/instance/login", nil, &s)
	if !s.Password || !s.SSO || !s.Passkey || s.EmailLink || len(s.AllowedDomains) != 0 || s.Missing != "mail_not_configured" {
		t.Fatalf("defaults = %+v", s)
	}
	put := func(change func(*loginSettings)) loginSettings {
		next := s
		next.Missing = ""
		change(&next)
		return next
	}
	bob.expect(http.StatusForbidden, "forbidden", "PUT", "/instance/login", put(func(*loginSettings) {}))
	alice.expect(http.StatusConflict, "login_method_required", "PUT", "/instance/login", put(func(n *loginSettings) { n.Password, n.SSO, n.Passkey = false, false, false }))
	alice.expect(http.StatusConflict, "mail_not_configured", "PUT", "/instance/login", put(func(n *loginSettings) { n.EmailLink = true }))
	alice.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.allowed_domains[0]", "invalid_domain", "PUT", "/instance/login", put(func(n *loginSettings) { n.AllowedDomains = []string{"example"} }))
	env.staleVerification(alice)
	alice.expect(http.StatusForbidden, "reauth_required", "PUT", "/instance/login", put(func(n *loginSettings) { n.Password = false }))
	alice.must("POST", "/auth/reauth", map[string]string{"password": identityPW}, nil)

	// Without passwords, only instance administrators log in with one.
	alice.must("PUT", "/instance/login", put(func(n *loginSettings) { n.Password = false }), nil)
	alice.expect(http.StatusConflict, "stale", "PUT", "/instance/login", put(func(n *loginSettings) { n.Password = false }))
	bob.me() // sessions stay
	anon.expect(http.StatusForbidden, "login_method_disabled", "POST", "/auth/login", map[string]string{"username": "bob", "password": identityPW})
	anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "bob", "password": "wrong password"})
	env.browser(t, "alice", identityPW)
	// A password nobody accepts does not count as a remaining method.
	idp.logIn(oidcPerson{Sub: "u-bob", Email: "bob@example.com", EmailVerified: true})
	bob = newClient(t, env.srv)
	bob.ssoLogin(idp, id)
	bob.expect(http.StatusConflict, "last_login_method", "DELETE", "/me/identities/"+id, nil)

	// Without single sign-on, no provider is offered or accepted.
	state, code := idp.approve(anon.ssoStart(id, ""))
	alice.allowLogins(func(n *loginSettings) { n.Password, n.SSO = true, false })
	if _, status, problem := anon.ssoFinish(state, code); status != http.StatusForbidden || problem != "login_method_disabled" {
		t.Fatalf("callback after the change: %d %s", status, problem)
	}
	anon.expect(http.StatusForbidden, "login_method_disabled", "POST", "/auth/oidc/"+id+"/start", map[string]string{})
	alice.expect(http.StatusForbidden, "login_method_disabled", "POST", "/me/identities/"+id+"/start", map[string]string{})
	var offered struct {
		Password  bool  `json:"password"`
		Providers []any `json:"providers"`
	}
	anon.must("GET", "/auth/providers", nil, &offered)
	if !offered.Password || len(offered.Providers) != 0 {
		t.Fatalf("login options = %+v", offered)
	}
	if ev := auditEvents(alice, "/instance/audit", "instance.login_update"); len(ev) != 2 || ev[0].Detail["sso"] != false {
		t.Fatalf("changes = %+v", ev)
	}
}

// An instance administrator who only has an identity keeps single sign-on on.
func TestIntegrationLoginSettingsKeepAnAdmin(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	alice.must("POST", o+"/members", map[string]any{"username": "carol", "email": "carol@example.com"}, nil)
	idp.logIn(oidcPerson{Sub: "u-carol", Email: "carol@example.com", EmailVerified: true})
	carol := newClient(t, env.srv)
	carol.ssoLogin(idp, id)
	alice.must("POST", "/instance/admins", map[string]string{"username": "carol"}, nil)
	carol.must("DELETE", "/instance/admins/alice", nil, nil)
	var s loginSettings
	carol.must("GET", "/instance/login", nil, &s)
	s.SSO, s.Missing = false, ""
	carol.expect(http.StatusConflict, "last_instance_admin", "PUT", "/instance/login", s)
	carol.must("GET", "/instance/login", nil, &s)
	if !s.SSO {
		t.Fatal("the refused change was kept")
	}
}

func TestIntegrationSSOCreatesAccounts(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	idp := newFakeOIDC(t, "envark-console", "s3cret", env.callbackURL())
	id := alice.connect(idp, "Authentik")
	alice.must("POST", o+"/members", map[string]any{"username": "grace", "password": identityPW}, nil)
	grace := oidcPerson{Sub: "u-grace", Email: "Grace@example.com", EmailVerified: true, Name: "Grace Hopper"}
	idp.logIn(grace)
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_no_account")

	alice.allowLogins(func(s *loginSettings) { s.AllowedDomains = []string{"Example.com"} })
	unverified := grace
	unverified.EmailVerified = false
	idp.logIn(unverified)
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_no_account")
	idp.logIn(oidcPerson{Sub: "u-eve", Email: "eve@evil-example.com", EmailVerified: true})
	newClient(t, env.srv).ssoLoginFails(idp, id, http.StatusForbidden, "sso_no_account")

	// The username is taken, so the new account gets another.
	idp.logIn(grace)
	c := newClient(t, env.srv)
	if res := c.ssoLogin(idp, id); res.Username != "grace-2" {
		t.Fatalf("grace = %+v", res)
	}
	c.wantEmail("Grace@example.com", true)
	var me struct {
		User struct {
			DisplayName string `json:"display_name"`
			HasPassword bool   `json:"has_password"`
		} `json:"user"`
		Orgs []any `json:"orgs"`
	}
	c.must("GET", "/me", nil, &me)
	if me.User.DisplayName != "Grace Hopper" || me.User.HasPassword || len(me.Orgs) != 0 {
		t.Fatalf("grace's account = %+v", me)
	}
	if res := newClient(t, env.srv).ssoLogin(idp, id); res.Username != "grace-2" {
		t.Fatalf("grace's second login = %+v", res)
	}
	if ev := auditEvents(alice, "/instance/audit", "user.register"); len(ev) != 1 || ev[0].Resource != "grace-2" || ev[0].Detail["idp"] != "Authentik" {
		t.Fatalf("registrations = %+v", ev)
	}
}

func TestIntegrationPasskeyLogin(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": identityPW}, nil)
	bob := env.browser(t, "bob", identityPW)
	bob.enrolTOTP()
	key := newSoftPasskey(t, env.public)
	bob.bindPasskey(key, "MacBook Pro")

	start := func(c *client) passkeyRequest {
		t.Helper()
		key.counter++
		return c.requestOptions("/auth/passkey/start")
	}
	answer := func(a *softPasskey, o passkeyRequest) map[string]any {
		return map[string]any{"credential": a.get(t, o)}
	}

	// One gesture is the whole login, although bob has a second factor.
	c := newClient(t, env.srv)
	opts := start(c)
	if opts.RPID != "localhost" || len(opts.Allow) != 0 {
		t.Fatalf("options = %+v", opts)
	}
	first := answer(key, opts)
	c.must("POST", "/auth/passkey", first, nil)
	if c.me().User.Username != "bob" {
		t.Fatal("bob is not logged in")
	}
	c.must("DELETE", "/me/totp", nil, nil) // counts as a recent verification
	c.expect(http.StatusConflict, "challenge_expired", "POST", "/auth/passkey", first)

	anon := newClient(t, env.srv)
	anon.expect(http.StatusConflict, "challenge_expired", "POST", "/auth/passkey", first)
	anon.expect(http.StatusUnauthorized, "invalid_passkey", "POST", "/auth/passkey", answer(key.forged(t), start(anon)))
	// The answer belongs to the browser that asked.
	opts = start(c)
	start(anon)
	anon.expect(http.StatusUnauthorized, "invalid_passkey", "POST", "/auth/passkey", answer(key, opts))
	// Having the device is one factor; it must have verified bob too.
	key.unverified = true
	anon.expect(http.StatusUnauthorized, "invalid_passkey", "POST", "/auth/passkey", answer(key, start(anon)))
	key.unverified = false
	stranger := newSoftPasskey(t, env.public)
	stranger.userHandle = []byte("0123456789abcdef")
	anon.expect(http.StatusUnauthorized, "invalid_passkey", "POST", "/auth/passkey", answer(stranger, start(anon)))

	// A locked or disabled account stays out.
	for range 10 {
		anon.expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "bob", "password": "wrong password"})
	}
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/passkey", answer(key, start(anon)))
	env.deps.Redis.Del(t.Context(), "envark:login-fail:bob")
	alice.must("POST", o+"/members/bob/disable", nil, nil)
	anon.expect(http.StatusUnauthorized, "invalid_passkey", "POST", "/auth/passkey", answer(key, start(anon)))
	alice.must("POST", o+"/members/bob/enable", nil, nil)

	// Turned off, a Passkey is still a second factor.
	alice.allowLogins(func(s *loginSettings) { s.Passkey = false })
	anon.expect(http.StatusForbidden, "login_method_disabled", "POST", "/auth/passkey/start", nil)
	anon.passwordStep("bob", identityPW, "passkey")
	key.counter++
	anon.must("POST", "/auth/login/passkey", answer(key, anon.requestOptions("/auth/login/passkey/start")), nil)
}

// awaitLink returns the token of the login link that is mailed after the
// request was answered.
func awaitLink(t *testing.T, smtp *certsSMTP, to string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		smtp.mu.Lock()
		n := len(smtp.mails)
		smtp.mu.Unlock()
		if n > 0 {
			return mailedLink(t, smtp, to, "login/email")
		}
	}
	t.Fatalf("no mail to %s", to)
	return ""
}

func TestIntegrationEmailLogin(t *testing.T) {
	t.Parallel()
	env := identityServer(t)
	alice, o := env.setup(t)
	for user, body := range map[string]map[string]any{
		"bob": {"password": identityPW}, "nina": {"password": identityPW}, "carol": {}, "dave": {"password": identityPW},
	} {
		body["username"], body["email"] = user, user+"@example.com"
		alice.must("POST", o+"/members", body, nil)
	}
	env.verifyEmail(t, "bob")
	env.verifyEmail(t, "dave")
	anon := newClient(t, env.srv)
	ask := func(email string) map[string]string {
		return map[string]string{"email": email, "redirect": "/o/acme/projects"}
	}
	with := func(token string) map[string]string { return map[string]string{"token": token} }
	anon.expect(http.StatusForbidden, "login_method_disabled", "POST", "/auth/email", ask("bob@example.com"))
	smtp := startCertsSMTP(t, "", "")
	useSMTP(alice, smtp)
	alice.allowLogins(func(s *loginSettings) { s.EmailLink = true })
	var offered struct {
		EmailLink bool `json:"email_link"`
	}
	if anon.must("GET", "/auth/providers", nil, &offered); !offered.EmailLink {
		t.Fatal("the login page does not offer mailed links")
	}

	// The link logs in once.
	anon.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.email", "invalid_email", "POST", "/auth/email", ask("bob"))
	anon.must("POST", "/auth/email", ask("Bob@example.com"), nil)
	anon.expect(http.StatusTooManyRequests, "rate_limited", "POST", "/auth/email", ask("bob@example.com"))
	token := awaitLink(t, smtp, "bob@example.com")
	bob := newClient(t, env.srv)
	var res ssoAnswer
	bob.must("POST", "/auth/email/login", with(token), &res)
	if res.Username != "bob" || res.MFARequired || res.Redirect != "/o/acme/projects" || bob.me().User.Username != "bob" {
		t.Fatalf("login = %+v", res)
	}
	anon.expect(http.StatusUnauthorized, "login_link_invalid", "POST", "/auth/email/login", with(token))
	again := func() {
		keys, err := env.deps.Redis.Keys(t.Context(), "envark:email-login-mail:*").Result()
		if err != nil || len(keys) == 0 {
			t.Fatalf("no wait after a link: %v", err)
		}
		env.deps.Redis.Del(t.Context(), keys...)
	}

	// Whoever forgot the password sets a new one, once the second factor passed.
	device := bob.enrolTOTP()
	again()
	anon.must("POST", "/auth/email", ask("bob@example.com"), nil)
	anon.must("POST", "/auth/email/login", with(awaitLink(t, smtp, "bob@example.com")), &res)
	if !res.MFARequired || !slices.Equal(res.MFAMethods, []string{"totp"}) {
		t.Fatalf("login with a second factor = %+v", res)
	}
	anon.expect(http.StatusUnauthorized, "mfa_required", "GET", "/me", nil)
	anon.must("POST", "/auth/login/totp", map[string]string{"code": device.code()}, nil)
	anon.must("POST", "/me/password", map[string]string{"new": "remembered this time"}, nil)
	anon.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.current", "invalid_credentials", "POST", "/me/password", map[string]string{"new": "another horse battery"})
	bob = newClient(t, env.srv)
	bob.loginTOTP("bob", "remembered this time", device)

	// carol was added without a password: her first login verifies the email.
	anon = newClient(t, env.srv)
	anon.must("POST", "/auth/email", ask("carol@example.com"), nil)
	anon.must("POST", "/auth/email/login", with(awaitLink(t, smtp, "carol@example.com")), &res)
	anon.wantEmail("carol@example.com", true)
	anon.must("POST", "/me/password", map[string]string{"new": "carol horse battery"}, nil)

	// The account is no longer the reader's when its email changed meanwhile.
	anon = newClient(t, env.srv)
	anon.must("POST", "/auth/email", ask("dave@example.com"), nil)
	token = awaitLink(t, smtp, "dave@example.com")
	alice.must("PUT", o+"/members/dave/email", map[string]string{"email": "dave@new.example"}, nil)
	anon.expect(http.StatusUnauthorized, "login_link_invalid", "POST", "/auth/email/login", with(token))

	// Nobody has the address, or not verified: the same answer, no mail.
	for _, email := range []string{"nobody@example.com", "nina@example.com"} {
		anon.must("POST", "/auth/email", ask(email), nil)
	}
	time.Sleep(300 * time.Millisecond)
	if mails := smtp.take(); len(mails) != 0 {
		t.Fatalf("mails = %+v", mails)
	}
}
