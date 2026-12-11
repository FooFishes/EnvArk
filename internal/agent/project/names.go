package project

import "strings"

// These mirror internal/policy, which the command-line tools do not import:
// it would pull the server's database code into them.

// ValidName reports whether s is a valid organization, project, environment
// or folder segment name: lowercase letters, digits and hyphens, starting
// with a letter or digit, at most 63 characters.
func ValidName(s string) bool {
	if len(s) == 0 || len(s) > 63 || s[0] == '-' {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// ValidFolderPath reports whether p is "/" or "/seg/seg" with valid segments.
func ValidFolderPath(p string) bool {
	if p == "/" {
		return true
	}
	if !strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || len(p) > 255 {
		return false
	}
	for seg := range strings.SplitSeq(p[1:], "/") {
		if !ValidName(seg) {
			return false
		}
	}
	return true
}

// ValidKey reports whether k can be used as an environment variable name.
func ValidKey(k string) bool {
	if len(k) == 0 || len(k) > 255 {
		return false
	}
	for i := range len(k) {
		c := k[i]
		letter := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_'
		if !letter && (i == 0 || !(c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// InFolder reports whether a key's folder is folder itself or below it.
func InFolder(folder, keyFolder string) bool {
	return folder == "/" || keyFolder == folder || strings.HasPrefix(keyFolder, folder+"/")
}
