package notify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNextAttempt(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	want := []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}
	for i, d := range want {
		at, ok := NextAttempt(i+1, now)
		if !ok || !at.Equal(now.Add(d)) {
			t.Fatalf("after %d failures: %v %v", i+1, at, ok)
		}
	}
	if _, ok := NextAttempt(len(want)+1, now); ok {
		t.Fatal("retried past the last delay")
	}
	if MaxAttempts != 5 {
		t.Fatalf("max attempts %d", MaxAttempts)
	}
}

func TestWebhookSignsBody(t *testing.T) {
	var got struct {
		body                   []byte
		sig, event, delivery   string
		contentType, userAgent string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.body, _ = io.ReadAll(r.Body)
		got.sig = r.Header.Get(HeaderSignature)
		got.event = r.Header.Get(HeaderEvent)
		got.delivery = r.Header.Get(HeaderDelivery)
		got.contentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	body := []byte(`{"event":"certificate.expiring"}`)
	c := &WebhookClient{}
	if err := c.Post(context.Background(), Webhook{URL: srv.URL, Secret: "s3cret"}, "certificate.expiring", "d-1", body); err != nil {
		t.Fatal(err)
	}
	if string(got.body) != string(body) || got.event != "certificate.expiring" || got.delivery != "d-1" || got.contentType != "application/json" {
		t.Fatalf("request %+v", got)
	}
	if !Verify("s3cret", body, got.sig) || Verify("other", body, got.sig) {
		t.Fatalf("signature %q", got.sig)
	}

	// Without a secret the request is unsigned.
	if err := c.Post(context.Background(), Webhook{URL: srv.URL}, "test", "", body); err != nil {
		t.Fatal(err)
	}
	if got.sig != "" {
		t.Fatal("unsigned request carries a signature")
	}
}

func TestWebhookFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bot is down", http.StatusBadGateway)
	}))
	defer srv.Close()
	err := (&WebhookClient{}).Post(context.Background(), Webhook{URL: srv.URL}, "test", "", []byte(`{}`))
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusBadGateway || se.Body != "bot is down" {
		t.Fatalf("got %v", err)
	}
	for _, u := range []string{"ftp://example.com/hook", "/relative", "https://user:pw@example.com/", "http://"} {
		if ValidateURL(u) == nil {
			t.Errorf("%q accepted", u)
		}
	}
	for _, u := range []string{"http://10.0.0.5:8080/bot", "https://hooks.example.com/x?token=1", "http://localhost/hook"} {
		if err := ValidateURL(u); err != nil {
			t.Errorf("%q: %v", u, err)
		}
	}
}

func TestMailConfigValidate(t *testing.T) {
	ok := MailConfig{Host: "smtp.example.com", Port: 587, Security: SecurityStartTLS, From: "EnvArk <envark@example.com>"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []MailConfig{
		{Port: 587, Security: SecurityStartTLS, From: "a@b.c"},
		{Host: "h", Port: 0, Security: SecurityStartTLS, From: "a@b.c"},
		{Host: "h", Port: 25, Security: "ssl", From: "a@b.c"},
		{Host: "h", Port: 25, Security: SecurityNone, From: "nobody"},
	}
	for i, c := range bad {
		if c.Validate() == nil {
			t.Errorf("config %d accepted", i)
		}
	}
	if DefaultPort(SecurityTLS) != 465 || DefaultPort(SecurityStartTLS) != 587 || DefaultPort(SecurityNone) != 25 {
		t.Fatal("default ports")
	}
}
