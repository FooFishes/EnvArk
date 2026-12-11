package devicelogin

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/identity"
)

// clock is a settable time shared by the service and the fakes.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// memRequests keeps requests in memory, with the same rules as Redis.
type memRequests struct {
	c         *clock
	byDevice  map[string]Request
	byCode    map[string]string
	decisions map[string]Decision
	claimed   map[string]bool
	polled    map[string]time.Time
	counts    map[string]int
}

func newMemRequests(c *clock) *memRequests {
	return &memRequests{c: c, byDevice: map[string]Request{}, byCode: map[string]string{}, decisions: map[string]Decision{},
		claimed: map[string]bool{}, polled: map[string]time.Time{}, counts: map[string]int{}}
}

func (m *memRequests) live(r Request) bool { return m.c.now().Before(r.keepUntil()) }

func (m *memRequests) Add(_ context.Context, r Request) error {
	if dh, ok := m.byCode[r.UserCode]; ok && m.live(m.byDevice[dh]) {
		return errCodeTaken
	}
	m.byDevice[r.DeviceHash], m.byCode[r.UserCode] = r, r.DeviceHash
	return nil
}

func (m *memRequests) ByDevice(_ context.Context, dh string) (Request, error) {
	r, ok := m.byDevice[dh]
	if !ok || !m.live(r) {
		return Request{}, errNoRequest
	}
	if d, ok := m.decisions[dh]; ok {
		r.Decision = &d
	}
	return r, nil
}

func (m *memRequests) ByUserCode(ctx context.Context, uc string) (Request, error) {
	dh, ok := m.byCode[uc]
	if !ok {
		return Request{}, errNoRequest
	}
	return m.ByDevice(ctx, dh)
}

func (m *memRequests) Decide(_ context.Context, r Request, d Decision) (bool, error) {
	if _, ok := m.decisions[r.DeviceHash]; ok {
		return false, nil
	}
	m.decisions[r.DeviceHash] = d
	return true, nil
}

func (m *memRequests) Claim(_ context.Context, r Request) (bool, error) {
	if m.claimed[r.DeviceHash] {
		return false, nil
	}
	m.claimed[r.DeviceHash] = true
	return true, nil
}

func (m *memRequests) PollDue(_ context.Context, dh string, interval time.Duration) (bool, error) {
	if last, ok := m.polled[dh]; ok && m.c.now().Sub(last) < interval {
		return false, nil
	}
	m.polled[dh] = m.c.now()
	return true, nil
}

func (m *memRequests) Hit(_ context.Context, key string, _ time.Duration) (int, error) {
	m.counts[key]++
	return m.counts[key], nil
}

func (m *memRequests) Count(_ context.Context, key string) (int, error) { return m.counts[key], nil }

// memAccounts holds users and tokens in memory.
type memAccounts struct {
	users  map[uuid.UUID]*TokenOwner
	tokens map[string]*TokenOwner // by hash
}

func (a *memAccounts) User(_ context.Context, id uuid.UUID) (Account, error) {
	u, ok := a.users[id]
	if !ok {
		return Account{}, errors.New("no user")
	}
	return Account{ID: id, Username: u.Username, DisplayName: u.DisplayName, Disabled: u.DisabledAt != nil}, nil
}

func (a *memAccounts) Orgs(context.Context, uuid.UUID) ([]identity.OrgRef, error) {
	return []identity.OrgRef{{Slug: "acme", Name: "Acme"}}, nil
}

func (a *memAccounts) CreateToken(_ context.Context, t Token, hash []byte) error {
	u := a.users[t.UserID]
	a.tokens[string(hash)] = &TokenOwner{Token: t, Username: u.Username, DisplayName: u.DisplayName}
	return nil
}

// owner returns the token with the account's current state.
func (a *memAccounts) owner(t *TokenOwner) TokenOwner {
	u := a.users[t.UserID]
	out := *t
	out.DisabledAt, out.PasswordChangedAt = u.DisabledAt, u.PasswordChangedAt
	return out
}

func (a *memAccounts) TokenByHash(_ context.Context, hash []byte) (TokenOwner, error) {
	t, ok := a.tokens[string(hash)]
	if !ok {
		return TokenOwner{}, errNoToken
	}
	return a.owner(t), nil
}

