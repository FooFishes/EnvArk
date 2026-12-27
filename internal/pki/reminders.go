package pki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/notify"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Expiry reminders run inside the server process. Every scan finds current
// certificate versions whose days left reached a reminder point and claims
// the point in the database, so each point is sent once per version even
// across restarts and several server processes. Claiming writes the audit
// event and one delivery per channel target; deliveries are then sent, and
// failed ones retried, independently of each other.

// EventExpiring is the event of an expiry reminder.
const EventExpiring = "certificate.expiring"

// Delivery channels.
const (
	ChannelConsole = "console"
	ChannelWebhook = "webhook"
	ChannelEmail   = "email"
)

// Delivery states.
const (
	DeliveryPending = "pending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
)

// ReminderEvent is the body of a reminder webhook, and what emails are written from.
type ReminderEvent struct {
	Event        string            `json:"event"`
	Org          identity.EventOrg `json:"org"`
	Certificate  EventCertificate  `json:"certificate"`
	ExpiresAt    time.Time         `json:"expires_at"`
	DaysLeft     int               `json:"days_left"`
	ReminderDays int               `json:"reminder_days"`
	URL          string            `json:"url,omitempty" doc:"The certificate in the Web console"`
	OccurredAt   time.Time         `json:"occurred_at"`
}

