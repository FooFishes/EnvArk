package creds

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// userState is envark's own settings file: the last server logged in to.
// It never holds a token.
type userState struct {
	Server string `json:"server,omitempty"`
}

// StateDir is envark's settings directory, e.g. ~/.config/envark.
func StateDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "envark"), nil
}

func statePath() (string, error) {
	dir, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// LastServer is the server of the last `envark login`, or "".
func LastServer() string {
	p, err := statePath()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var s userState
	if json.Unmarshal(data, &s) != nil {
		return ""
	}
	return s.Server
}

// RememberServer records the server of a successful login.
func RememberServer(server string) error {
	p, err := statePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, _ := json.Marshal(userState{Server: server})
	return os.WriteFile(p, data, 0o600)
}

// ForgetServer clears the last server when it is the given one.
func ForgetServer(server string) error {
	if LastServer() != server {
		return nil
	}
	p, err := statePath()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// DeviceName is the name this computer logs in under: its host name,
// without control characters, at most 64 characters.
func DeviceName() string {
	h, err := os.Hostname()
	if err != nil || strings.TrimSpace(h) == "" {
		h = "envark"
	}
	h = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.TrimSpace(h))
	if r := []rune(h); len(r) > 64 {
		h = string(r[:64])
	}
	return h
}