func (a *memAccounts) TouchToken(_ context.Context, id uuid.UUID) error {
	for _, t := range a.tokens {
		if t.ID == id {
			t.LastUsedAt = t.LastUsedAt.Add(time.Minute)
		}
	}
	return nil
}

func (a *memAccounts) Tokens(_ context.Context, userID uuid.UUID) ([]Token, error) {
	var out []Token
	for _, t := range a.tokens {
		if t.UserID == userID {
			out = append(out, t.Token)
		}
	}
	return out, nil
}

func (a *memAccounts) DeleteToken(_ context.Context, id, userID uuid.UUID) (string, error) {
	for h, t := range a.tokens {
		if t.ID == id && t.UserID == userID {
			delete(a.tokens, h)
			return t.DeviceName, nil
		}
	}
	return "", errNoToken
}

type fixture struct {
	s      *Service
	clock  *clock
	reqs   *memRequests
	accts  *memAccounts
	alice  uuid.UUID
	bob    uuid.UUID
	events []audit.Event
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}
	f := &fixture{clock: c, reqs: newMemRequests(c), alice: uuid.NewV7(), bob: uuid.NewV7()}
	f.accts = &memAccounts{users: map[uuid.UUID]*TokenOwner{
		f.alice: {Username: "alice", DisplayName: "Alice"},
		f.bob:   {Username: "bob"},
	}, tokens: map[string]*TokenOwner{}}
	f.s = &Service{Requests: f.reqs, Accounts: f.accts, PublicURL: "https://envark.example.com", now: c.now}
	f.s.Audit = func(ctx context.Context, e audit.Event) {
		if p := auth.FromContext(ctx); p != nil && e.ActorName == "" {
			e.ActorName = p.Name()
		}
		f.events = append(f.events, e)
	}
	return f
}

// as is a request context of a logged-in browser user.
func as(user uuid.UUID, name string) context.Context {
	ctx := audit.WithRequest(context.Background(), audit.RequestInfo{IP: "198.51.100.7"})
	return auth.WithPrincipal(ctx, &auth.Principal{UserID: user, Username: name, Session: &auth.Session{UserID: user}})
}

func device() context.Context {
	return audit.WithRequest(context.Background(), audit.RequestInfo{IP: "203.0.113.9"})
}

func (f *fixture) start(t *testing.T, name string) *StartCLILoginOutput {
	t.Helper()
	in := &StartCLILoginInput{}
	in.Body.DeviceName = name
	out, err := f.s.start(device(), in)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return out
}

func (f *fixture) poll(code string) (*CLILoginTokenOutput, error) {
	in := &CLILoginTokenInput{}
	in.Body.DeviceCode = code
	return f.s.poll(device(), in)
}

// wantProblem fails unless err is a problem with the status and code.
func wantProblem(t *testing.T, err error, status int, code string) {
	t.Helper()
	var p *apierr.Problem
	if !errors.As(err, &p) || p.Status != status || p.Code != code {
		t.Fatalf("got %v, want %d %s", err, status, code)
	}
}

