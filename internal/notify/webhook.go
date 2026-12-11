package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Webhook headers.
const (
	HeaderEvent     = "X-EnvArk-Event"
	HeaderDelivery  = "X-EnvArk-Delivery"
	HeaderSignature = "X-EnvArk-Signature"
)

// WebhookTimeout bounds one webhook request.
const WebhookTimeout = 10 * time.Second

// Webhook is a receiver of JSON events. Private and internal addresses are
// allowed: chat bots on the local network are common receivers.
type Webhook struct {
	URL string
	// Secret signs the body; empty sends unsigned requests.
	Secret string
}

// ValidateURL checks that u is an absolute http or https URL.
func ValidateURL(u string) error {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return err
	}
	if p.Scheme != "http" && p.Scheme != "https" {
		return errors.New("scheme must be http or https")
	}
	if p.Host == "" {
		return errors.New("host is missing")
	}
	if p.User != nil {
		return errors.New("credentials in the URL are not allowed")
	}
	return nil
}

// Sign returns the signature header value of body: "sha256=" followed by the
// hexadecimal HMAC-SHA256 of the body under the secret.
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Verify reports whether a signature header matches the body; for receivers and tests.
func Verify(secret string, body []byte, signature string) bool {
	return hmac.Equal([]byte(Sign(secret, body)), []byte(signature))
}

// StatusError is a webhook answer outside 2xx.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("webhook answered %d", e.Status)
	}
	return fmt.Sprintf("webhook answered %d: %s", e.Status, e.Body)
}

// WebhookClient posts events.
type WebhookClient struct {
	// HTTP is the client to use; nil uses one with WebhookTimeout.
	HTTP      *http.Client
	UserAgent string
}

// Post sends body as JSON. event and delivery fill the X-EnvArk-Event and
// X-EnvArk-Delivery headers; receivers use the delivery id to drop repeats.
func (c *WebhookClient) Post(ctx context.Context, h Webhook, event, delivery string, body []byte) error {
	if err := ValidateURL(h.URL); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, WebhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(h.URL), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	ua := c.UserAgent
	if ua == "" {
		ua = "EnvArk-Webhook"
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set(HeaderEvent, event)
	if delivery != "" {
		req.Header.Set(HeaderDelivery, delivery)
	}
	if h.Secret != "" {
		req.Header.Set(HeaderSignature, Sign(h.Secret, body))
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: WebhookTimeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &StatusError{Status: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
	}
	return nil
}
