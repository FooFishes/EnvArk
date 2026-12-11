package runenv

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/dotenv"
)

// TestMain doubles as the program envark run starts: with ENVARK_TEST_HELPER
// set it prints the requested variables and exits with the requested code.
func TestMain(m *testing.M) {
	if os.Getenv("ENVARK_TEST_HELPER") == "1" {
		for _, name := range strings.Split(os.Getenv("ENVARK_TEST_PRINT"), ",") {
			v, ok := os.LookupEnv(name)
			if !ok {
				v = "<unset>"
			}
			os.Stdout.WriteString(name + "=" + v + "\n")
		}
		code, _ := strconv.Atoi(os.Getenv("ENVARK_TEST_EXIT"))
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func str(s string) *string { return &s }

func TestFromValuesPrecedenceAndFiles(t *testing.T) {
	values := []api.Value{
		{Folder: "/payment", Key: "DB_URL", ValueType: "text", Value: str("deep")},
		{Folder: "/", Key: "DB_URL", ValueType: "text", Value: str("root")},
		{Folder: "/b", Key: "TOKEN", ValueType: "text", Value: str("b")},
		{Folder: "/a", Key: "TOKEN", ValueType: "text", Value: str("a")},
		{Folder: "/", Key: "TLS_CERT", ValueType: "file", File: []byte("PEM"), FileName: str("../../evil/tls.pem")},
		{Folder: "/", Key: "NO_NAME", ValueType: "file", File: []byte("x")},
		{Folder: "/", Key: "bad-name", ValueType: "text", Value: str("x")},
	}
	dir := t.TempDir()
	got := FromValues(values, dir)
	want := []dotenv.Var{
		{Name: "DB_URL", Value: "root"},
		{Name: "NO_NAME", Value: filepath.Join(dir, "NO_NAME", "NO_NAME")},
		{Name: "TLS_CERT", Value: filepath.Join(dir, "TLS_CERT", "tls.pem")},
		{Name: "TOKEN", Value: "a"},
	}
	if !slices.Equal(got.Vars, want) {
		t.Fatalf("vars\n got %q\nwant %q", got.Vars, want)
	}
	if len(got.Skipped) != 2 || got.Skipped[0] != (Skipped{Folder: "/b", Key: "TOKEN", ShadowedBy: "/a"}) ||
		got.Skipped[1] != (Skipped{Folder: "/payment", Key: "DB_URL", ShadowedBy: "/"}) {
		t.Fatalf("skipped %+v", got.Skipped)
	}
	if err := WriteFiles(dir, got.Files); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "TLS_CERT", "tls.pem"))
	if err != nil || string(data) != "PEM" {
		t.Fatalf("cert file %q, %v", data, err)
	}
}

func TestEnvironOverridesAndDrops(t *testing.T) {
	base := []string{"PATH=/bin", "DB_URL=old", "ENVARK_TOKEN=evm_secret", "=C:=C:\\x", "KEEP=1"}
	got := Environ(base, []dotenv.Var{{Name: "DB_URL", Value: "new"}}, "ENVARK_TOKEN")
	want := []string{"PATH=/bin", "=C:=C:\\x", "KEEP=1", "DB_URL=new"}
	if !slices.Equal(got, want) {
		t.Fatalf("Environ = %q", got)
	}
	if runtime.GOOS == "windows" {
		got := Environ([]string{"Path=C:\\", "db_url=old"}, []dotenv.Var{{Name: "DB_URL", Value: "new"}})
		if !slices.Equal(got, []string{"Path=C:\\", "DB_URL=new"}) {
			t.Fatalf("names ignore case on Windows: %q", got)
		}
	}
}