func TestDeviceFlowAllowed(t *testing.T) {
	f := newFixture(t)
	st := f.start(t, "alice-laptop")
	if !regexp.MustCompile(`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`).MatchString(st.Body.UserCode) {
		t.Fatalf("user code %q", st.Body.UserCode)
	}
	if st.Body.VerificationURI != "https://envark.example.com/cli/confirm" ||
		st.Body.VerificationURIComplete != "https://envark.example.com/cli/confirm?code="+st.Body.UserCode {
		t.Fatalf("verification addresses %q %q", st.Body.VerificationURI, st.Body.VerificationURIComplete)
	}
	if st.Body.ExpiresIn != 600 || st.Body.Interval != 5 || !strings.HasPrefix(st.Body.DeviceCode, "evd_") {
		t.Fatalf("start = %+v", st.Body)
	}

	_, err := f.poll(st.Body.DeviceCode)
	wantProblem(t, err, http.StatusBadRequest, CodePending)
	// Polling again at once is too fast.
	_, err = f.poll(st.Body.DeviceCode)
	wantProblem(t, err, http.StatusTooManyRequests, CodeSlowDown)

	// The developer types the code in lower case without the hyphen.
	typed := strings.ToLower(strings.ReplaceAll(st.Body.UserCode, "-", ""))
	view, err := f.s.lookup(as(f.alice, "alice"), &CLICodePath{Code: typed})
	if err != nil || view.Body.DeviceName != "alice-laptop" || view.Body.Status != StatusPending || view.Body.UserCode != st.Body.UserCode {
		t.Fatalf("lookup = %+v, %v", view, err)
	}
	allowed, err := f.s.allow(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode})
	if err != nil || allowed.Body.Status != StatusAllowed {
		t.Fatalf("allow = %+v, %v", allowed, err)
	}

	f.clock.advance(PollInterval)
	tok, err := f.poll(st.Body.DeviceCode)
	if err != nil {
		t.Fatalf("poll after allow: %v", err)
	}
	if !strings.HasPrefix(tok.Body.AccessToken, "evc_") || tok.Body.User.Username != "alice" || tok.Body.Device.Name != "alice-laptop" ||
		len(tok.Body.Orgs) != 1 || tok.Body.TokenType != "Bearer" {
		t.Fatalf("token = %+v", tok.Body)
	}
	// The token is handed out once.
	f.clock.advance(PollInterval)
	_, err = f.poll(st.Body.DeviceCode)
	wantProblem(t, err, http.StatusBadRequest, CodeInvalidGrant)

	p, err := f.s.Resolve(context.Background(), tok.Body.AccessToken, "")
	if err != nil || p.UserID != f.alice || !p.IsCLI() || p.IsMachine() || p.Session != nil || p.CLI.Device != "alice-laptop" {
		t.Fatalf("resolve = %+v, %v", p, err)
	}
	// A command-line login never counts as a recent verification.
	if p.RecentlyVerified(f.clock.now(), time.Hour) {
		t.Fatal("CLI principal counts as recently verified")
	}
	if len(f.events) != 1 || f.events[0].Action != audit.ActionCLILogin || f.events[0].ActorName != "alice" || f.events[0].Resource != "alice-laptop" {
		t.Fatalf("audit = %+v", f.events)
	}
	// The page still knows the code was allowed, and refuses to answer twice.
	_, err = f.s.deny(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode})
	wantProblem(t, err, http.StatusConflict, CodeUserCodeUsed)
}

func TestDeviceFlowDenied(t *testing.T) {
	f := newFixture(t)
	st := f.start(t, "ci-runner")
	view, err := f.s.deny(as(f.bob, "bob"), &CLICodePath{Code: st.Body.UserCode})
	if err != nil || view.Body.Status != StatusDenied {
		t.Fatalf("deny = %+v, %v", view, err)
	}
	_, err = f.poll(st.Body.DeviceCode)
	wantProblem(t, err, http.StatusForbidden, CodeAccessDenied)
	if len(f.events) != 1 || f.events[0].Action != audit.ActionCLILoginDenied || f.events[0].Result != audit.ResultDenied {
		t.Fatalf("audit = %+v", f.events)
	}
	_, err = f.s.allow(as(f.bob, "bob"), &CLICodePath{Code: st.Body.UserCode})
	wantProblem(t, err, http.StatusConflict, CodeUserCodeUsed)
}

func TestDeviceFlowExpires(t *testing.T) {
	f := newFixture(t)
	st := f.start(t, "laptop")
	f.clock.advance(RequestTTL)
	_, err := f.poll(st.Body.DeviceCode)
	wantProblem(t, err, http.StatusGone, CodeExpired)
	view, err := f.s.lookup(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode})
	if err != nil || view.Body.Status != StatusExpired {
		t.Fatalf("lookup after expiry = %+v, %v", view, err)
	}
	_, err = f.s.allow(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode})
	wantProblem(t, err, http.StatusGone, CodeUserCodeExpired)
	// Long after, the request is forgotten.
	f.clock.advance(keepAfterExpiry)
	_, err = f.poll(st.Body.DeviceCode)
	wantProblem(t, err, http.StatusGone, CodeExpired)
	_, err = f.s.lookup(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode})
	wantProblem(t, err, http.StatusNotFound, CodeUserCodeInvalid)
}

