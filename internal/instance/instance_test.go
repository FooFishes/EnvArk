package instance

import (
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

func TestRecoveryCodeRoundTrip(t *testing.T) {
	k := crypto.NewKey()
	code := FormatRecoveryCode(k)
	for _, g := range strings.Split(code, "-") {
		if len(g) == 0 || len(g) > 4 {
			t.Fatalf("group %q in %q is not 1–4 characters", g, code)
		}
	}
	for _, in := range []string{code, strings.ToLower(code), " " + strings.ReplaceAll(code, "-", " ") + " ", strings.ReplaceAll(code, "-", "")} {
		got, err := ParseRecoveryCode(in)
		if err != nil {
			t.Fatalf("ParseRecoveryCode(%q): %v", in, err)
		}
		if !got.Equal(k) {
			t.Fatalf("ParseRecoveryCode(%q) returned a different key", in)
		}
	}
}

func TestParseRecoveryCodeRejects(t *testing.T) {
	for _, in := range []string{"", "ABCD", "!!!!-!!!!", strings.Repeat("A", 20)} {
		if _, err := ParseRecoveryCode(in); err == nil {
			t.Errorf("ParseRecoveryCode(%q) succeeded", in)
		}
	}
}

func TestRecoveryKitText(t *testing.T) {
	k := crypto.NewKey()
	at := time.Date(2026, 12, 11, 8, 30, 0, 0, time.UTC)
	text := RecoveryKitText("ab12-cd34", k, at)
	for _, want := range []string{"ab12-cd34", FormatRecoveryCode(k), "2026-12-11T08:30:00Z"} {
		if !strings.Contains(text, want) {
			t.Errorf("recovery kit lacks %q:\n%s", want, text)
		}
	}
}

func TestValidUsername(t *testing.T) {
	good := []string{"alice", "Bob.Smith", "ops_bot-2", strings.Repeat("a", 64)}
	bad := []string{"", "with space", "中文", "a/b", "a@b", strings.Repeat("a", 65)}
	for _, s := range good {
		if !ValidUsername(s) {
			t.Errorf("ValidUsername(%q) = false", s)
		}
	}
	for _, s := range bad {
		if ValidUsername(s) {
			t.Errorf("ValidUsername(%q) = true", s)
		}
	}
}

func TestValidEmail(t *testing.T) {
	good := []string{"alice@example.com", "Bob.Smith+ops@例子.中国", "a@b", strings.Repeat("a", 252) + "@b"}
	bad := []string{"", "alice", "alice @example.com", "alice@example.com\n", "a\t@b", strings.Repeat("a", 253) + "@b"}
	for _, s := range good {
		if !ValidEmail(s) {
			t.Errorf("ValidEmail(%q) = false", s)
		}
	}
	for _, s := range bad {
		if ValidEmail(s) {
			t.Errorf("ValidEmail(%q) = true", s)
		}
	}
}

func TestNewOrgSlug(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		s := NewOrgSlug()
		if len(s) != 8 {
			t.Fatalf("slug %q is not 8 characters", s)
		}
		if strings.ContainsAny(s, "01lo") {
			t.Fatalf("slug %q contains an ambiguous character", s)
		}
		seen[s] = true
	}
	if len(seen) < 199 {
		t.Fatalf("only %d distinct slugs in 200", len(seen))
	}
}
