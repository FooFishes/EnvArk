package server

// End-to-end test of 实例审计, the instance audit log: who may read it, which
// operations go there rather than into an organization's log, and its
// filters, paging and export. Like integration_test.go it runs only when
// ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL are set.

import (
	"context"
	"encoding/csv"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/testenv"
)

type logEvent struct {
	ID       string         `json:"id"`
	At       time.Time      `json:"at"`
	Actor    string         `json:"actor"`
	Action   string         `json:"action"`
	Resource string         `json:"resource"`
	Result   string         `json:"result"`
	Detail   map[string]any `json:"detail"`
}

// instanceAuditPage is a page of an audit log, the instance's or an organization's.
type instanceAuditPage struct {
	Events     []logEvent `json:"events"`
	NextCursor *string    `json:"next_cursor"`
	Actions    []string   `json:"actions"`
}

func (p instanceAuditPage) actions() []string {
	out := make([]string, len(p.Events))
	for i, e := range p.Events {
		out[i] = e.Action
	}
	return out
}

func TestIntegrationInstanceAudit(t *testing.T) {
	t.Parallel()
	s := startBackupServer(t, testenv.Get(t).DatabaseURL)
	a := setupBackupAdmin(t, s.Server) // alice: instance administrator and organization administrator
	alice := a.c
	k := newCLIKit(t)
	ctx := context.Background()
	started := time.Now()

	// The capability and the settings item that open the page.
	var meta struct {
		Capabilities []string `json:"capabilities"`
	}
	alice.must("GET", "/meta", nil, &meta)
	if !slices.Contains(meta.Capabilities, "instance_audit") {
		t.Fatalf("capabilities = %v", meta.Capabilities)
	}
	var access struct {
		Permissions map[string]string `json:"permissions"`
	}
	alice.must("GET", a.o, nil, &access)
	if access.Permissions["instance.audit"] == "" {
		t.Fatalf("alice's permissions = %v", access.Permissions)
	}

	// Only instance administrators read it: not the organization's auditor,
	// not a member, not anonymous callers.
	var bob, carol struct {
		ID string `json:"id"`
	}
	alice.must("POST", a.o+"/members", map[string]any{"username": "bob", "password": backupPW, "email": "bob@example.com"}, &bob)
	alice.must("POST", a.o+"/members", map[string]any{"username": "carol", "password": backupPW, "email": "carol@example.com"}, &carol)
	alice.must("POST", a.o+"/role-bindings", map[string]any{"role": "auditor", "subject_type": "user", "subject_id": bob.ID}, nil)
	bobc := newClient(t, s.Server)
	bobc.login("bob", backupPW)
	carolc := newClient(t, s.Server)
	carolc.login("carol", backupPW)
	bobc.must("GET", a.o+"/audit", nil, nil)
	var auditorAccess struct {
		Permissions map[string]string `json:"permissions"`
	}
	bobc.must("GET", a.o, nil, &auditorAccess)
	if _, ok := auditorAccess.Permissions["instance.audit"]; ok || auditorAccess.Permissions["audit.logs"] != "view" {
		t.Fatalf("the auditor's permissions = %v", auditorAccess.Permissions)
	}
	for _, c := range []*client{bobc, carolc} {
		c.expect(http.StatusForbidden, "forbidden", "GET", "/instance/audit", nil)
		c.expect(http.StatusForbidden, "forbidden", "GET", "/instance/audit/export", nil)
	}
	newClient(t, s.Server).expect(http.StatusUnauthorized, "unauthenticated", "GET", "/instance/audit", nil)

	// Instance-level operations: mail settings, a storage target and 立即备份.
	alice.must("PUT", "/instance/mail", map[string]any{"host": "smtp.example.com", "port": 587, "security": "starttls", "from": "EnvArk <envark@example.com>"}, nil)
	alice.must("POST", a.b+"/targets", map[string]any{"name": "local", "kind": "local", "path": t.TempDir()}, nil)
	run := a.snapshot()["local"]
	// The record is written just after the run's rows.
	deadline := time.Now().Add(10 * time.Second)
	for len(a.audit(audit.ActionBackupSnapshot)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the snapshot was not audited")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// A command-line login of a user of no organization goes to 实例审计;
	// one of a member goes to the organization's log only.
	if _, err := k.db.Pool.Exec(ctx, "delete from org_members where user_id = $1", carol.ID); err != nil {
		t.Fatal(err)
	}
	k.loginCLI(s.Server, carolc, "carol-laptop")
	k.loginCLI(s.Server, bobc, "bob-laptop")
	// So do web logins: carol's now goes to 实例审计, as does a failure with
	// a username that names no account.
	newClient(t, s.Server).login("carol", backupPW)
	newClient(t, s.Server).expect(http.StatusUnauthorized, "invalid_credentials", "POST", "/auth/login", map[string]string{"username": "nobody-here", "password": "wrong password"})

	var page instanceAuditPage
	alice.must("GET", "/instance/audit?limit=200", nil, &page)
	if !slices.Equal(page.Actions, audit.InstanceActions) {
		t.Fatalf("actions offered = %v", page.Actions)
	}
	got := page.actions()
	for _, want := range []string{audit.ActionCLILogin, audit.ActionBackupSnapshot, audit.ActionBackupTargetCreate, audit.ActionMailUpdate, audit.ActionLogin, audit.ActionLoginFailed} {
		if !slices.Contains(got, want) {
			t.Fatalf("instance log lacks %s: %v", want, got)
		}
	}
	for _, orgOnly := range []string{audit.ActionMemberCreate, audit.ActionRoleGrant, audit.ActionInstanceInit} {
		if slices.Contains(got, orgOnly) {
			t.Fatalf("instance log holds %s: %v", orgOnly, got)
		}
	}
	for i := 1; i < len(page.Events); i++ {
		if page.Events[i].At.After(page.Events[i-1].At) {
			t.Fatalf("events out of order: %v then %v", page.Events[i-1].At, page.Events[i].At)
		}
	}
	var cliLogins []string
	for _, e := range page.Events {
		if e.Action == audit.ActionCLILogin {
			cliLogins = append(cliLogins, e.Actor+"/"+e.Resource)
		}
	}
	if !slices.Equal(cliLogins, []string{"carol/carol-laptop"}) {
		t.Fatalf("command-line logins in 实例审计 = %v", cliLogins)
	}
	var webLogins []string
	for _, e := range page.Events {
		if e.Action == audit.ActionLogin || e.Action == audit.ActionLoginFailed {
			webLogins = append(webLogins, e.Action+"/"+e.Resource)
		}
	}
	if !slices.Equal(webLogins, []string{audit.ActionLoginFailed + "/nobody-here", audit.ActionLogin + "/carol"}) {
		t.Fatalf("web logins in 实例审计 = %v", webLogins)
	}
	if snap := a.audit(audit.ActionBackupSnapshot); len(snap) != 1 || snap[0].Actor != "alice" || snap[0].Resource != run.Object || snap[0].Detail["origin"] != "manual" {
		t.Fatalf("snapshot events = %+v", snap)
	}

	// The organization's log keeps its own operations and none of the instance's.
	var orgPage instanceAuditPage
	alice.must("GET", a.o+"/audit?limit=200", nil, &orgPage)
	orgGot := orgPage.actions()
	for _, want := range []string{audit.ActionMemberCreate, audit.ActionRoleGrant, audit.ActionCLILogin, audit.ActionLogin} {
		if !slices.Contains(orgGot, want) {
			t.Fatalf("organization log lacks %s: %v", want, orgGot)
		}
	}
	for _, instanceOnly := range []string{audit.ActionMailUpdate, audit.ActionBackupSnapshot, audit.ActionBackupTargetCreate} {
		if slices.Contains(orgGot, instanceOnly) {
			t.Fatalf("organization log holds %s: %v", instanceOnly, orgGot)
		}
	}
	for _, e := range orgPage.Events {
		if e.Action == audit.ActionCLILogin && e.Actor != "bob" {
			t.Fatalf("command-line login of %s in the organization's log", e.Actor)
		}
		if e.Action == audit.ActionLoginFailed && e.Resource == "nobody-here" {
			t.Fatal("a login with an unknown username is in the organization's log")
		}
	}

	// Filters: actor, resource, action and time range, as in the organization's log.
	alice.must("GET", "/instance/audit?action=mail.update", nil, &page)
	if len(page.Events) != 1 || page.Events[0].Actor != "alice" || page.Events[0].Detail["host"] != "smtp.example.com" {
		t.Fatalf("mail events = %+v", page.Events)
	}
	alice.must("GET", "/instance/audit?actor=CAR", nil, &page)
	if len(page.Events) == 0 || slices.ContainsFunc(page.Events, func(e logEvent) bool { return e.Actor != "carol" }) {
		t.Fatalf("events by carol = %+v", page.Events)
	}
	alice.must("GET", "/instance/audit?resource=local&action=backup.target_create", nil, &page)
	if len(page.Events) != 1 || page.Events[0].Resource != "local" {
		t.Fatalf("target events = %+v", page.Events)
	}
	before := url.QueryEscape(started.Add(-time.Hour).UTC().Format(time.RFC3339))
	alice.must("GET", "/instance/audit?to="+before, nil, &page)
	if len(page.Events) != 0 {
		t.Fatalf("events before the test started = %+v", page.Events)
	}

	// Paging walks every event once, newest first.
	var all instanceAuditPage
	alice.must("GET", "/instance/audit?limit=200", nil, &all)
	var paged []string
	cursor := ""
	for range len(all.Events) + 1 {
		var p instanceAuditPage
		alice.must("GET", "/instance/audit?limit=2&cursor="+url.QueryEscape(cursor), nil, &p)
		for _, e := range p.Events {
			paged = append(paged, e.ID)
		}
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	ids := make([]string, len(all.Events))
	for i, e := range all.Events {
		ids[i] = e.ID
	}
	if !slices.Equal(paged, ids) {
		t.Fatalf("paged %v, want %v", paged, ids)
	}
	alice.expect(http.StatusUnprocessableEntity, "validation_failed", "GET", "/instance/audit?cursor=bogus", nil)

	// Export: a CSV of the events matching the filter.
	resp, err := alice.http.Get(alice.base + "/instance/audit/export?action=" + audit.ActionMailUpdate)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), `filename="envark-instance-audit-`) {
		t.Fatalf("export: %d %v\n%s", resp.StatusCode, resp.Header, raw)
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(raw), "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[1][2] != "alice" || rows[1][3] != audit.ActionMailUpdate || rows[1][5] != "mail" {
		t.Fatalf("exported rows = %v", rows)
	}
}