func TestDeviceFlowRefusesDisabledUser(t *testing.T) {
	f := newFixture(t)
	st := f.start(t, "laptop")
	if _, err := f.s.allow(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode}); err != nil {
		t.Fatal(err)
	}
	now := f.clock.now()
	f.accts.users[f.alice].DisabledAt = &now
	_, err := f.poll(st.Body.DeviceCode)
	wantProblem(t, err, http.StatusForbidden, CodeAccessDenied)
}

func TestUserCodeGuessingIsThrottled(t *testing.T) {
	f := newFixture(t)
	st := f.start(t, "laptop")
	ctx := as(f.alice, "alice")
	for range maxCodeFailures {
		_, err := f.s.lookup(ctx, &CLICodePath{Code: "BBBB-BBBB"})
		wantProblem(t, err, http.StatusNotFound, CodeUserCodeInvalid)
	}
	// Even the right code is refused once the limit is reached.
	_, err := f.s.lookup(ctx, &CLICodePath{Code: st.Body.UserCode})
	wantProblem(t, err, http.StatusTooManyRequests, apierr.CodeRateLimited)
	// Other users are not affected.
	if _, err := f.s.lookup(as(f.bob, "bob"), &CLICodePath{Code: st.Body.UserCode}); err != nil {
		t.Fatalf("bob: %v", err)
	}
	// Malformed codes count as wrong too.
	_, err = f.s.lookup(as(f.bob, "bob"), &CLICodePath{Code: "AAAA-AAAA"})
	wantProblem(t, err, http.StatusNotFound, CodeUserCodeInvalid)
}

func TestStartIsThrottledPerAddress(t *testing.T) {
	f := newFixture(t)
	for range maxStarts {
		f.start(t, "laptop")
	}
	in := &StartCLILoginInput{}
	in.Body.DeviceName = "laptop"
	_, err := f.s.start(device(), in)
	wantProblem(t, err, http.StatusTooManyRequests, apierr.CodeRateLimited)
}

func TestStartChecksDeviceName(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"   ", "evil‮exe", "tab\there", strings.Repeat("x", 65)} {
		in := &StartCLILoginInput{}
		in.Body.DeviceName = name
		_, err := f.s.start(device(), in)
		wantProblem(t, err, http.StatusUnprocessableEntity, apierr.CodeValidation)
	}
	// Without a public address the page address is a path; envark adds its server.
	f.s.PublicURL = ""
	st := f.start(t, "  我的电脑  ")
	if st.Body.VerificationURI != "/cli/confirm" {
		t.Fatalf("relative verification address %q", st.Body.VerificationURI)
	}
	view, err := f.s.lookup(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode})
	if err != nil || view.Body.DeviceName != "我的电脑" {
		t.Fatalf("device name = %+v, %v", view, err)
	}
}

// login runs the whole flow for alice and returns the token.
func (f *fixture) login(t *testing.T, name string) string {
	t.Helper()
	st := f.start(t, name)
	if _, err := f.s.allow(as(f.alice, "alice"), &CLICodePath{Code: st.Body.UserCode}); err != nil {
		t.Fatal(err)
	}
	tok, err := f.poll(st.Body.DeviceCode)
	if err != nil {
		t.Fatal(err)
	}
	return tok.Body.AccessToken
}

