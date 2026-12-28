package instance

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/seal"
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
	for l, title := range map[i18n.Lang]string{i18n.English: "EnvArk recovery kit", i18n.Chinese: "EnvArk 急救恢复卡"} {
		text := RecoveryKitText(l, "ab12-cd34", k, at)
		for _, want := range []string{title, "ab12-cd34", FormatRecoveryCode(k), "2026-12-11T08:30:00Z"} {
			if !strings.Contains(text, want) {
				t.Errorf("recovery kit lacks %q:\n%s", want, text)
			}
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
	label := strings.Repeat("d", 63)
	good := []string{
		"alice@example.com", "Bob.Smith+ops@例子.中国", "o'neil_1@a-b.co", "a@b.c", "x@sub.corp.local",
		strings.Repeat("a", 64) + "@" + label + ".com",
	}
	bad := []string{
		"", "alice", "alice@", "@example.com", "alice @example.com", "alice@example.com\n", " alice@example.com",
		"a@b.comc@d.com", "a@localhost", "a@.com", "a@b..com", "a@b.com.", "a@-b.com", "a@b-.com", "a@b_c.com",
		".a@b.com", "a.@b.com", "a..b@c.com", "a,b@c.com", "<a@b.com>", "Alice <a@b.com>", `"a b"@c.com`,
		"a@10.0.0.1", "a@[10.0.0.1]",
		strings.Repeat("a", 65) + "@b.com", "a@" + label + "d.com", "a@" + strings.Repeat(label+".", 4) + "com",
	}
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

func parseShares(t *testing.T, ss ...string) []seal.Share {
	t.Helper()
	out := make([]seal.Share, 0, len(ss))
	for _, s := range ss {
		p, err := seal.ParseShare(s)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// Shares are dropped ten minutes after the first one, however recently the
// others came.
func TestUnsealSharesExpireFromTheFirst(t *testing.T) {
	root := crypto.NewKey()
	set, _ := seal.Split(root, 5, 3)
	sh := parseShares(t, set...)
	var u unsealProgress
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got, err := u.add(sh[0], t0); err != nil || got != nil {
		t.Fatalf("first: %v", err)
	}
	if got, err := u.add(sh[1], t0.Add(9*time.Minute)); err != nil || got != nil {
		t.Fatalf("second: %v", err)
	}
	if n := len(u.taken(t0.Add(shareTTL + time.Second))); n != 0 {
		t.Fatalf("%d shares kept past ten minutes after the first", n)
	}
	// A fresh start counts from its own first share.
	if _, err := u.add(sh[2], t0.Add(11*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := u.add(sh[2], t0.Add(12*time.Minute)); err == nil {
		t.Fatal("duplicate share taken")
	}
	if _, err := u.add(sh[3], t0.Add(12*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err := u.add(sh[4], t0.Add(13*time.Minute))
	if err != nil || len(got) != 3 {
		t.Fatalf("complete set: %d %v", len(got), err)
	}
	if k, err := seal.Combine(got); err != nil || k != root {
		t.Fatalf("combine: %v", err)
	}
}

// Shares handed out with another threshold, before a custody switch, still
// make up a set of their own; a share of another set is refused and the
// shares entered stay.
func TestUnsealSharesOfEarlierSet(t *testing.T) {
	root := crypto.NewKey()
	early, _ := seal.Split(root, 3, 2)
	later, _ := seal.Split(root, 5, 4)
	var u unsealProgress
	now := time.Now()
	if _, err := u.add(parseShares(t, early[0])[0], now); err != nil {
		t.Fatal(err)
	}
	if _, err := u.add(parseShares(t, later[0])[0], now); !errors.Is(err, seal.ErrShareSetMismatch) {
		t.Fatalf("mixed sets: %v", err)
	}
	got, err := u.add(parseShares(t, early[2])[0], now)
	if err != nil || len(got) != 2 {
		t.Fatalf("earlier set with its own threshold: %d %v", len(got), err)
	}
	if k, err := seal.Combine(got); err != nil || k != root {
		t.Fatalf("combine: %v", err)
	}
}