func TestRunInjectsVariablesAndReturnsExitCode(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	multi := "line1\nline2 $HOME \"q\" #"
	env := Environ(os.Environ(), []dotenv.Var{
		{Name: "ENVARK_TEST_HELPER", Value: "1"},
		{Name: "ENVARK_TEST_PRINT", Value: "API_KEY,MULTI,ENVARK_TOKEN"},
		{Name: "ENVARK_TEST_EXIT", Value: "7"},
		{Name: "API_KEY", Value: "sk-123"},
		{Name: "MULTI", Value: multi},
	}, "ENVARK_TOKEN")
	var out bytes.Buffer
	code, err := Run(Command{Path: self, Env: env, Stdout: &out, Stdin: strings.NewReader("")})
	if err != nil {
		t.Fatal(err)
	}
	if code != 7 {
		t.Fatalf("exit code %d", code)
	}
	want := "API_KEY=sk-123\nMULTI=" + multi + "\nENVARK_TOKEN=<unset>\n"
	if out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
}

func TestRunMissingProgram(t *testing.T) {
	code, err := Run(Command{Path: "envark-no-such-program"})
	if err == nil || code != 127 {
		t.Fatalf("Run = %d, %v", code, err)
	}
}

func TestPromptPlans(t *testing.T) {
	dir := t.TempDir()
	getenv := func(k string) string { return map[string]string{"ZDOTDIR": "/home/me/.config/zsh"}[k] }

	bash := PromptPlan(Shell{Kind: Bash, Path: "/bin/bash"}, "web/dev", dir, getenv)
	if !slices.Equal(bash.Args, []string{"--rcfile", filepath.Join(dir, "bashrc"), "-i"}) ||
		!strings.Contains(bash.Files["bashrc"], `PS1='(web/dev) '"${PS1-}"`) {
		t.Fatalf("bash %+v", bash)
	}

	zsh := PromptPlan(Shell{Kind: Zsh, Path: "zsh"}, "web/dev", dir, getenv)
	if !slices.Contains(zsh.Env, "ZDOTDIR="+dir) || !slices.Contains(zsh.Env, "ENVARK_ZDOTDIR=/home/me/.config/zsh") ||
		!strings.Contains(zsh.Files[".zshrc"], `PROMPT='(web/dev) '"$PROMPT"`) || zsh.Files[".zshenv"] == "" {
		t.Fatalf("zsh %+v", zsh)
	}

	fish := PromptPlan(Shell{Kind: Fish, Path: "fish"}, "web/dev", dir, getenv)
	if len(fish.Args) != 3 || !strings.Contains(fish.Args[2], "echo -n '(web/dev) '") {
		t.Fatalf("fish %+v", fish)
	}

	ps := PromptPlan(Shell{Kind: Pwsh, Path: "pwsh"}, "web/dev", dir, getenv)
	if len(ps.Args) != 4 || ps.Args[2] != "-EncodedCommand" {
		t.Fatalf("pwsh %+v", ps)
	}
	raw, err := base64.StdEncoding.DecodeString(ps.Args[3])
	if err != nil {
		t.Fatal(err)
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	if script := string(utf16.Decode(u)); !strings.Contains(script, "function global:prompt { '(web/dev) ' + (& $global:__envarkPrompt) }") {
		t.Fatalf("pwsh script %q", script)
	}

	sh := PromptPlan(Shell{Kind: Sh, Path: "/bin/sh"}, "web/dev", dir, getenv)
	if !slices.Contains(sh.Env, "PS1=(web/dev) $ ") {
		t.Fatalf("sh %+v", sh)
	}
}

func TestParseShell(t *testing.T) {
	for in, kind := range map[string]string{"/usr/bin/zsh": Zsh, "C:\\Program Files\\PowerShell\\7\\pwsh.exe": Pwsh, "dash": Sh, "fish": Fish} {
		sh, err := ParseShell(in)
		if err != nil || sh.Kind != kind {
			t.Errorf("ParseShell(%q) = %+v, %v", in, sh, err)
		}
	}
	if _, err := ParseShell("cmd.exe"); err == nil {
		t.Error("cmd.exe accepted")
	}
}