// EventCertificate names the certificate of an event.
type EventCertificate struct {
	ID       string `json:"id"`
	Project  string `json:"project"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Subject  string `json:"subject,omitempty"`
	Version  int    `json:"version"`
}

// CertRef is the certificate a reminder is about.
type CertRef struct {
	ProjectID uuid.UUID
	Name      string
}

// Channel delivers reminders one way.
type Channel interface {
	Name() string
	// Targets lists where a reminder about the certificate goes. It runs
	// when the point is claimed; an empty list skips the channel.
	Targets(ctx context.Context, q *gen.Queries, org gen.Org, cert CertRef) ([]string, error)
	// Deliver sends the event to one target.
	Deliver(ctx context.Context, org gen.Org, target string, ev ReminderEvent) error
}

// Scheduler sends expiry reminders.
type Scheduler struct {
	DB   *db.DB
	Keys *seal.Keyring
	Log  *slog.Logger
	// PublicURL is the Web console address that events link to.
	PublicURL string
	// Channels default to the console, webhooks and email.
	Channels []Channel
	// ScanEvery is how often certificates are checked; deliveries are tried every minute.
	ScanEvery time.Duration
}

// DefaultChannels are the console, the organization's webhooks and email to
// the members who may change certificates.
func DefaultChannels(d *db.DB, keys *seal.Keyring) []Channel {
	return []Channel{ConsoleChannel{}, &WebhookChannel{Keys: keys}, &EmailChannel{DB: d, Keys: keys}}
}

// Run scans and delivers until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	if s.Channels == nil {
		s.Channels = DefaultChannels(s.DB, s.Keys)
	}
	every := s.ScanEvery
	if every <= 0 {
		every = 15 * time.Minute
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var last time.Time
	for {
		// While the server is sealed reminders wait, without failing, until
		// it is unsealed.
		if s.Keys.Sealed() {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			continue
		}
		if time.Since(last) >= every {
			last = time.Now()
			if err := s.Scan(ctx, last); err != nil && ctx.Err() == nil {
				s.Log.ErrorContext(ctx, "scan certificate expiry", "err", err)
			}
		}
		if err := s.Deliver(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.Log.ErrorContext(ctx, "deliver expiry reminders", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// horizon is beyond the largest reminder point an organization can set.
const horizon = 366 * day

// Scan claims every reminder point that is due at now.
func (s *Scheduler) Scan(ctx context.Context, now time.Time) error {
	rows, err := s.DB.ListReminderCandidates(ctx, gen.ListReminderCandidatesParams{Now: now, Horizon: now.Add(horizon)})
	if err != nil {
		return err
	}
	limits, err := identity.LoadInstanceLimits(ctx, s.DB.Queries)
	if err != nil {
		return err
	}
	for _, r := range rows {
		sent := make([]int, 0, len(r.Sent))
		for _, d := range r.Sent {
			sent = append(sent, int(d))
		}
		days, ok := DueReminder(ReminderPoints(r.OrgSettings, limits), *r.NotAfter, now, sent)
		if !ok {
			continue
		}
		if err := s.claim(ctx, r, days, now); err != nil {
			s.Log.ErrorContext(ctx, "claim expiry reminder", "certificate", r.Name, "days", days, "err", err)
		}
	}
	return nil
}

func (s *Scheduler) event(r gen.ListReminderCandidatesRow, days int, now time.Time) ReminderEvent {
	ev := ReminderEvent{
		Event: EventExpiring,
		Org:   identity.EventOrg{Slug: r.OrgSlug, Name: r.OrgName},
		Certificate: EventCertificate{
			ID: r.CertificateID.String(), Project: r.ProjectName, Name: r.Name, Category: r.Category, Subject: r.Subject, Version: int(r.Version),
		},
		ExpiresAt:    r.NotAfter.UTC(),
		DaysLeft:     DaysLeft(*r.NotAfter, now),
		ReminderDays: days,
		OccurredAt:   now.UTC(),
	}
	if base := strings.TrimRight(s.PublicURL, "/"); base != "" {
		ev.URL = base + "/o/" + url.PathEscape(r.OrgSlug) + "/certs/" + url.PathEscape(r.ProjectName) + "/" + url.PathEscape(r.Name)
	}
	return ev
}

// target is one delivery to create.
type target struct{ channel, to string }

// targets lists every delivery of a reminder about the certificate. A
// channel that fails to list its targets is skipped; the others still deliver.
func (s *Scheduler) targets(ctx context.Context, org gen.Org, cert CertRef) []target {
	var out []target
	for _, ch := range s.Channels {
		list, err := ch.Targets(ctx, s.DB.Queries, org, cert)
		if err != nil {
			s.Log.ErrorContext(ctx, "list reminder targets", "channel", ch.Name(), "err", err)
			continue
		}
		for _, t := range list {
			out = append(out, target{ch.Name(), t})
		}
	}
	return out
}

func (s *Scheduler) claim(ctx context.Context, r gen.ListReminderCandidatesRow, days int, now time.Time) error {
	ev := s.event(r, days, now)
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	org, err := s.DB.GetOrgByID(ctx, r.OrgID)
	if err != nil {
		return err
	}
	targets := s.targets(ctx, org, CertRef{ProjectID: r.ProjectID, Name: r.Name})
	return s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		n, err := q.ClaimReminder(ctx, gen.ClaimReminderParams{VersionID: r.VersionID, Days: int32(days)})
		if err != nil || n == 0 {
			return err // Another process claimed it.
		}
		for _, t := range targets {
			if err := q.InsertReminderDelivery(ctx, gen.InsertReminderDeliveryParams{
				ID: uuid.NewV7(), OrgID: r.OrgID, VersionID: r.VersionID, Days: int32(days),
				Channel: t.channel, Target: t.to, Payload: payload,
			}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &r.OrgID, Action: audit.ActionCertExpiryReminder, ResourceType: "certificate", Resource: r.ProjectName + "/" + r.Name,
			Detail: map[string]any{"version": r.Version, "days": days, "expires_at": ev.ExpiresAt},
		})
	})
}

// leaseTime keeps other processes away from a delivery while it is sent.
const leaseTime = 5 * time.Minute

// Deliver sends the deliveries due at now.
func (s *Scheduler) Deliver(ctx context.Context, now time.Time) error {
	for {
		batch, err := s.DB.LeaseReminderDeliveries(ctx, gen.LeaseReminderDeliveriesParams{LeaseUntil: now.Add(leaseTime), Now: now, MaxRows: 20})
		if err != nil {
			return err
		}
		for _, d := range batch {
			s.deliverOne(ctx, d)
		}
		if len(batch) < 20 || ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (s *Scheduler) deliverOne(ctx context.Context, d gen.CertificateReminderDelivery) {
	err := s.send(ctx, d)
	now := time.Now()
	p := gen.FinishReminderDeliveryParams{ID: d.ID, Status: DeliverySent, DeliveredAt: &now, NextAttemptAt: now}
	if err != nil {
		msg := err.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
		p.LastError, p.DeliveredAt = &msg, nil
		if next, ok := notify.NextAttempt(int(d.Attempts), now); ok && !errors.Is(err, errPermanent) {
			p.Status, p.NextAttemptAt = DeliveryPending, next
		} else {
			p.Status = DeliveryFailed
		}
		s.Log.WarnContext(ctx, "expiry reminder delivery failed", "channel", d.Channel, "attempt", d.Attempts, "err", err)
	}
	if err := s.DB.FinishReminderDelivery(ctx, p); err != nil {
		s.Log.ErrorContext(ctx, "record reminder delivery", "err", err)
	}
}

// errPermanent marks failures that retrying cannot fix.
var errPermanent = errors.New("permanent")

func (s *Scheduler) send(ctx context.Context, d gen.CertificateReminderDelivery) error {
	var ev ReminderEvent
	if err := json.Unmarshal(d.Payload, &ev); err != nil {
		return fmt.Errorf("%w: %v", errPermanent, err)
	}
	i := slices.IndexFunc(s.Channels, func(c Channel) bool { return c.Name() == d.Channel })
	if i < 0 {
		return fmt.Errorf("%w: unknown channel %s", errPermanent, d.Channel)
	}
	org, err := s.DB.GetOrgByID(ctx, d.OrgID)
	if err != nil {
		return err
	}
	return s.Channels[i].Deliver(ctx, org, d.Target, ev)
}

// deliveriesOf sums the delivery counts of one reminder point by channel,
// in the order console, webhook, email.
func deliveriesOf(rows []gen.CountReminderDeliveriesRow, days int) []ReminderDelivery {
	out := []ReminderDelivery{}
	for _, ch := range []string{ChannelConsole, ChannelWebhook, ChannelEmail} {
		d := ReminderDelivery{Channel: ch}
		found := false
		for _, r := range rows {
			if int(r.Days) != days || r.Channel != ch {
				continue
			}
			found = true
			switch r.Status {
			case DeliverySent:
				d.Sent += int(r.N)
			case DeliveryFailed:
				d.Failed += int(r.N)
			default:
				d.Pending += int(r.N)
			}
		}
		if found {
			out = append(out, d)
		}
	}
	return out
}

// ConsoleChannel shows reminders in the Web console, which lists expiring
// certificates on its own; the delivery only records that it happened.
type ConsoleChannel struct{}

func (ConsoleChannel) Name() string { return ChannelConsole }

func (ConsoleChannel) Targets(context.Context, *gen.Queries, gen.Org, CertRef) ([]string, error) {
	return []string{ChannelConsole}, nil
}

func (ConsoleChannel) Deliver(context.Context, gen.Org, string, ReminderEvent) error { return nil }

// WebhookChannel posts reminders to the organization's webhooks. Targets are
// webhook ids; the address and secret are read when sending, so edits apply
// to pending retries and removed webhooks are not called.
type WebhookChannel struct {
	Keys   *seal.Keyring
	Client notify.WebhookClient
}

func (*WebhookChannel) Name() string { return ChannelWebhook }

func (*WebhookChannel) Targets(_ context.Context, _ *gen.Queries, org gen.Org, _ CertRef) ([]string, error) {
	hooks := identity.ParseOrgSettings(org.Settings).ExpiryWebhooks
	out := make([]string, 0, len(hooks))
	for _, h := range hooks {
		out = append(out, h.ID)
	}
	return out, nil
}

func (c *WebhookChannel) Deliver(ctx context.Context, org gen.Org, target string, ev ReminderEvent) error {
	hooks := identity.ParseOrgSettings(org.Settings).ExpiryWebhooks
	i := slices.IndexFunc(hooks, func(h identity.StoredWebhook) bool { return h.ID == target })
	if i < 0 {
		return fmt.Errorf("%w: the webhook was removed", errPermanent)
	}
	secret, err := identity.OpenWebhookSecret(c.Keys, org, hooks[i])
	if err != nil {
		return fmt.Errorf("%w: %v", errPermanent, err)
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("%w: %v", errPermanent, err)
	}
	return c.Client.Post(ctx, notify.Webhook{URL: hooks[i].URL, Secret: secret}, ev.Event, DeliveryID(ev), body)
}

// DeliveryID names one reminder for receivers that drop repeats: the same
// on every retry, different for each certificate version and reminder point.
func DeliveryID(ev ReminderEvent) string {
	return fmt.Sprintf("%s:v%d:%d", ev.Certificate.ID, ev.Certificate.Version, ev.ReminderDays)
}

// EmailChannel mails reminders to the members who may change certificates,
// through the instance's SMTP server. Without one, reminders skip email.
type EmailChannel struct {
	DB   *db.DB
	Keys *seal.Keyring
}

func (*EmailChannel) Name() string { return ChannelEmail }

func (c *EmailChannel) Targets(ctx context.Context, q *gen.Queries, org gen.Org, cert CertRef) ([]string, error) {
	cfg, err := notify.LoadMail(ctx, q, c.Keys)
	if err != nil || cfg == nil {
		return nil, err
	}
	return Managers(ctx, q, org.ID, cert)
}

// Managers returns the email addresses of active members who may manage the
// certificate: edit on 证书托管, or manage granted by a path policy.
func Managers(ctx context.Context, q *gen.Queries, orgID uuid.UUID, cert CertRef) ([]string, error) {
	members, err := q.ListOrgMembers(ctx, orgID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range members {
		if m.DisabledAt != nil || m.MemberDisabledAt != nil || m.Email == nil || *m.Email == "" {
			continue
		}
		groups, err := q.ListUserGroupIDs(ctx, gen.ListUserGroupIDsParams{UserID: m.ID, OrgID: orgID})
		if err != nil {
			return nil, err
		}
		bindings, err := q.ListRoleBindingsForSubjects(ctx, gen.ListRoleBindingsForSubjectsParams{OrgID: orgID, UserID: m.ID, GroupIds: groups})
		if err != nil {
			return nil, err
		}
		st := policy.NewSettings()
		for _, b := range bindings {
			if b.BuiltinRole != nil {
				st.AddBuiltin(*b.BuiltinRole)
			} else {
				st.AddCustom(b.Permissions)
			}
		}
		manages := st.Can(itemHosted, policy.Edit)
		if !manages {
			rows, err := q.ListPathPoliciesForSubjects(ctx, gen.ListPathPoliciesForSubjectsParams{
				OrgID: orgID, UserID: m.ID, GroupIds: groups, MachineID: uuid.Nil(),
			})
			if err != nil {
				return nil, err
			}
			manages = policy.PathsFromRows(rows).CanNamed(policy.KindCert, cert.ProjectID, cert.Name, policy.ActionManage)
		}
		if manages && !slices.Contains(out, *m.Email) {
			out = append(out, *m.Email)
		}
	}
	return out, nil
}

func (c *EmailChannel) Deliver(ctx context.Context, _ gen.Org, target string, ev ReminderEvent) error {
	cfg, err := notify.LoadMail(ctx, c.DB.Queries, c.Keys)
	if err != nil {
		return err
	}
	if cfg == nil {
		return fmt.Errorf("%w: email is not configured", errPermanent)
	}
	lang := i18n.English
	if tag, err := c.DB.GetLanguageByEmail(ctx, target); err == nil {
		lang, _ = i18n.Parse(tag)
	} else if !db.IsNotFound(err) {
		return err
	}
	subject, text := ReminderMail(lang, ev)
	return cfg.Send(ctx, notify.Mail{To: []string{target}, Subject: subject, Text: text})
}

// ReminderMail writes the subject and text of a reminder email in the
// language of its reader.
func ReminderMail(l i18n.Lang, ev ReminderEvent) (subject, text string) {
	name := ev.Certificate.Project + "/" + ev.Certificate.Name
	left := i18n.Count(ev.DaysLeft, "day", "days")
	at := ev.ExpiresAt.UTC()
	subject = i18n.In(l,
		fmt.Sprintf("Certificate %s expires in %s", name, left),
		fmt.Sprintf("证书 %s 将在 %d 天后到期", name, ev.DaysLeft))
	var b strings.Builder
	b.WriteString(i18n.In(l,
		fmt.Sprintf("Certificate %s in %s expires on %s UTC, in %s.\n", name, ev.Org.Name, at.Format("January 2, 2006 at 15:04"), left),
		fmt.Sprintf("%s 的证书 %s 将于 %s（UTC）到期，还剩 %d 天。\n", ev.Org.Name, name, at.Format("2006-01-02 15:04"), ev.DaysLeft)))
	if ev.Certificate.Subject != "" {
		fmt.Fprintf(&b, i18n.In(l, "\nSubject: %s\n", "\n主题：%s\n"), ev.Certificate.Subject)
	}
	if ev.URL != "" {
		fmt.Fprintf(&b, i18n.In(l, "\nView the certificate: %s\n", "\n查看证书：%s\n"), ev.URL)
	}
	return subject, b.String()
}
