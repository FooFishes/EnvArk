package identity

import (
	"regexp"
	"testing"
	"uuid"
)

func TestEmailCode(t *testing.T) {
	for range 100 {
		if c := newEmailCode(); !regexp.MustCompile(`^[0-9]{6}$`).MatchString(c) {
			t.Fatalf("code = %q, want six digits", c)
		}
	}
	// A code is good for its user and email only.
	alice, bob := uuid.NewV7(), uuid.NewV7()
	h := string(hashEmailCode(alice, "a@example.com", "123456"))
	if h == string(hashEmailCode(bob, "a@example.com", "123456")) || h == string(hashEmailCode(alice, "b@example.com", "123456")) {
		t.Fatal("the hash does not depend on the user and the email")
	}
}
