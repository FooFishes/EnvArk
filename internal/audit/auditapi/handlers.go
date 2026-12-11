// Package auditapi serves the audit logs: an organization's 审计日志 to its
// administrators and auditors, and the instance's 实例审计, the operations
// recorded without an organization, to instance administrators.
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
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// DefaultRange is the time range shown when none is chosen.
const DefaultRange = 7 * 24 * time.Hour

// maxExport caps one export file.
const maxExport = 50000

// Settings items that open the two logs.
const (
	OrgItem = "audit.logs"
	// InstanceItem opens 实例审计. Only instance administrators hold it.
	InstanceItem = "instance.audit"
)

// Service serves the audit logs.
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
	huma.Register(api.V1, huma.Operation{
		OperationID: "listInstanceAuditEvents", Method: http.MethodGet, Path: "/instance/audit",
		Summary:     "Search the instance audit log, newest first",
		Description: "Operations recorded without an organization: snapshots, restores, instance settings, identity providers and logins. Instance administrators only.",
		Tags:        []string{"audit"}, Security: httpapi.SessionAuth,
	}, s.listInstance)
	huma.Register(api.V1, huma.Operation{
		OperationID: "exportInstanceAuditEvents", Method: http.MethodGet, Path: "/instance/audit/export",
		Summary: "Download the instance audit events matching a filter as CSV", Tags: []string{"audit"}, Security: httpapi.SessionAuth,
	}, s.exportInstance)
}

// OrgPath selects the organization whose log is read.
type OrgPath struct {
	Org string `path:"org"`
}

// Filter narrows an audit log.
type Filter struct {
	Actor    string    `query:"actor" doc:"Part of the actor name"`
	Resource string    `query:"resource" doc:"Part of the resource name"`
	Action   string    `query:"action" doc:"Exact action"`
	From     time.Time `query:"from" doc:"Start of the range; default seven days ago"`
	To       time.Time `query:"to" doc:"End of the range; default now"`
}

func (f Filter) params() gen.ListAuditEventsParams {
	p := gen.ListAuditEventsParams{FromTime: f.From, ToTime: f.To}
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

// Page selects one page of a log.
type Page struct {
	Cursor string `query:"cursor" doc:"next_cursor from the previous page"`
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

// ListInput searches an organization's log.
type ListInput struct {
	OrgPath
	Filter
	Page
}

// ExportInput exports an organization's log.
type ExportInput struct {
	OrgPath
	Filter
}

// InstanceListInput searches the instance audit log.
type InstanceListInput struct {
	Filter
	Page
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

// ListOutput is one page of an audit log.
type ListOutput struct {
	Body struct {
		Events     []EventView `json:"events"`
		NextCursor *string     `json:"next_cursor"`
		Actions    []string    `json:"actions" doc:"Every action this log can hold, for the filter"`
	}
}

// auditLog is one audit log: an organization's, or the instance's.
type auditLog struct {
	events func(context.Context, gen.ListAuditEventsParams) ([]gen.AuditEvent, error)
	// actions are offered as the action filter.
	actions []string
	// file starts the name of an export.
	file string
}

func (s *Service) orgLog(ctx context.Context, org string) (auditLog, error) {
	acc, err := s.Access.ForOrg(ctx, org)
	if err != nil {
		return auditLog{}, err
	}
	if err := acc.Require(OrgItem, policy.View); err != nil {
		return auditLog{}, err
	}
	return auditLog{
		events: func(ctx context.Context, p gen.ListAuditEventsParams) ([]gen.AuditEvent, error) {
			p.OrgID = &acc.Org.ID
			return s.DB.ListAuditEvents(ctx, p)
		},
		actions: audit.AllActions,
		file:    "envark-audit-",
	}, nil
}

func (s *Service) instanceLog(ctx context.Context) (auditLog, error) {
	if err := requireInstanceAdmin(ctx); err != nil {
		return auditLog{}, err
	}
	return auditLog{
		events: func(ctx context.Context, p gen.ListAuditEventsParams) ([]gen.AuditEvent, error) {
			return s.DB.ListInstanceAuditEvents(ctx, gen.ListInstanceAuditEventsParams{
				FromTime: p.FromTime, ToTime: p.ToTime, Actor: p.Actor, Resource: p.Resource, Action: p.Action,
				BeforeTime: p.BeforeTime, BeforeID: p.BeforeID, RowLimit: p.RowLimit,
			})
		},
		actions: audit.InstanceActions,
		file:    "envark-instance-audit-",
	}, nil
}

// requireInstanceAdmin allows callers holding InstanceItem: the instance
// group goes to instance administrators only.
func requireInstanceAdmin(ctx context.Context) error {
	p := auth.FromContext(ctx)
	if p == nil {
		return apierr.Unauthenticated()
	}
	st := policy.NewSettings()
	if p.IsInstanceAdmin && !p.IsMachine() {
		st.AddInstanceAdmin()
	}
	if !st.Can(InstanceItem, policy.View) {
		return apierr.Forbidden()
	}
	return nil
}

func (s *Service) list(ctx context.Context, in *ListInput) (*ListOutput, error) {
	l, err := s.orgLog(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	return l.page(ctx, in.Filter, in.Page)
}

func (s *Service) listInstance(ctx context.Context, in *InstanceListInput) (*ListOutput, error) {
	l, err := s.instanceLog(ctx)
	if err != nil {
		return nil, err
	}
	return l.page(ctx, in.Filter, in.Page)
}

func (l auditLog) page(ctx context.Context, f Filter, pg Page) (*ListOutput, error) {
	p := f.params()
	if pg.Cursor != "" {
		t, id, ok := parseCursor(pg.Cursor)
		if !ok {
			return nil, apierr.Invalid(apierr.Field("query.cursor", "invalid", "invalid cursor"))
		}
		p.BeforeTime, p.BeforeID = &t, &id
	}
	p.RowLimit = int32(pg.Limit + 1)
	rows, err := l.events(ctx, p)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ListOutput{}
	if len(rows) > pg.Limit {
		rows = rows[:pg.Limit]
		last := rows[len(rows)-1]
		c := last.OccurredAt.UTC().Format(time.RFC3339Nano) + "_" + last.ID.String()
		out.Body.NextCursor = &c
	}
	out.Body.Actions = l.actions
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

func (s *Service) export(ctx context.Context, in *ExportInput) (*ExportOutput, error) {
	l, err := s.orgLog(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	return l.export(ctx, in.Filter)
}

func (s *Service) exportInstance(ctx context.Context, in *Filter) (*ExportOutput, error) {
	l, err := s.instanceLog(ctx)
	if err != nil {
		return nil, err
	}
	return l.export(ctx, *in)
}

func (l auditLog) export(ctx context.Context, f Filter) (*ExportOutput, error) {
	p := f.params()
	p.RowLimit = maxExport
	rows, err := l.events(ctx, p)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	body, err := writeCSV(rows)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	name := l.file + time.Now().UTC().Format("20060102-150405") + ".csv"
	return &ExportOutput{ContentType: "text/csv; charset=utf-8", ContentDisposition: `attachment; filename="` + name + `"`, Body: body}, nil
}

func writeCSV(rows []gen.AuditEvent) ([]byte, error) {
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
	return buf.Bytes(), w.Error()
}
