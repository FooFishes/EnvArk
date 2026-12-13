// Package config reads the server configuration from ENVARK_* environment variables.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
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
	// PublicURL is the address users open the Web console at, e.g.
	// https://envark.example.com. Notifications link to it, single sign-on
	// registers <PublicURL>/auth/oidc/callback with identity providers, and
	// Passkeys are bound to its origin. Without it, links are left out and
	// neither single sign-on nor Passkeys are offered.
	PublicURL string `env:"ENVARK_PUBLIC_URL"`
	// WebAuthnRPID is the Passkey relying party ID; defaults to the host of PublicURL.
	WebAuthnRPID string `env:"ENVARK_WEBAUTHN_RP_ID"`
	// WebAuthnOrigins lists the origins Passkey ceremonies may come from,
	// comma-separated; defaults to the origin of PublicURL.
	WebAuthnOrigins string `env:"ENVARK_WEBAUTHN_ORIGINS"`

	// GatewayAddr is where the gateway port listens, e.g. :8444; empty
	// turns gateways off. The port terminates TLS itself: forward it at the
	// TCP level, not through an HTTPS proxy, which would drop the client
	// certificates of gateways.
	GatewayAddr string `env:"ENVARK_GATEWAY_ADDR"`
	// GatewayPublicAddr is host:port where gateways reach the gateway port;
	// defaults to the host of PublicURL with the port of GatewayAddr.
	GatewayPublicAddr string `env:"ENVARK_GATEWAY_PUBLIC_ADDR"`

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
	if _, err := c.Public(); err != nil {
		errs = append(errs, err)
	}
	if _, err := c.GatewayPublic(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// GatewayPublic is host:port where gateways reach the gateway port, or
// empty when the port is off.
func (c Config) GatewayPublic() (string, error) {
	listen := strings.TrimSpace(c.GatewayAddr)
	if listen == "" {
		return "", nil
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("ENVARK_GATEWAY_ADDR must be host:port or :port, got %q", c.GatewayAddr)
	}
	if addr := strings.TrimSpace(c.GatewayPublicAddr); addr != "" {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return "", fmt.Errorf("ENVARK_GATEWAY_PUBLIC_ADDR must be host:port, got %q", c.GatewayPublicAddr)
		}
		return addr, nil
	}
	p, err := c.Public()
	if err != nil || p.URL == "" {
		return "", errors.New("set ENVARK_GATEWAY_PUBLIC_ADDR, or ENVARK_PUBLIC_URL, for gateways to find the gateway port")
	}
	u, _ := url.Parse(p.URL)
	return net.JoinHostPort(u.Hostname(), port), nil
}

// Public is the derived external address of the Web console.
type Public struct {
	// URL is PublicURL without a trailing slash, or empty when not configured.
	URL string
	// Origin is scheme://host[:port] of URL.
	Origin string
	// RPID and Origins configure Passkeys.
	RPID    string
	Origins []string
}

// Public parses PublicURL and the Passkey settings. With PublicURL unset it
// returns a zero Public: single sign-on and Passkeys stay off.
func (c Config) Public() (Public, error) {
	raw := strings.TrimRight(strings.TrimSpace(c.PublicURL), "/")
	if raw == "" {
		return Public{}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return Public{}, fmt.Errorf("ENVARK_PUBLIC_URL must be an absolute http(s) URL, got %q", c.PublicURL)
	}
	p := Public{URL: raw, Origin: u.Scheme + "://" + u.Host, RPID: u.Hostname()}
	if id := strings.TrimSpace(c.WebAuthnRPID); id != "" {
		p.RPID = id
	}
	for o := range strings.SplitSeq(c.WebAuthnOrigins, ",") {
		if o = strings.TrimRight(strings.TrimSpace(o), "/"); o != "" {
			p.Origins = append(p.Origins, o)
		}
	}
	if len(p.Origins) == 0 {
		p.Origins = []string{p.Origin}
	}
	return p, nil
}
