package dbcred

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/FooFishes/EnvArk/internal/providers"
)

type pg struct {
	c    Config
	dial Dialer
}

func (p *pg) connect(ctx context.Context) (*pgx.Conn, error) {
	u := url.URL{Scheme: "postgres", User: url.UserPassword(p.c.Username, p.c.Password), Host: p.c.Addr(), Path: "/" + p.c.Database}
	mode := p.c.TLS
	if mode == "" {
		mode = TLSDisable
	}
	u.RawQuery = url.Values{"sslmode": {mode}, "connect_timeout": {"15"}, "application_name": {"envark"}}.Encode()
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, providers.Fail(providers.ReasonRejected, err)
	}
	if p.dial != nil {
		cfg.DialFunc = pgconn.DialFunc(p.dial)
		// The gateway resolves the name inside its network.
		cfg.LookupFunc = func(_ context.Context, host string) ([]string, error) { return []string{host}, nil }
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, pgError(err)
	}
	return conn, nil
}

func (p *pg) do(ctx context.Context, f func(*pgx.Conn) error) error {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := p.connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	return pgError(f(conn))
}

func (p *pg) Test(ctx context.Context) error {
	return p.do(ctx, func(c *pgx.Conn) error {
		var ok bool
		if err := c.QueryRow(ctx, `select rolsuper or rolcreaterole from pg_roles where rolname = current_user`).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return providers.Fail(providers.ReasonDenied, errors.New("the account lacks CREATEROLE"))
		}
		return nil
	})
}

func (p *pg) SetPassword(ctx context.Context, user, password string) error {
	return p.do(ctx, func(c *pgx.Conn) error {
		if err := roleExists(ctx, c, user); err != nil {
			return err
		}
		_, err := c.Exec(ctx, "alter role "+ident(user)+" with password "+literal(password))
		return err
	})
}

func (p *pg) CreateUser(ctx context.Context, user, password string, until time.Time, g Grant) error {
	return p.do(ctx, func(c *pgx.Conn) error {
		return pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
			q := "create role " + ident(user) + " with login password " + literal(password) +
				" valid until " + literal(until.UTC().Format(time.RFC3339))
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
			for _, r := range g.Roles {
				if _, err := tx.Exec(ctx, "grant "+ident(r)+" to "+ident(user)); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

func (p *pg) DropUser(ctx context.Context, user string, g Grant) error {
	return p.do(ctx, func(c *pgx.Conn) error {
		if err := roleExists(ctx, c, user); err != nil {
			if providers.ReasonOf(err) == providers.ReasonNotFound {
				return nil
			}
			return err
		}
		// Refuse new logins first, then end the sessions still open.
		if _, err := c.Exec(ctx, "alter role "+ident(user)+" nologin"); err != nil {
			return err
		}
		// Ending sessions needs more than CREATEROLE on some versions; the
		// account can no longer log in either way, so go on when refused.
		_, _ = c.Exec(ctx, `select pg_terminate_backend(pid) from pg_stat_activity where usename = $1`, user)
		heir := "current_user"
		if len(g.Roles) > 0 {
			heir = ident(g.Roles[0])
		}
		return pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
			for _, q := range []string{
				"reassign owned by " + ident(user) + " to " + heir,
				"drop owned by " + ident(user),
				"drop role " + ident(user),
			} {
				if _, err := tx.Exec(ctx, q); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

func roleExists(ctx context.Context, c *pgx.Conn, user string) error {
	var n int
	if err := c.QueryRow(ctx, `select count(*) from pg_roles where rolname = $1`, user).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return providers.Fail(providers.ReasonNotFound, fmt.Errorf("role %q does not exist", user))
	}
	return nil
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

// literal quotes s as a string constant; standard_conforming_strings is on
// in every supported PostgreSQL, so only quotes need doubling.
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// pgError gives a PostgreSQL failure its reason.
func pgError(err error) error {
	if err == nil {
		return nil
	}
	var pe *providers.Error
	if errors.As(err, &pe) {
		return err
	}
	var e *pgconn.PgError
	if errors.As(err, &e) {
		switch {
		case e.Code == "28P01" || e.Code == "28000" || e.Code == "42501":
			return providers.Fail(providers.ReasonDenied, errors.New(e.Message))
		case e.Code == "3D000":
			return providers.Fail(providers.ReasonNotFound, errors.New(e.Message))
		case strings.HasPrefix(e.Code, "42") || strings.HasPrefix(e.Code, "22"):
			// Syntax or a missing role in a grant: the settings are wrong.
			return providers.Fail(providers.ReasonRejected, errors.New(e.Message))
		}
		return providers.Fail(providers.ReasonFailed, errors.New(e.Message))
	}
	var ce *pgconn.ConnectError
	var ne net.Error
	if errors.As(err, &ce) || errors.As(err, &ne) {
		return providers.Fail(providers.ReasonUnreachable, err)
	}
	return classify(err)
}
