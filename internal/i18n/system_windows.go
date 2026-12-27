package i18n

import "golang.org/x/sys/windows"

// systemLanguages are the display languages of the Windows user, best first.
func systemLanguages() []string {
	tags, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil {
		return nil
	}
	return tags
}
