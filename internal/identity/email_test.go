package identity

import (
	"errors"
	"net/http"
	"testing"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

func TestCheckOwnEmail(t *testing.T) {
	hash := "hash"
	idp := uuid.NewV7()
	local := gen.User{ID: uuid.NewV7(), Username: "bob", PasswordHash: &hash}
	viaIdP := gen.User{ID: uuid.NewV7(), Username: "carol", IdpID: &idp}

	for _, email := range []string{"bob@example.com", ""} {
		if err := checkOwnEmail(local, email); err != nil {
			t.Errorf("local account to %q: %v", email, err)
		}
	}
	cases := []struct {
		name   string
		user   gen.User
		email  string
		status int
		code   string
	}{
		{"not an email", local, "bob at example.com", http.StatusUnprocessableEntity, apierr.CodeValidation},
		{"user of a provider", viaIdP, "carol@example.com", http.StatusConflict, CodeEmailFromIdP},
		{"user of a provider removing it", viaIdP, "", http.StatusConflict, CodeEmailFromIdP},
	}
	for _, c := range cases {
		var p *apierr.Problem
		if !errors.As(checkOwnEmail(c.user, c.email), &p) || p.Status != c.status || p.Code != c.code {
			t.Errorf("%s: got %+v, want %d %s", c.name, p, c.status, c.code)
		}
	}
}
