// Package seal holds the instance root key and the keys wrapped by it.
//
// Phase one supports automatic custody only: the root key comes from
// ENVARK_MASTER_KEY or ENVARK_MASTER_KEY_FILE and is available as soon as the
// server starts. The Keyring keeps the key behind an atomic pointer so that a
// later manual-unseal mode can start sealed and load the key at runtime.
package seal

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

// ErrSealed is returned while the root key is not loaded.
var ErrSealed = errors.New("seal: root key is not loaded")

// ErrWrongRootKey means the configured root key does not match the instance.
var ErrWrongRootKey = errors.New("seal: root key does not match this instance")

const checkPlaintext = "envark/root-key-check/v1"

// LoadRootKey reads the root key from the configured source.
func LoadRootKey(inline, file string) (crypto.Key, error) {
	src := inline
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return crypto.Key{}, fmt.Errorf("read ENVARK_MASTER_KEY_FILE: %w", err)
		}
		src = string(b)
	}
	if src == "" {
		return crypto.Key{}, errors.New("no root key configured")
	}
	k, err := crypto.ParseKey(src)
	if err != nil {
		return crypto.Key{}, fmt.Errorf("parse root key: %w", err)
	}
	return k, nil
}

// Keyring gives access to everything the root key protects.
type Keyring struct {
	root atomic.Pointer[crypto.Key]
}

// NewKeyring returns a keyring holding root.
func NewKeyring(root crypto.Key) *Keyring {
	kr := &Keyring{}
	kr.root.Store(&root)
	return kr
}

// Root returns the root key, or ErrSealed.
func (kr *Keyring) Root() (crypto.Key, error) {
	if kr == nil {
		return crypto.Key{}, ErrSealed
	}
	k := kr.root.Load()
	if k == nil {
		return crypto.Key{}, ErrSealed
	}
	return *k, nil
}

// Replace swaps the root key, used after a root key rotation commits.
func (kr *Keyring) Replace(root crypto.Key) { kr.root.Store(&root) }

// CheckValue produces a value stored with the instance that later proves a
// root key is the right one without revealing it.
func CheckValue(root crypto.Key) []byte {
	return crypto.Seal(root, []byte(checkPlaintext), []byte("envark/kcv"))
}

// VerifyCheckValue reports whether root opens a value produced by CheckValue.
func VerifyCheckValue(root crypto.Key, kcv []byte) bool {
	b, err := crypto.Open(root, kcv, []byte("envark/kcv"))
	return err == nil && string(b) == checkPlaintext
}

func projectAAD(id uuid.UUID) []byte { return []byte("envark/project-key/v1:" + id.String()) }
func orgAAD(id uuid.UUID) []byte     { return []byte("envark/org-key/v1:" + id.String()) }
func systemAAD() []byte              { return []byte("envark/system-key/v1") }

// WrapProjectKey wraps a project master key with the root key.
func (kr *Keyring) WrapProjectKey(projectID uuid.UUID, k crypto.Key) ([]byte, error) {
	root, err := kr.Root()
	if err != nil {
		return nil, err
	}
	return crypto.Wrap(root, k, projectAAD(projectID)), nil
}

// UnwrapProjectKey recovers a project master key.
func (kr *Keyring) UnwrapProjectKey(projectID uuid.UUID, wrapped []byte) (crypto.Key, error) {
	root, err := kr.Root()
	if err != nil {
		return crypto.Key{}, err
	}
	return crypto.Unwrap(root, wrapped, projectAAD(projectID))
}

// WrapOrgKey wraps an organization master key. Organization keys protect
// organization-level resources that do not belong to a project, such as
// hosted certificates.
func (kr *Keyring) WrapOrgKey(orgID uuid.UUID, k crypto.Key) ([]byte, error) {
	root, err := kr.Root()
	if err != nil {
		return nil, err
	}
	return crypto.Wrap(root, k, orgAAD(orgID)), nil
}

// UnwrapOrgKey recovers an organization master key.
func (kr *Keyring) UnwrapOrgKey(orgID uuid.UUID, wrapped []byte) (crypto.Key, error) {
	root, err := kr.Root()
	if err != nil {
		return crypto.Key{}, err
	}
	return crypto.Unwrap(root, wrapped, orgAAD(orgID))
}

// WrapSystemKey wraps the instance system key, which protects instance-level
// secrets such as TOTP seeds and identity provider client secrets.
func (kr *Keyring) WrapSystemKey(k crypto.Key) ([]byte, error) {
	root, err := kr.Root()
	if err != nil {
		return nil, err
	}
	return crypto.Wrap(root, k, systemAAD()), nil
}

// UnwrapSystemKey recovers the instance system key.
func (kr *Keyring) UnwrapSystemKey(wrapped []byte) (crypto.Key, error) {
	root, err := kr.Root()
	if err != nil {
		return crypto.Key{}, err
	}
	return crypto.Unwrap(root, wrapped, systemAAD())
}
