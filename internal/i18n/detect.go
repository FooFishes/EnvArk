package i18n

import "os"

// EnvLang chooses the language whatever the system says: en or zh-CN.
const EnvLang = "ENVARK_LANG"

// Detect finds the language of the terminal: ENVARK_LANG, then the locale
// variables in the order POSIX gives them, then what the system is set to.
// Without any, and for languages there are no texts in, it is English.
func Detect() Lang { return detect(os.Getenv, systemLanguages) }

func detect(getenv func(string) string, system func() []string) Lang {
	if l, ok := Parse(getenv(EnvLang)); ok {
		return l
	}
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := getenv(name); v != "" {
			l, _ := Parse(v)
			return l
		}
	}
	for _, tag := range system() {
		if l, ok := Parse(tag); ok {
			return l
		}
	}
	return English
}
