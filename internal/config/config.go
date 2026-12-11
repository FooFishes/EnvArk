// Package config reads the server configuration from ENVARK_* environment variables.
package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config is the complete runtime configuration of envark-server.
type Config struct {
	// HTTPAddr is the address the REST API listens on.
	HTTPAddr string `env:"ENVARK_HTTP_ADDR" envDefault:":8080"`
	// DatabaseURL is a PostgreSQL connection string.
	DatabaseURL string `env:"ENVARK_DATABASE_URL"`
	// RedisURL is a Redis connection URL, e.g. redis://localhost:6379/0.
	RedisURL string `env:"ENVARK_REDIS_URL"`

	// MasterKey is the base64-encoded 32-byte root key (automatic custody).
	MasterKey string `env:"ENVARK_MASTER_KEY"`
	// MasterKeyFile points to a file (for example a container secret) holding the root key.
	MasterKeyFile string `env:"ENVARK_MASTER_KEY_FILE"`

	// CookieSecure marks the session cookie Secure. Disable only for plain-HTTP development.
	CookieSecure bool `env:"ENVARK_COOKIE_SECURE" envDefault:"true"`
	// SessionIdle logs a user out after this much inactivity.
	SessionIdle time.Duration `env:"ENVARK_SESSION_IDLE" envDefault:"30m"`
	// SessionMaxAge is the absolute lifetime of a login session.
	SessionMaxAge time.Duration `env:"ENVARK_SESSION_MAX_AGE" envDefault:"24h"`

	// TrustedProxies lists CIDRs whose X-Forwarded-For header is believed,
	// e.g. the Web console container. Empty trusts nobody.
	TrustedProxies string `env:"ENVARK_TRUSTED_PROXIES"`

	// MachineTokenTTL is the lifetime of a machine identity's access token.
	MachineTokenTTL time.Duration `env:"ENVARK_MACHINE_TOKEN_TTL" envDefault:"1h"`
	// PublicURL is where users open the Web console, e.g. https://envark.example.com.
	// Notifications link to it; empty leaves links out.
	PublicURL string `env:"ENVARK_PUBLIC_URL"`

	LogLevel  string `env:"ENVARK_LOG_LEVEL" envDefault:"info"`
	LogFormat string `env:"ENVARK_LOG_FORMAT" envDefault:"json"`
}

// Load parses the environment.
func Load() (Config, error) {
	var c Config
	if err := env.Parse(&c); err != nil {
		return c, fmt.Errorf("read configuration: %w", err)
	}
	return c, nil
}

// ValidateForServe checks the settings that serving requires.
func (c Config) ValidateForServe() error {
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("ENVARK_DATABASE_URL is required"))
	}
	if c.RedisURL == "" {
		errs = append(errs, errors.New("ENVARK_REDIS_URL is required"))
	}
	if c.MasterKey == "" && c.MasterKeyFile == "" {
		errs = append(errs, errors.New("ENVARK_MASTER_KEY or ENVARK_MASTER_KEY_FILE is required"))
	}
	if c.MasterKey != "" && c.MasterKeyFile != "" {
		errs = append(errs, errors.New("set only one of ENVARK_MASTER_KEY and ENVARK_MASTER_KEY_FILE"))
	}
	if c.SessionIdle <= 0 || c.SessionMaxAge <= 0 {
		errs = append(errs, errors.New("session durations must be positive"))
	}
	return errors.Join(errs...)
}
