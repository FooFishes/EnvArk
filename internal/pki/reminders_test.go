package pki

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/notify"
)

func reminderRow(notAfter time.Time) gen.ListReminderCandidatesRow {
	return gen.ListReminderCandidatesRow{
		CertificateID: uuid.NewV7(), OrgID: uuid.NewV7(), ProjectID: uuid.NewV7(), ProjectName: "web", Name: "api-example-com", Category: CategoryWeb,
		VersionID: uuid.NewV7(), Version: 3, NotAfter: &notAfter, Subject: "CN=api.example.com",
		OrgSlug: "k7m2xq9p", OrgName: "Acme",
	}
}

func TestReminderEvent(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	r := reminderRow(now.Add(6*day + time.Hour))
	s := &Scheduler{PublicURL: "https://envark.example.com/"}
	ev := s.event(r, 7, now)
	if ev.Event != EventExpiring || ev.DaysLeft != 7 || ev.ReminderDays != 7 || ev.Certificate.Version != 3 {
		t.Fatalf("event %+v", ev)
	}
	if ev.URL != "https://envark.example.com/o/k7m2xq9p/certs/web/api-example-com" {
		t.Fatalf("url %q", ev.URL)
	}
	raw, _ := json.Marshal(ev)
	for _, k := range []string{`"event":"certificate.expiring"`, `"org":{"slug":"k7m2xq9p","name":"Acme"}`, `"expires_at"`, `"days_left":7`, `"url"`} {
		if !strings.Contains(string(raw), k) {
			t.Errorf("payload lacks %s: %s", k, raw)
		}
	}
	// Without a public URL the link is left out.
	if ev := (&Scheduler{}).event(r, 7, now); ev.URL != "" {
		t.Fatalf("url %q", ev.URL)
	}
	subject, text := ReminderMail(i18n.Chinese, s.event(r, 7, now))
	if subject != "证书 web/api-example-com 将在 7 天后到期" || !strings.Contains(text, "https://envark.example.com/o/k7m2xq9p/certs/web/api-example-com") || !strings.Contains(text, "CN=api.example.com") {
		t.Fatalf("mail %q %q", subject, text)
	}
	subject, text = ReminderMail(i18n.English, s.event(r, 7, now))
	if subject != "Certificate web/api-example-com expires in 7 days" || !strings.Contains(text, "View the certificate: https://envark.example.com/") {
		t.Fatalf("mail in English %q %q", subject, text)
	}
}

func TestDeliveriesOf(t *testing.T) {
	rows := []gen.CountReminderDeliveriesRow{
		{Days: 7, Channel: ChannelEmail, Status: DeliverySent, N: 2},
		{Days: 7, Channel: ChannelEmail, Status: DeliveryFailed, N: 1},
		{Days: 7, Channel: ChannelConsole, Status: DeliverySent, N: 1},
		{Days: 7, Channel: ChannelWebhook, Status: DeliveryPending, N: 1},
		{Days: 14, Channel: ChannelConsole, Status: DeliverySent, N: 1},
	}
	got := deliveriesOf(rows, 7)
	want := []ReminderDelivery{
		{Channel: ChannelConsole, Sent: 1},
		{Channel: ChannelWebhook, Pending: 1},
		{Channel: ChannelEmail, Sent: 2, Failed: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %+v", got)
		}
	}
	if d := deliveriesOf(rows, 30); len(d) != 0 {
		t.Fatalf("unsent point has deliveries %+v", d)
	}
}

func TestWebhookChannel(t *testing.T) {
	var got struct {
		body          []byte
		sig, delivery string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.body, _ = io.ReadAll(r.Body)
		got.sig = r.Header.Get(notify.HeaderSignature)
		got.delivery = r.Header.Get(notify.HeaderDelivery)
	}))
	defer srv.Close()

	settings, _ := json.Marshal(identity.OrgSettings{ExpiryWebhooks: []identity.StoredWebhook{{ID: "h1", URL: srv.URL}}})
	org := gen.Org{ID: uuid.NewV7(), Slug: "k7m2xq9p", Settings: settings}
	ch := &WebhookChannel{}
	targets, err := ch.Targets(context.Background(), nil, org, CertRef{})
	if err != nil || len(targets) != 1 || targets[0] != "h1" {
		t.Fatalf("targets %v %v", targets, err)
	}
	now := time.Now()
	ev := (&Scheduler{}).event(reminderRow(now.Add(10*day)), 14, now)
	if err := ch.Deliver(context.Background(), org, "h1", ev); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got.body), `"days_left":10`) || got.sig != "" {
		t.Fatalf("body %s sig %q", got.body, got.sig)
	}
	// The delivery id stays the same on retries and changes with the version.
	if got.delivery != ev.Certificate.ID+":v3:14" {
		t.Fatalf("delivery %q", got.delivery)
	}
	next := ev
	next.Certificate.Version = 4
	if DeliveryID(next) == DeliveryID(ev) {
		t.Fatal("a new version repeats the delivery id")
	}
	// A webhook removed after the reminder was claimed is not retried.
	if err := ch.Deliver(context.Background(), org, "gone", ev); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("removed webhook: %v", err)
	}
}
