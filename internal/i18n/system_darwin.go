package i18n

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// systemLanguages are the preferred languages of the macOS user, best
// first. Terminals set LANG, so this runs only where nothing did, as for an
// agent launchd starts.
func systemLanguages() []string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return nil
	}
	// A property list array: ( "zh-Hans-CN", "en-CN" ).
	return strings.FieldsFunc(string(out), func(r rune) bool { return strings.ContainsRune("()\", \n\t", r) })
}
