package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/notify"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Webhooks that receive certificate expiry reminders belong to the
// organization settings item certificates.expiry_reminders. Their signing
// secrets are sealed with the organization key.

// MaxExpiryWebhooks caps the webhooks of an organization.
const MaxExpiryWebhooks = 10

// CodeWebhookFailed is returned when a test delivery fails.
const CodeWebhookFailed = "webhook_failed"

// StoredWebhook is a receiver of certificate expiry reminders.
type StoredWebhook struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Secret []byte `json:"secret,omitempty"`
}

func webhookAAD(id string) []byte { return []byte("envark/webhook-secret/v1:" + id) }

// OpenWebhookSecret returns the signing secret of a webhook; empty when it has none.
func OpenWebhookSecret(keys *seal.Keyring, org gen.Org, h StoredWebhook) (string, error) {
	if len(h.Secret) == 0 {
		return "", nil
	}
	k, err := keys.UnwrapOrgKey(org.ID, org.MasterKey)
	if err != nil {
		return "", err
	}
	b, err := crypto.Open(k, h.Secret, webhookAAD(h.ID))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// WebhookView is a webhook without its secret.
type WebhookView struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	HasSecret bool   `json:"has_secret"`
}

// WebhookListSetting lists the webhooks.
type WebhookListSetting struct {
	Value    []WebhookView `json:"value"`
	Editable bool          `json:"editable"`
}

func webhookSetting(st OrgSettings, editable bool) *WebhookListSetting {
	out := &WebhookListSetting{Value: make([]WebhookView, 0, len(st.ExpiryWebhooks)), Editable: editable}
	for _, h := range st.ExpiryWebhooks {
		out.Value = append(out.Value, WebhookView{ID: h.ID, URL: h.URL, HasSecret: len(h.Secret) > 0})
	}
	return out
}

// WebhookInput sets one webhook.
type WebhookInput struct {
	ID     string  `json:"id,omitempty" doc:"Absent for a new webhook"`
	URL    string  `json:"url" minLength:"1" maxLength:"2048"`
	Secret *string `json:"secret,omitempty" maxLength:"256" doc:"Absent keeps the stored secret; empty removes it"`
}

// applyWebhooks replaces the webhooks with the input, keeping stored secrets where asked.
func (s *Service) applyWebhooks(org gen.Org, old []StoredWebhook, in []WebhookInput) ([]StoredWebhook, error) {
	if len(in) > MaxExpiryWebhooks {
		return nil, apierr.Invalid(apierr.Field("body.expiry_webhooks", "too_many", "at most 10 webhooks"))
	}
	var fields []apierr.FieldError
	out := make([]StoredWebhook, 0, len(in))
	var key *crypto.Key
	for i, w := range in {
		loc := "body.expiry_webhooks[" + strconv.Itoa(i) + "]"
		u := strings.TrimSpace(w.URL)
		if err := notify.ValidateURL(u); err != nil {
			fields = append(fields, apierr.Field(loc+".url", "invalid_url", err.Error()))
			continue
		}
		h := StoredWebhook{ID: w.ID, URL: u}
		var prev *StoredWebhook
		for j := range old {
			if old[j].ID == w.ID && w.ID != "" {
				prev = &old[j]
			}
		}
		if prev == nil {
			h.ID = uuid.NewV7().String()
		}
		switch {
		case w.Secret == nil && prev != nil:
			h.Secret = prev.Secret
		case w.Secret != nil && *w.Secret != "":
			if key == nil {
				k, err := s.Keys.UnwrapOrgKey(org.ID, org.MasterKey)
				if err != nil {
					return nil, apierr.Internal(err)
				}
				key = &k
			}
			h.Secret = crypto.Seal(*key, []byte(*w.Secret), webhookAAD(h.ID))
		}
		out = append(out, h)
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	return out, nil
}

func registerWebhookTest(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "testExpiryWebhook", Method: http.MethodPost, Path: "/orgs/{org}/settings/expiry-webhooks/test",
		Summary: "Send a test event to a webhook", Tags: []string{"orgs"}, Security: httpapi.SessionAuth,
		DefaultStatus: http.StatusNoContent,
	}, s.testWebhook)
}

// TestWebhookInput sends a test event, to a saved webhook or to one being edited.
type TestWebhookInput struct {
	OrgPath
	Body struct {
		URL    string  `json:"url" minLength:"1" maxLength:"2048"`
		ID     string  `json:"id,omitempty" doc:"A saved webhook whose secret to use when secret is absent"`
		Secret *string `json:"secret,omitempty" maxLength:"256"`
	}
}

// WebhookTestEvent is the body of a test delivery.
type WebhookTestEvent struct {
	Event  string    `json:"event"`
	Org    EventOrg  `json:"org"`
	SentAt time.Time `json:"sent_at"`
}

// EventOrg names the organization of an event.
type EventOrg struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func (s *Service) testWebhook(ctx context.Context, in *TestWebhookInput) (*struct{}, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if err := acc.Require("certificates.expiry_reminders", policy.Edit); err != nil {
		return nil, err
	}
	u := strings.TrimSpace(in.Body.URL)
	if err := notify.ValidateURL(u); err != nil {
		return nil, apierr.Invalid(apierr.Field("body.url", "invalid_url", err.Error()))
	}
	hook := notify.Webhook{URL: u}
	if in.Body.Secret != nil {
		hook.Secret = *in.Body.Secret
	} else if in.Body.ID != "" {
		for _, h := range ParseOrgSettings(acc.Org.Settings).ExpiryWebhooks {
			if h.ID == in.Body.ID {
				if hook.Secret, err = OpenWebhookSecret(s.Keys, acc.Org, h); err != nil {
					return nil, apierr.Internal(err)
				}
			}
		}
	}
	body, err := json.Marshal(WebhookTestEvent{Event: "test", Org: EventOrg{Slug: acc.Org.Slug, Name: acc.Org.Name}, SentAt: time.Now().UTC()})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := (&notify.WebhookClient{}).Post(ctx, hook, "test", uuid.NewV7().String(), body); err != nil {
		return nil, apierr.Invalid(apierr.Field("body.url", CodeWebhookFailed, err.Error()))
	}
	return nil, nil
}
