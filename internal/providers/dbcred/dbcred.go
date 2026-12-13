// Package dbcred manages database accounts for automatic rotation and dynamic
// credentials: it changes the password of an account, and creates and drops
// short-lived accounts. PostgreSQL and Redis are supported.
//
// Every call opens its own connection with the administrator account of the
// database connection and closes it again. Connections go through a Dialer,
// so that a gateway inside a private network can carry them.
//
// Failures carry the reasons of package providers, which the Web console
// already shows text for.
package dbcred

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/FooFishes/EnvArk/internal/providers"
)

// Kinds of database.
const (
	Postgres = "postgres"
	Redis    = "redis"
)

// TLS modes of a connection.
const (
	// TLSDisable connects without TLS.
	TLSDisable = "disable"
	// TLSRequire encrypts without checking the server certificate.
	TLSRequire = "require"
	// TLSVerify encrypts and checks the certificate and host name.
	TLSVerify = "verify-full"
)

// dialTimeout bounds connecting and each call.
const dialTimeout = 15 * time.Second

// Config locates a database and names the administrator account EnvArk uses.
type Config struct {
	Kind string
	Host string
	Port int
	// Database is the PostgreSQL database to log in to; Redis ignores it.
	Database string
	Username string
	Password string
	TLS      string
}

// Addr is host:port.
func (c Config) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// Grant is what a temporary account may do.
type Grant struct {
	// Roles are existing PostgreSQL roles the account becomes a member of.
	// Objects the account created go to the first of them when it is dropped.
	Roles []string
	// ACL is the Redis ACL rules of the account, e.g. "~cache:* +@read".
	ACL string
}

// Dialer opens network connections; nil dials directly.
type Dialer func(ctx context.Context, network, addr string) (net.Conn, error)

// Engine manages accounts of one database.
type Engine interface {
	// Test logs in and checks the administrator may manage accounts.
	Test(ctx context.Context) error
	// SetPassword replaces the password of an existing account. A missing
	// account fails with providers.ReasonNotFound.
	SetPassword(ctx context.Context, user, password string) error
	// CreateUser creates a temporary account that may log in until the
	// given time where the database supports it.
	CreateUser(ctx context.Context, user, password string, until time.Time, g Grant) error
	// DropUser ends the sessions of an account and removes it. An account
	// that is already gone is not an error.
	DropUser(ctx context.Context, user string, g Grant) error
}

// Open returns the engine of the kind.
func Open(c Config, dial Dialer) (Engine, error) {
	switch c.Kind {
	case Postgres:
		return &pg{c: c, dial: dial}, nil
	case Redis:
		return &rds{c: c, dial: dial}, nil
	}
	return nil, fmt.Errorf("unknown database kind %q", c.Kind)
}

// DefaultPort of the kind.
func DefaultPort(kind string) int {
	if kind == Redis {
		return 6379
	}
	return 5432
}

func tlsConfig(c Config) *tls.Config {
	switch c.TLS {
	case TLSRequire:
		return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12} //nolint:gosec // the require mode encrypts without verifying, as sslmode=require does
	case TLSVerify:
		return &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	}
	return nil
}

const passwordChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// NewPassword returns a random password of n letters and digits.
func NewPassword(n int) string { return randomOf(passwordChars, n) }

// NewUsername returns the name of a new temporary account: envark_ and 12
// lowercase letters and digits.
func NewUsername() string { return "envark_" + randomOf("abcdefghijklmnopqrstuvwxyz0123456789", 12) }

func randomOf(chars string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		// 256 is not a multiple of 62; the bias of a byte modulo is too
		// small to matter for passwords this long, but avoid it anyway.
		for int(b[i]) >= 256-256%len(chars) {
			var one [1]byte
			if _, err := rand.Read(one[:]); err != nil {
				panic(err)
			}
			b[i] = one[0]
		}
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}

// classify gives err a reason: unreachable for connection failures, failed
// otherwise. A reason err already carries is kept.
func classify(err error) error {
	if err == nil {
		return nil
	}
	var pe *providers.Error
	if errors.As(err, &pe) {
		return err
	}
	var ne net.Error
	var oe *net.OpError
	if errors.As(err, &ne) || errors.As(err, &oe) || errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(err.Error(), "connection refused") || strings.Contains(err.Error(), "no such host") {
		return providers.Fail(providers.ReasonUnreachable, err)
	}
	return providers.Fail(providers.ReasonFailed, err)
}
