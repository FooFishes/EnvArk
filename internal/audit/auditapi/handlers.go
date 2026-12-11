// Package auditapi serves the audit log to organization administrators and auditors.
package auditapi

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// DefaultRange is the time range shown when none is chosen.
const DefaultRange = 7 * 24 * time.Hour

// maxExport caps one export file.
const maxExport = 50000

// Service serves the audit log.
type Service struct {
	DB     *db.DB
	Access *policy.Loader
}

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "listAuditEvents", Method: http.MethodGet, Path: "/orgs/{org}/audit",
		Summary: "Search the audit log, newest first", Tags: []string{"audit"}, Security: httpapi.SessionAuth,
	}, s.list)
	huma.Register(api.V1, huma.Operation{
		OperationID: "exportAuditEvents", Method: http.MethodGet, Path: "/orgs/{org}/audit/export",
		Summary: "Download the audit events matching a filter as CSV", Tags: []string{"audit"}, Security: httpapi.SessionAuth,
	}, s.export)
}

// Filter narrows the audit log.
type Filter struct {
	Org      string    `path:"org"`
	Actor    string    `query:"actor" doc:"Part of the actor name"`
	Resource string    `query:"resource" doc:"Part of the resource name"`
	Action   string    `query:"action" doc:"Exact action"`
	From     time.Time `query:"from" doc:"Start of the range; default seven days ago"`
	To       time.Time `query:"to" doc:"End of the range; default now"`
}

func (f Filter) params(org uuid.UUID) gen.ListAuditEventsParams {
	p := gen.ListAuditEventsParams{OrgID: &org, FromTime: f.From, ToTime: f.To}
	if p.ToTime.IsZero() {
		p.ToTime = time.Now().Add(time.Minute)
	}
	if p.FromTime.IsZero() {
		p.FromTime = p.ToTime.Add(-DefaultRange)
	}
	if f.Actor != "" {
		p.Actor = &f.Actor
	}
	if f.Resource != "" {
		p.Resource = &f.Resource
	}
	if f.Action != "" {
		p.Action = &f.Action
	}
	return p
}

// ListInput adds paging to the filter.
type ListInput struct {
	Filter
	Cursor string `query:"cursor" doc:"next_cursor from the previous page"`
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

// EventView is one audit record.
type EventView struct {
	ID           string          `json:"id" format:"uuid"`
	At           time.Time       `json:"at"`
	ActorType    string          `json:"actor_type" enum:"user,machine,system"`
	Actor        string          `json:"actor"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	Resource     string          `json:"resource"`
	Result       string          `json:"result" enum:"success,denied,failure"`
	IP           *string         `json:"ip"`
	Detail       json.RawMessage `json:"detail"`
}

// ListOutput is one page of the audit log.
type ListOutput struct {
	Body struct {
		Events     []EventView `json:"events"`
		NextCursor *string     `json:"next_cursor"`
		Actions    []string    `json:"actions" doc:"Every action, for the filter"`
	}
}

func (s *Service) access(ctx context.Context, org string) (*policy.Access, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("audit.logs", policy.View); err != nil {
		return nil, err
	}
	return acc, nil
}

func (s *Service) list(ctx context.Context, in *ListInput) (*ListOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p := in.Filter.params(acc.Org.ID)
	if in.Cursor != "" {
		t, id, ok := parseCursor(in.Cursor)
		if !ok {
			return nil, apierr.Invalid(apierr.Field("query.cursor", "invalid", "invalid cursor"))
		}
		p.BeforeTime, p.BeforeID = &t, &id
	}
	p.RowLimit = int32(in.Limit + 1)
	rows, err := s.DB.ListAuditEvents(ctx, p)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ListOutput{}
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		last := rows[len(rows)-1]
		c := last.OccurredAt.UTC().Format(time.RFC3339Nano) + "_" + last.ID.String()
		out.Body.NextCursor = &c
	}
	out.Body.Actions = audit.AllActions
	out.Body.Events = make([]EventView, 0, len(rows))
	for _, r := range rows {
		out.Body.Events = append(out.Body.Events, view(r))
	}
	return out, nil
}

func view(r gen.AuditEvent) EventView {
	return EventView{
		ID: r.ID.String(), At: r.OccurredAt, ActorType: r.ActorType, Actor: r.ActorName, Action: r.Action,
		ResourceType: r.ResourceType, Resource: r.Resource, Result: r.Result, IP: r.Ip, Detail: r.Detail,
	}
}

func parseCursor(c string) (time.Time, uuid.UUID, bool) {
	for i := len(c) - 1; i >= 0; i-- {
		if c[i] == '_' {
			t, err1 := time.Parse(time.RFC3339Nano, c[:i])
			id, err2 := uuid.Parse(c[i+1:])
			return t, id, err1 == nil && err2 == nil
		}
	}
	return time.Time{}, uuid.UUID{}, false
}

// ExportOutput is a CSV file.
type ExportOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               []byte
}

func (s *Service) export(ctx context.Context, in *Filter) (*ExportOutput, error) {
	acc, err := s.access(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	p := in.params(acc.Org.ID)
	p.RowLimit = maxExport
	rows, err := s.DB.ListAuditEvents(ctx, p)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var buf bytes.Buffer
	buf.WriteString("\uFEFF") // spreadsheet apps need the BOM to read UTF-8
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"time", "actor_type", "actor", "action", "resource_type", "resource", "result", "ip", "detail"})
	for _, r := range rows {
		ip := ""
		if r.Ip != nil {
			ip = *r.Ip
		}
		_ = w.Write([]string{
			r.OccurredAt.UTC().Format(time.RFC3339), r.ActorType, r.ActorName, r.Action, r.ResourceType, r.Resource, r.Result, ip, string(r.Detail),
		})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, apierr.Internal(err)
	}
	name := "envark-audit-" + time.Now().UTC().Format("20060102-150405") + ".csv"
	return &ExportOutput{ContentType: "text/csv; charset=utf-8", ContentDisposition: `attachment; filename="` + name + `"`, Body: buf.Bytes()}, nil
}
