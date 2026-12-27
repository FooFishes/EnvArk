// Package creds finds the credentials envark and envarkd sign requests with:
// a command-line login kept in the system keychain on a developer's
// computer, or a machine identity given through ENVARK_ variables in CI and
// on servers.
package creds

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/zalando/go-keyring"

	"github.com/FooFishes/EnvArk/internal/agent/api"
)

// keychainService names the keychain items; the account is the server address.
const keychainService = "envark"

var (
	// ErrNoKeychain means the system has no usable keychain. The login is
	// refused rather than written to a plain file.
	ErrNoKeychain = i18n.NewError("no usable system keychain", "系统没有可用的钥匙串")
	// ErrNotLoggedIn means the keychain holds no login for the server.
	ErrNotLoggedIn = i18n.NewError("not logged in", "没有登录")
)

// Saved is what the keychain keeps for a server.
type Saved struct {
	Token      string `json:"token"`
	Username   string `json:"username"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
}

// Save keeps a login in the system keychain.
func Save(server string, s Saved) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := keyring.Set(keychainService, server, string(data)); err != nil {
		return i18n.Errorf("%w: %v", "%w：%v", ErrNoKeychain, err)
	}
	return nil
}

// Load reads the login for a server from the system keychain.
func Load(server string) (*Saved, error) {
	data, err := keyring.Get(keychainService, server)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, ErrNotLoggedIn
	}
	if err != nil {
		return nil, i18n.Errorf("%w: %v", "%w：%v", ErrNoKeychain, err)
	}
	var s Saved
	if err := json.Unmarshal([]byte(data), &s); err != nil || s.Token == "" {
		return nil, ErrNotLoggedIn
	}
	return &s, nil
}

// Delete removes the login for a server; a missing one is not an error.
func Delete(server string) error {
	err := keyring.Delete(keychainService, server)
	if err == nil || errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return i18n.Errorf("%w: %v", "%w：%v", ErrNoKeychain, err)
}

// Probe checks that the system keychain can store a login, before the
// developer confirms one in the browser.
func Probe() error {
	const probe = "envark-probe"
	if err := keyring.Set(keychainService, probe, "probe"); err != nil {
		return i18n.Errorf("%w: %v", "%w：%v", ErrNoKeychain, err)
	}
	_ = keyring.Delete(keychainService, probe)
	return nil
}

// KeychainToken signs requests with the login kept for a server. It reads
// the keychain again after a refusal, so a new `envark login` takes effect
// in a running envarkd.
type KeychainToken struct {
	Server string

	mu    sync.Mutex
	token string
}

func (k *KeychainToken) Token(context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.token == "" {
		s, err := Load(k.Server)
		if err != nil {
			return "", err
		}
		k.token = s.Token
	}
	return k.token, nil
}

func (k *KeychainToken) Forget() {
	k.mu.Lock()
	k.token = ""
	k.mu.Unlock()
}

var _ api.TokenSource = (*KeychainToken)(nil)
