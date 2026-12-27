package runenv

import (
	"encoding/base64"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Shells envark activate can start.
const (
	Bash       = "bash"
	Zsh        = "zsh"
	Fish       = "fish"
	Sh         = "sh"
	Pwsh       = "pwsh"
	PowerShell = "powershell"
)

// EnvActive names the active project and environment inside a sub-shell, so
// prompts and scripts can show it and envark refuses to nest.
const EnvActive = "ENVARK_ACTIVE"

// Shell is a shell program and its kind.
type Shell struct {
	Kind string
	Path string
}

// ParseShell reads a --shell value: a kind, or a path whose name is one.
func ParseShell(s string) (Shell, error) {
	// A Windows path is cut at its backslashes on every system.
	name := s[strings.LastIndexAny(s, `/\`)+1:]
	base := strings.TrimSuffix(strings.ToLower(name), ".exe")
	switch base {
	case Bash, Zsh, Fish, Sh, Pwsh, PowerShell:
		return Shell{Kind: base, Path: s}, nil
	case "dash", "ash", "ksh", "mksh":
		return Shell{Kind: Sh, Path: s}, nil
	}
	return Shell{}, i18n.Errorf("unsupported shell %q; use bash, zsh, fish, sh, pwsh or powershell", "不支持 %q，可选 bash、zsh、fish、sh、pwsh、powershell", s)
}

// DetectShell picks the user's shell: $SHELL on Linux and macOS, PowerShell
// on Windows.
func DetectShell(getenv func(string) string) Shell {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("pwsh"); err == nil {
			return Shell{Kind: Pwsh, Path: p}
		}
		return Shell{Kind: PowerShell, Path: "powershell"}
	}
	if s := getenv("SHELL"); s != "" {
		if sh, err := ParseShell(s); err == nil {
			return sh
		}
	}
	return Shell{Kind: Sh, Path: "/bin/sh"}
}

// Plan starts a sub-shell whose prompt begins with a label.
type Plan struct {
	Path string
	Args []string
	// Env is added to the shell's variables.
	Env []string
	// Files are written into the plan's directory before the shell starts.
	Files map[string]string
}

// PromptPlan builds the command line that starts sh with "(label) " in
// front of its usual prompt. dir is a private directory for start-up files.
// getenv reads the user's variables, e.g. ZDOTDIR.
func PromptPlan(sh Shell, label, dir string, getenv func(string) string) Plan {
	prefix := "(" + label + ") "
	switch sh.Kind {
	case Bash:
		rc := filepath.Join(dir, "bashrc")
		return Plan{
			Path: sh.Path,
			Args: []string{"--rcfile", rc, "-i"},
			Files: map[string]string{"bashrc": `[ -f "$HOME/.bashrc" ] && . "$HOME/.bashrc"
PS1=` + shQuote(prefix) + `"${PS1-}"
`},
		}
	case Zsh:
		// zsh reads its start-up files from $ZDOTDIR: point it at files that
		// read the user's own and then add the label.
		return Plan{
			Path: sh.Path,
			Args: []string{"-i"},
			Env:  []string{"ZDOTDIR=" + dir, "ENVARK_ZDOTDIR=" + getenv("ZDOTDIR")},
			Files: map[string]string{
				".zshenv": `ENVARK_TMP_ZDOTDIR="$ZDOTDIR"
ZDOTDIR="${ENVARK_ZDOTDIR:-$HOME}"
[ -f "$ZDOTDIR/.zshenv" ] && . "$ZDOTDIR/.zshenv"
ENVARK_ZDOTDIR="$ZDOTDIR"
ZDOTDIR="$ENVARK_TMP_ZDOTDIR"
`,
				".zshrc": `ZDOTDIR="$ENVARK_ZDOTDIR"
[ -f "$ZDOTDIR/.zshrc" ] && . "$ZDOTDIR/.zshrc"
PROMPT=` + shQuote(prefix) + `"$PROMPT"
unset ENVARK_ZDOTDIR ENVARK_TMP_ZDOTDIR
`,
			},
		}
	case Fish:
		init := "functions -c fish_prompt __envark_fish_prompt; function fish_prompt; echo -n " +
			shQuote(prefix) + "; __envark_fish_prompt; end"
		return Plan{Path: sh.Path, Args: []string{"-i", "--init-command", init}}
	case Pwsh, PowerShell:
		script := "$global:__envarkPrompt = $function:prompt\n" +
			"function global:prompt { " + psQuote(prefix) + " + (& $global:__envarkPrompt) }\n"
		return Plan{Path: sh.Path, Args: []string{"-NoLogo", "-NoExit", "-EncodedCommand", encodePS(script)}}
	default:
		return Plan{Path: sh.Path, Args: []string{"-i"}, Env: []string{"PS1=" + prefix + "$ "}}
	}
}

// shQuote quotes for POSIX shells and fish.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// psQuote quotes for PowerShell.
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// encodePS encodes a script for -EncodedCommand: base64 of UTF-16LE.
func encodePS(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i] = byte(c)
		b[2*i+1] = byte(c >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}
