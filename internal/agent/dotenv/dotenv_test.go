package dotenv

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var cases = []struct {
	name, value, want string
}{
	{"plain", "postgres://db:5432/app", `'postgres://db:5432/app'`},
	{"empty", "", `''`},
	{"hash", "abc#not-a-comment", `'abc#not-a-comment'`},
	{"dollar", "pa$$word ${HOME} $USER", `'pa$$word ${HOME} $USER'`},
	{"double quotes", `say "hi"`, `'say "hi"'`},
	{"backslash", `C:\path\n`, `'C:\path\n'`},
	{"multi-line", "-----BEGIN KEY-----\nabc\n-----END KEY-----\n", "'-----BEGIN KEY-----\nabc\n-----END KEY-----\n'"},
	{"single quote", "it's", `"it's"`},
	{"single quote and specials", "it's $HOME \"x\" \\ `id` #c", "\"it's \\$HOME \\\"x\\\" \\\\ \\`id\\` #c\""},
	{"single quote multi-line", "a'b\nc\r\n", `"a'b\nc\r\n"`},
	{"unicode", "密钥 ✓", `'密钥 ✓'`},
}

func TestQuote(t *testing.T) {
	for _, c := range cases {
		if got := Quote(c.value); got != c.want {
			t.Errorf("%s: Quote(%q) = %s, want %s", c.name, c.value, got, c.want)
		}
	}
}

func TestRenderRoundTrip(t *testing.T) {
	var vars []Var
	for i, c := range cases {
		vars = append(vars, Var{Name: "V" + string(rune('A'+i)), Value: c.value})
	}
	data := Render(vars)
	if !bytes.HasPrefix(data, []byte(Header)) {
		t.Fatalf("missing header:\n%s", data)
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, vars) {
		t.Fatalf("round trip:\n got %q\nwant %q", got, vars)
	}
}

func TestParseRejectsBrokenFiles(t *testing.T) {
	for _, in := range []string{"A=unquoted\n", "A='open\n", "A=\"open\n", "A='x' trailing\n", "=''\n"} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q) succeeded", in)
		}
	}
}

// TestShellReadsItBack sources the file in a POSIX shell: values without a
// line break in double quotes must come back byte for byte.
func TestShellReadsItBack(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh in PATH")
	}
	var vars []Var
	for i, c := range cases {
		if strings.ContainsRune(c.value, '\'') && strings.ContainsAny(c.value, "\r\n") {
			continue // \n in double quotes is a dotenv escape, not a shell one
		}
		vars = append(vars, Var{Name: "ENVARK_T" + string(rune('A'+i)), Value: c.value})
	}
	file := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(file, Render(vars), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range vars {
		out, err := exec.Command(sh, "-c", `. "$1"; printf %s "$`+v.Name+`"`, "sh", filepath.ToSlash(file)).Output()
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		if string(out) != v.Value {
			t.Errorf("%s: shell read %q, want %q", v.Name, out, v.Value)
		}
	}
}
