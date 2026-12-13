package dbcred

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/providers"
)

// rds manages Redis ACL users. Redis keeps ACL changes in memory; after each
// change EnvArk saves them to the ACL file, or to the configuration file when
// there is none, so they survive a restart.
type rds struct {
	c    Config
	dial Dialer
}

func (r *rds) do(ctx context.Context, f func(*redis.Client) error) error {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	opts := &redis.Options{
		Addr: r.c.Addr(), Username: r.c.Username, Password: r.c.Password,
		TLSConfig: tlsConfig(r.c), Protocol: 2, DisableIdentity: true,
		DialTimeout: dialTimeout, ReadTimeout: dialTimeout, WriteTimeout: dialTimeout,
		PoolSize: 1, MaxRetries: -1, DialerRetries: 1,
	}
	if r.dial != nil {
		opts.Dialer = r.dial
	}
	c := redis.NewClient(opts)
	defer func() { _ = c.Close() }()
	return redisError(f(c))
}

func (r *rds) Test(ctx context.Context) error {
	return r.do(ctx, func(c *redis.Client) error {
		// Listing the users needs the same permission as changing them.
		return c.Do(ctx, "ACL", "USERS").Err()
	})
}

func (r *rds) SetPassword(ctx context.Context, user, password string) error {
	return r.do(ctx, func(c *redis.Client) error {
		if err := c.Do(ctx, "ACL", "GETUSER", user).Err(); err != nil {
			if errors.Is(err, redis.Nil) {
				return providers.Fail(providers.ReasonNotFound, fmt.Errorf("user %q does not exist", user))
			}
			return err
		}
		if err := c.Do(ctx, "ACL", "SETUSER", user, "resetpass", ">"+password).Err(); err != nil {
			return err
		}
		persist(ctx, c)
		return nil
	})
}

func (r *rds) CreateUser(ctx context.Context, user, password string, _ time.Time, g Grant) error {
	return r.do(ctx, func(c *redis.Client) error {
		args := []any{"ACL", "SETUSER", user, "reset", "on", ">" + password}
		for _, rule := range strings.Fields(g.ACL) {
			args = append(args, rule)
		}
		if err := c.Do(ctx, args...).Err(); err != nil {
			return err
		}
		persist(ctx, c)
		return nil
	})
}

func (r *rds) DropUser(ctx context.Context, user string, _ Grant) error {
	return r.do(ctx, func(c *redis.Client) error {
		// Deleting a user also closes its connections.
		if err := c.Do(ctx, "ACL", "DELUSER", user).Err(); err != nil {
			return err
		}
		persist(ctx, c)
		return nil
	})
}

// persist saves the ACL where Redis loads it from on start. A server with
// neither an ACL file nor a configuration file keeps the change in memory.
func persist(ctx context.Context, c *redis.Client) {
	if err := c.Do(ctx, "ACL", "SAVE").Err(); err == nil {
		return
	}
	_ = c.Do(ctx, "CONFIG", "REWRITE").Err()
}

// CheckACL reports whether rules are Redis ACL rules EnvArk accepts for a
// temporary account: the rules may not switch the account off or give it
// passwords of its own.
func CheckACL(rules string) error {
	for _, r := range strings.Fields(rules) {
		l := strings.ToLower(r)
		switch {
		case l == "off" || l == "on" || l == "reset" || l == "nopass" || l == "resetpass":
			return fmt.Errorf("%s is set by EnvArk", r)
		case strings.HasPrefix(r, ">") || strings.HasPrefix(r, "<") || strings.HasPrefix(r, "#") || strings.HasPrefix(r, "!"):
			return fmt.Errorf("passwords are set by EnvArk")
		}
	}
	return nil
}

// redisError gives a Redis failure its reason.
func redisError(err error) error {
	if err == nil {
		return nil
	}
	var pe *providers.Error
	if errors.As(err, &pe) {
		return err
	}
	var re redis.Error
	if errors.As(err, &re) {
		msg := re.Error()
		switch {
		case strings.HasPrefix(msg, "WRONGPASS"), strings.HasPrefix(msg, "NOAUTH"), strings.HasPrefix(msg, "NOPERM"):
			return providers.Fail(providers.ReasonDenied, errors.New(msg))
		case strings.HasPrefix(msg, "ERR Error in ACL SETUSER"), strings.HasPrefix(msg, "ERR unknown"), strings.HasPrefix(msg, "ERR Unknown"):
			return providers.Fail(providers.ReasonRejected, errors.New(msg))
		}
		return providers.Fail(providers.ReasonFailed, errors.New(msg))
	}
	return classify(err)
}
