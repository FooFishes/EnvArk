package daemon

import (
	"os"
	"testing"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// The tests read the Chinese texts, whatever the language of the computer.
func TestMain(m *testing.M) {
	i18n.Set(i18n.Chinese)
	os.Exit(m.Run())
}
