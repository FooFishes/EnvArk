//go:build !windows && !darwin

package i18n

// systemLanguages is empty: the locale variables are all there is.
func systemLanguages() []string { return nil }