func TestTokenLifecycle(t *testing.T) {
	f := newFixture(t)
	laptop := f.login(t, "laptop")
	desktop := f.login(t, "desktop")

	// The device list shows both, and only to their owner.
	list, err := f.s.list(as(f.alice, "alice"), nil)
	if err != nil || len(list.Body.Logins) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if other, _ := f.s.list(as(f.bob, "bob"), nil); len(other.Body.Logins) != 0 {
		t.Fatalf("bob sees %+v", other.Body.Logins)
	}

	// whoami names the device of the token used.
	p, err := f.s.Resolve(context.Background(), desktop, "")
	if err != nil {
		t.Fatal(err)
	}
	who, err := f.s.whoami(auth.WithPrincipal(context.Background(), p), nil)
	if err != nil || who.Body.Device.Name != "desktop" || who.Body.User.Username != "alice" || who.Body.Orgs[0].Slug != "acme" {
		t.Fatalf("whoami = %+v, %v", who, err)
	}

	// envark logout ends that device only.
	if _, err := f.s.logout(auth.WithPrincipal(context.Background(), p), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Resolve(context.Background(), desktop, ""); err == nil {
		t.Fatal("token works after logout")
	}
	if _, err := f.s.Resolve(context.Background(), laptop, ""); err != nil {
		t.Fatalf("other device after logout: %v", err)
	}

	// Revoking in 个人设置: bob cannot revoke alice's device; alice can.
	p, _ = f.s.Resolve(context.Background(), laptop, "")
	_, err = f.s.revoke(as(f.bob, "bob"), &CLILoginPath{ID: p.CLI.ID.String()})
	wantProblem(t, err, http.StatusNotFound, apierr.CodeNotFound)
	if _, err := f.s.revoke(as(f.alice, "alice"), &CLILoginPath{ID: p.CLI.ID.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Resolve(context.Background(), laptop, ""); err == nil {
		t.Fatal("token works after revocation")
	}
	actions := []string{}
	for _, e := range f.events {
		actions = append(actions, e.Action)
	}
	want := []string{audit.ActionCLILogin, audit.ActionCLILogin, audit.ActionCLILogout, audit.ActionCLIRevoke}
	if strings.Join(actions, ",") != strings.Join(want, ",") {
		t.Fatalf("audit actions %v, want %v", actions, want)
	}
}

func TestTokenEndsWithAccount(t *testing.T) {
	f := newFixture(t)
	token := f.login(t, "laptop")
	resolve := func() error { _, err := f.s.Resolve(context.Background(), token, ""); return err }
	if err := resolve(); err != nil {
		t.Fatal(err)
	}

	// A password changed after the login ends it.
	changed := f.clock.now().Add(time.Second)
	f.accts.users[f.alice].PasswordChangedAt = &changed
	wantProblem(t, resolve(), http.StatusUnauthorized, apierr.CodeUnauthenticated)
	f.accts.users[f.alice].PasswordChangedAt = nil

	// So does a disabled account.
	disabled := f.clock.now()
	f.accts.users[f.alice].DisabledAt = &disabled
	wantProblem(t, resolve(), http.StatusUnauthorized, apierr.CodeUnauthenticated)
	f.accts.users[f.alice].DisabledAt = nil

	// Unused for longer than the idle limit, the login ends and leaves the list.
	f.clock.advance(IdleLimit + time.Hour)
	if list, _ := f.s.list(as(f.alice, "alice"), nil); len(list.Body.Logins) != 0 {
		t.Fatalf("idle login listed: %+v", list.Body.Logins)
	}
	wantProblem(t, resolve(), http.StatusUnauthorized, apierr.CodeUnauthenticated)
	if len(f.accts.tokens) != 0 {
		t.Fatal("idle token kept")
	}
}

func TestResolveRefusesOtherTokens(t *testing.T) {
	f := newFixture(t)
	for _, tok := range []string{"", "evm_machine", "evc_unknown", "evc_" + strings.Repeat("x", 200)} {
		_, err := f.s.Resolve(context.Background(), tok, "")
		wantProblem(t, err, http.StatusUnauthorized, apierr.CodeUnauthenticated)
	}
}

func TestNormalizeUserCode(t *testing.T) {
	cases := map[string]string{
		"WDJB-MJHT":   "WDJB-MJHT",
		"wdjbmjht":    "WDJB-MJHT",
		" wdjb mjht ": "WDJB-MJHT",
		"WDJB-MJH":    "",
		"WDJB-MJHA":   "", // vowels are never used
		"ＷDJB-MJHT":   "",
	}
	for in, want := range cases {
		got, ok := normalizeUserCode(in)
		if got != want || ok != (want != "") {
			t.Errorf("normalizeUserCode(%q) = %q, %v", in, got, ok)
		}
	}
	for range 200 {
		c := newUserCode()
		if n, ok := normalizeUserCode(c); !ok || n != c {
			t.Fatalf("generated code %q does not normalize", c)
		}
	}
}
