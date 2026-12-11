package identity

import (
	"errors"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/seal"
)

func TestApplyWebhooks(t *testing.T) {
	keys := seal.NewKeyring(crypto.NewKey())
	id := uuid.NewV7()
	wrapped, err := keys.WrapOrgKey(id, crypto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	org := gen.Org{ID: id, MasterKey: wrapped}
	s := &Service{Keys: keys}
	str := func(v string) *string { return &v }

	hooks, err := s.applyWebhooks(org, nil, []WebhookInput{
		{URL: " http://10.0.0.8:8080/bot ", Secret: str("s1")},
		{URL: "https://hooks.example.com/x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hooks) != 2 || hooks[0].URL != "http://10.0.0.8:8080/bot" || hooks[0].ID == "" || len(hooks[1].Secret) != 0 {
		t.Fatalf("hooks %+v", hooks)
	}
	if got, err := OpenWebhookSecret(keys, org, hooks[0]); err != nil || got != "s1" {
		t.Fatalf("secret %q %v", got, err)
	}

	// An absent secret keeps the stored one; an empty one removes it; unknown ids are new webhooks.
	next, err := s.applyWebhooks(org, hooks, []WebhookInput{
		{ID: hooks[0].ID, URL: "http://10.0.0.8:8080/bot2"},
		{ID: hooks[1].ID, URL: hooks[1].URL, Secret: str("")},
		{ID: "forged", URL: "https://other.example.com/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if next[0].ID != hooks[0].ID || next[0].URL != "http://10.0.0.8:8080/bot2" {
		t.Fatalf("hooks %+v", next)
	}
	if got, _ := OpenWebhookSecret(keys, org, next[0]); got != "s1" {
		t.Fatalf("kept secret %q", got)
	}
	if len(next[1].Secret) != 0 || next[2].ID == "forged" {
		t.Fatalf("hooks %+v", next)
	}

	_, err = s.applyWebhooks(org, nil, []WebhookInput{{URL: "ftp://example.com"}})
	var pe *apierr.Problem
	if !errors.As(err, &pe) {
		t.Fatalf("got %v", err)
	}
}
