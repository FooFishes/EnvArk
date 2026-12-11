package auditapi

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

func status(err error) int {
	var p *apierr.Problem
	if errors.As(err, &p) {
		return p.Status
	}
	return 0
}

func TestRequireInstanceAdmin(t *testing.T) {
	ctx := context.Background()
	if got := status(requireInstanceAdmin(ctx)); got != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d, want 401", got)
	}
	member := auth.WithPrincipal(ctx, &auth.Principal{UserID: uuid.New(), Username: "bob"})
	if got := status(requireInstanceAdmin(member)); got != http.StatusForbidden {
		t.Fatalf("member: %d, want 403", got)
	}
	machine := auth.WithPrincipal(ctx, &auth.Principal{IsInstanceAdmin: true, Machine: &auth.Machine{ID: uuid.New(), Name: "ci"}})
	if got := status(requireInstanceAdmin(machine)); got != http.StatusForbidden {
		t.Fatalf("machine: %d, want 403", got)
	}
	admin := auth.WithPrincipal(ctx, &auth.Principal{UserID: uuid.New(), Username: "alice", IsInstanceAdmin: true})
	if err := requireInstanceAdmin(admin); err != nil {
		t.Fatalf("instance administrator: %v", err)
	}
}

func TestInstanceItem(t *testing.T) {
	admin := policy.NewSettings()
	admin.AddInstanceAdmin()
	if admin.Snapshot()[InstanceItem] == "" {
		t.Fatalf("instance administrators lack %s: %v", InstanceItem, admin.Snapshot())
	}
	// Custom roles cannot reach the instance group, item by item either.
	custom := policy.NewSettings()
	custom.AddBuiltin(policy.RoleOrgAdmin)
	custom.AddCustom([]byte(`{"groups":{"instance":"view"},"items":{"instance.audit":"view"}}`))
	if custom.Can(InstanceItem, policy.View) {
		t.Fatal("an organization role opened the instance audit log")
	}
}

func TestInstanceActions(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range audit.InstanceActions {
		if !slices.Contains(audit.AllActions, a) {
			t.Errorf("%s is not in AllActions", a)
		}
		if seen[a] {
			t.Errorf("%s listed twice", a)
		}
		seen[a] = true
	}
	for _, a := range []string{audit.ActionBackupSnapshot, audit.ActionInstanceRestore, audit.ActionMailUpdate, audit.ActionIdpCreate, audit.ActionCLILogin} {
		if !seen[a] {
			t.Errorf("%s missing from InstanceActions", a)
		}
	}
}

func TestFilterDefaults(t *testing.T) {
	p := Filter{}.params()
	if p.Actor != nil || p.Resource != nil || p.Action != nil || p.OrgID != nil {
		t.Fatalf("empty filter = %+v", p)
	}
	if d := p.ToTime.Sub(p.FromTime); d != DefaultRange {
		t.Fatalf("default range %s, want %s", d, DefaultRange)
	}
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	p = Filter{Actor: "ali", Action: audit.ActionIdpCreate, From: from}.params()
	if *p.Actor != "ali" || *p.Action != audit.ActionIdpCreate || !p.FromTime.Equal(from) || p.Resource != nil {
		t.Fatalf("filter = %+v", p)
	}
}

// fakeLog serves events from memory the way the queries do: newest first,
// before the cursor, at most RowLimit.
func fakeLog(events []gen.AuditEvent, actions []string) (auditLog, *[]gen.ListAuditEventsParams) {
	var calls []gen.ListAuditEventsParams
	return auditLog{
		events: func(_ context.Context, p gen.ListAuditEventsParams) ([]gen.AuditEvent, error) {
			calls = append(calls, p)
			var out []gen.AuditEvent
			for _, e := range events {
				if p.BeforeTime != nil && !e.OccurredAt.Before(*p.BeforeTime) {
					continue
				}
				if p.Action != nil && e.Action != *p.Action {
					continue
				}
				if len(out) == int(p.RowLimit) {
					break
				}
				out = append(out, e)
			}
			return out, nil
		},
		actions: actions,
		file:    "envark-instance-audit-",
	}, &calls
}

func sampleEvents(n int) []gen.AuditEvent {
	start := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	out := make([]gen.AuditEvent, n)
	for i := range out {
		out[i] = gen.AuditEvent{
			ID: uuid.NewV7(), OccurredAt: start.Add(-time.Duration(i) * time.Minute), ActorType: "user", ActorName: "alice",
			Action: audit.ActionBackupSnapshot, ResourceType: "backup", Resource: "envark-snapshot", Result: audit.ResultSuccess,
			Detail: []byte(`{"origin":"manual"}`),
		}
	}
	out[1].Action = audit.ActionIdpCreate
	return out
}

func TestPageWalksTheCursor(t *testing.T) {
	l, calls := fakeLog(sampleEvents(5), audit.InstanceActions)
	ctx := context.Background()
	var ids []string
	cursor := ""
	for range 4 {
		out, err := l.page(ctx, Filter{}, Page{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out.Body.Actions, audit.InstanceActions) {
			t.Fatalf("actions = %v", out.Body.Actions)
		}
		for _, e := range out.Body.Events {
			ids = append(ids, e.ID)
		}
		if out.Body.NextCursor == nil {
			break
		}
		cursor = *out.Body.NextCursor
	}
	if len(ids) != 5 || len(*calls) != 3 {
		t.Fatalf("paged %d events in %d calls, want 5 in 3", len(ids), len(*calls))
	}
	if (*calls)[0].RowLimit != 3 {
		t.Fatalf("asked for %d rows, want one more than the page", (*calls)[0].RowLimit)
	}

	if _, err := l.page(ctx, Filter{}, Page{Cursor: "bogus", Limit: 2}); status(err) != http.StatusUnprocessableEntity {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestExportWritesTheFilteredEvents(t *testing.T) {
	l, calls := fakeLog(sampleEvents(3), audit.InstanceActions)
	out, err := l.export(context.Background(), Filter{Action: audit.ActionIdpCreate})
	if err != nil {
		t.Fatal(err)
	}
	if (*calls)[0].RowLimit != maxExport {
		t.Fatalf("export limit %d", (*calls)[0].RowLimit)
	}
	if !strings.HasPrefix(out.ContentDisposition, `attachment; filename="envark-instance-audit-`) || !strings.HasPrefix(out.ContentType, "text/csv") {
		t.Fatalf("headers %q %q", out.ContentType, out.ContentDisposition)
	}
	body := strings.TrimPrefix(string(out.Body), "\uFEFF")
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0][3] != "action" || rows[1][3] != audit.ActionIdpCreate || rows[1][2] != "alice" {
		t.Fatalf("csv = %v", rows)
	}
}
