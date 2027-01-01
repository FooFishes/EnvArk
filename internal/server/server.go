// Package server assembles envark-server: dependencies, routes and the HTTP server.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/approvals"
	"github.com/FooFishes/EnvArk/internal/audit/auditapi"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/backup"
	"github.com/FooFishes/EnvArk/internal/ca"
	"github.com/FooFishes/EnvArk/internal/cli/changefeed"
	"github.com/FooFishes/EnvArk/internal/cli/devicelogin"
	"github.com/FooFishes/EnvArk/internal/config"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/gateway"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/kms"
	"github.com/FooFishes/EnvArk/internal/machine"
	"github.com/FooFishes/EnvArk/internal/members"
	"github.com/FooFishes/EnvArk/internal/notify"
	"github.com/FooFishes/EnvArk/internal/pki"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/providers"
	"github.com/FooFishes/EnvArk/internal/providers/databases"
	"github.com/FooFishes/EnvArk/internal/providers/dbcred"
	"github.com/FooFishes/EnvArk/internal/providers/extsync"
	"github.com/FooFishes/EnvArk/internal/providers/githubapp"
	"github.com/FooFishes/EnvArk/internal/remotemcp"
	"github.com/FooFishes/EnvArk/internal/seal"
	"github.com/FooFishes/EnvArk/internal/search"
	"github.com/FooFishes/EnvArk/internal/secrets"
	"github.com/FooFishes/EnvArk/internal/sso"
)

// Version is set at build time with -ldflags "-X .../internal/server.Version=v1.2.3".
var Version = "dev"

// Deps are the shared dependencies of every module.
type Deps struct {
	Config   config.Config
	DB       *db.DB
	Redis    *redis.Client
	Keys     *seal.Keyring
	Sessions *auth.Sessions
	Log      *slog.Logger
	Proxies  httpapi.TrustedProxies
	// Gateways carries connections to databases in private networks.
	Gateways *gateway.Hub
	// GitHub is where the GitHub App lives; zero means github.com.
	GitHub githubapp.Endpoints
}

// Routes builds the HTTP handler. With zero Deps it still builds the complete
// API description, which is how the openapi command exports the contract.
func Routes(d Deps) (http.Handler, *httpapi.API) {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	if d.Log != nil {
		r.Use(httpapi.RequestLogger(d.Log))
	}
	r.Use(httpapi.CrossOrigin())
	if d.Keys != nil {
		r.Use(sealedGate(d.Keys))
	}

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	r.Get("/readyz", func(w http.ResponseWriter, req *http.Request) {
		if d.DB == nil || d.DB.Pool.Ping(req.Context()) != nil || d.Redis.Ping(req.Context()).Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	api := httpapi.New(r, Version)
	authn := &httpapi.Authenticator{API: api, Sessions: d.Sessions, Proxies: d.Proxies, Log: d.Log}
	if d.DB != nil {
		authn.Queries = d.DB.Queries
	}
	api.UseMiddleware(authn.Middleware)

	access := &policy.Loader{DB: d.DB}
	// The public address was validated at startup; without it SSO, Passkeys and
	// mailed links stay off.
	public, _ := d.Config.Public()
	instance.Register(api, &instance.Service{
		DB: d.DB, Keys: d.Keys, Redis: d.Redis, Log: d.Log, Version: Version, KeySource: keySource(d.Config), DeployedKey: deployedKey(d.Config),
		CookieSecure: d.Config.CookieSecure, PublicURL: public.URL,
	})
	passkeys, err := identity.NewPasskeys(public)
	if err != nil && d.Log != nil {
		d.Log.Error("passkeys are off", "err", err)
	}
	ident := &identity.Service{
		DB: d.DB, Keys: d.Keys, Sessions: d.Sessions, Redis: d.Redis, Access: access, Log: d.Log, CookieSecure: d.Config.CookieSecure,
		Passkeys: passkeys, SSO: public.URL != "", PublicURL: public.URL,
	}
	identity.Register(api, ident)
	sso.Register(api, &sso.Service{
		DB: d.DB, Keys: d.Keys, Redis: d.Redis, Identity: ident, Log: d.Log, Public: public, CookieSecure: d.Config.CookieSecure,
	})
	changes := changefeed.New(d.Redis, d.DB, access, d.Log)
	changes.Recheck = authn.Recheck
	secretSvc := &secrets.Service{DB: d.DB, Keys: d.Keys, Access: access, Log: d.Log, Redis: d.Redis}
	syncSvc := &extsync.Service{DB: d.DB, Keys: d.Keys, Access: access, Secrets: secretSvc, Providers: providers.Default(), Log: d.Log, GitHub: githubTokens(d)}
	secretSvc.Changes = secrets.Notifiers{changes, syncSvc}
	secrets.Register(api, secretSvc)
	extsync.Register(api, syncSvc)
	githubapp.Register(api, &githubapp.Service{
		DB: d.DB, Keys: d.Keys, Redis: d.Redis, Access: access, Log: d.Log, PublicURL: public.URL, Endpoints: d.GitHub,
	})
	databases.Register(api, &databases.Service{
		DB: d.DB, Keys: d.Keys, Access: access, Secrets: secretSvc, Log: d.Log, Dialer: gatewayDialer(d), LocalGateways: d.Gateways.Local,
	})
	(&gateway.Service{DB: d.DB, Access: access, Hub: d.Gateways, PublicURL: public.URL}).Register(api)
	ca.Register(api, &ca.Service{DB: d.DB, Keys: d.Keys, Access: access, Log: d.Log, PublicURL: public.URL})
	kmsSvc := &kms.Service{DB: d.DB, Keys: d.Keys, Access: access, Log: d.Log}
	kms.Register(api, kmsSvc)
	approvals.Register(api, &approvals.Service{
		DB: d.DB, Access: access, Log: d.Log,
		Handlers: map[string]approvals.Handler{
			approvals.KindSecretChange:   secretSvc.ApprovalHandler(),
			approvals.KindSecretRollback: secretSvc.ApprovalHandler(),
			approvals.KindEnvRollback:    secretSvc.ApprovalHandler(),
			approvals.KindKMSSign:        kmsSvc.ApprovalHandler(),
		},
		Readers: map[string]approvals.ValueReader{
			approvals.KindSecretChange:   secretSvc.ApprovalValues(),
			approvals.KindSecretRollback: secretSvc.ApprovalValues(),
		},
	})
	changefeed.Register(api, changes)
	cliLogins := devicelogin.New(d.DB, d.Redis, d.Log, public.URL)
	devicelogin.Register(api, cliLogins)
	authn.CLI = cliLogins
	auditapi.Register(api, &auditapi.Service{DB: d.DB, Access: access})
	members.Register(api, &members.Service{DB: d.DB, Keys: d.Keys, Sessions: d.Sessions, Access: access, Identity: ident, Log: d.Log, PublicURL: public.URL})
	backup.Register(api, &backup.Service{DB: d.DB, Keys: d.Keys, Access: access, Sessions: d.Sessions, Log: d.Log, Version: Version})
	machines := &machine.Service{DB: d.DB, Redis: d.Redis, Access: access, Log: d.Log, Federation: machine.NewFederation(), TokenTTL: d.Config.MachineTokenTTL}
	machine.Register(api, machines)
	authn.Machines = machines
	pki.Register(api, &pki.Service{DB: d.DB, Keys: d.Keys, Access: access, Log: d.Log})
	notify.RegisterMail(api, &notify.MailService{DB: d.DB, Keys: d.Keys, Log: d.Log})
	search.Register(api, &search.Service{DB: d.DB, Access: access})
	agents := &remotemcp.Service{DB: d.DB, Redis: d.Redis, Access: access, Log: d.Log, Proxies: d.Proxies, Version: Version, PublicURL: public.URL, API: r}
	remotemcp.Register(api, agents)
	agents.Mount(r)
	return r, api
}

// Open connects to PostgreSQL and Redis and loads the root key: from the
// configuration with automatic custody, or later, entered in the Web
// console, with manual unseal.
func Open(ctx context.Context, cfg config.Config, log *slog.Logger) (Deps, func(), error) {
	d := Deps{Config: cfg, Log: log}
	proxies, err := httpapi.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return d, nil, fmt.Errorf("ENVARK_TRUSTED_PROXIES: %w", err)
	}
	d.Proxies = proxies
	d.DB, err = db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return d, nil, err
	}
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		d.DB.Close()
		return d, nil, fmt.Errorf("ENVARK_REDIS_URL: %w", err)
	}
	d.Redis = redis.NewClient(opt)
	if err := d.Redis.Ping(ctx).Err(); err != nil {
		d.DB.Close()
		return d, nil, fmt.Errorf("connect to redis: %w", err)
	}
	d.Keys, err = loadKeyring(ctx, d.DB, cfg, log)
	if err != nil {
		d.DB.Close()
		_ = d.Redis.Close()
		return d, nil, err
	}
	d.Sessions = auth.NewSessions(d.Redis, cfg.SessionIdle, cfg.SessionMaxAge)
	gw, _ := cfg.GatewayPublic() // validated before Open
	d.Gateways = &gateway.Hub{DB: d.DB, Keys: d.Keys, Redis: d.Redis, Log: log, PublicAddr: gw}
	closeAll := func() {
		_ = d.Redis.Close()
		d.DB.Close()
	}
	return d, closeAll, nil
}

// keySource names where the configured root key comes from.
// deployedKey is the root key the deployment sets, if any; a rotation leaves
// it stale until the deployment is changed.
func deployedKey(cfg config.Config) *crypto.Key {
	if cfg.MasterKey == "" && cfg.MasterKeyFile == "" {
		return nil
	}
	k, err := seal.LoadRootKey(cfg.MasterKey, cfg.MasterKeyFile)
	if err != nil {
		return nil
	}
	return &k
}

func keySource(cfg config.Config) string {
	switch {
	case cfg.MasterKeyFile != "":
		return "file"
	case cfg.MasterKey != "":
		return "env"
	}
	return "none"
}

// ErrKeyWithManualUnseal means a root key is configured for an instance that
// keeps it by manual unseal.
var ErrKeyWithManualUnseal = errors.New("the instance uses manual unseal: remove ENVARK_MASTER_KEY and ENVARK_MASTER_KEY_FILE from the deployment and unseal the server in the Web console")

// loadKeyring holds the configured root key, or, with manual unseal, starts sealed.
func loadKeyring(ctx context.Context, d *db.DB, cfg config.Config, log *slog.Logger) (*seal.Keyring, error) {
	inst, err := d.GetInstance(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("read instance: %w", err)
	}
	configured := cfg.MasterKey != "" || cfg.MasterKeyFile != ""
	if err == nil && inst.Custody == "manual" {
		if configured {
			return nil, ErrKeyWithManualUnseal
		}
		log.Info("sealed: unseal the server in the Web console")
		return seal.NewSealedKeyring(), nil
	}
	if !configured {
		return nil, errors.New("ENVARK_MASTER_KEY or ENVARK_MASTER_KEY_FILE is required")
	}
	root, err := seal.LoadRootKey(cfg.MasterKey, cfg.MasterKeyFile)
	if err != nil {
		return nil, err
	}
	if err := checkRootKey(ctx, d, root); err != nil {
		return nil, err
	}
	return seal.NewKeyring(root), nil
}

// checkRootKey refuses to start with a root key other than the one the
// instance was initialized with.
func checkRootKey(ctx context.Context, d *db.DB, root crypto.Key) error {
	inst, err := d.GetInstance(ctx)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read instance: %w", err)
	}
	if !seal.VerifyCheckValue(root, inst.RootKeyCheck) {
		return fmt.Errorf("%w: expected instance fingerprint %s", seal.ErrWrongRootKey, inst.Fingerprint)
	}
	return nil
}

// gatewayDialer reaches databases through their gateway. With the gateway
// port off they are refused, never dialed directly.
func gatewayDialer(d Deps) func(context.Context, gen.Database) dbcred.Dialer {
	if d.Gateways == nil {
		return nil
	}
	return func(ctx context.Context, x gen.Database) dbcred.Dialer {
		if !d.Gateways.Enabled() {
			return func(context.Context, string, string) (net.Conn, error) {
				return nil, providers.Fail(providers.ReasonUnreachable, errors.New("the gateway port of this server is off"))
			}
		}
		name := ""
		if g, err := d.DB.GetGatewayByID(ctx, *x.GatewayID); err == nil {
			name = g.Name
		}
		return d.Gateways.Dialer(*x.GatewayID, name)
	}
}

// githubTokens gives sync targets the tokens of the GitHub App.
func githubTokens(d Deps) *githubapp.Service {
	return &githubapp.Service{DB: d.DB, Keys: d.Keys, Log: d.Log, Endpoints: d.GitHub}
}

// NotifyingSecrets is a secrets service for background work that writes keys:
// linked envarkd and sync targets hear about the changes it makes.
func NotifyingSecrets(d Deps) *secrets.Service {
	access := &policy.Loader{DB: d.DB}
	svc := &secrets.Service{DB: d.DB, Keys: d.Keys, Access: access, Log: d.Log}
	push := &extsync.Service{DB: d.DB, Keys: d.Keys, Access: access, Secrets: svc, Providers: providers.Default(), Log: d.Log, GitHub: githubTokens(d)}
	svc.Changes = secrets.Notifiers{changefeed.New(d.Redis, d.DB, access, d.Log), push}
	return svc
}

// Serve runs the HTTP server until ctx ends.
func Serve(ctx context.Context, d Deps) error {
	handler, _ := Routes(d)
	srv := &http.Server{
		Addr:              d.Config.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	errc := make(chan error, 2)
	go (&members.Expirer{DB: d.DB, Log: d.Log}).Run(ctx)
	// A root key rotated on another server seals this one.
	go instance.WatchRootKey(ctx, d.DB, d.Keys, d.Log, 5*time.Second)
	// Background work reads what the root key protects: a sealed server
	// starts it once unsealed, and each job pauses while the server is
	// sealed again after a rotation on another server.
	go func() {
		if !d.Keys.Wait(ctx) {
			return
		}
		// Scheduled snapshots run in the background until the server stops.
		(&backup.Service{DB: d.DB, Keys: d.Keys, Log: d.Log, Version: Version}).Start(ctx)
		// Sync targets are pushed in the background; replicas share the work.
		go (&extsync.Service{
			DB: d.DB, Keys: d.Keys, Secrets: &secrets.Service{DB: d.DB, Keys: d.Keys, Log: d.Log}, Providers: providers.Default(), Log: d.Log,
			GitHub: githubTokens(d),
		}).Run(ctx)
		go (&pki.Scheduler{DB: d.DB, Keys: d.Keys, Log: d.Log, PublicURL: d.Config.PublicURL}).Run(ctx)
		// Passwords are rotated and temporary accounts dropped in the background.
		go (&databases.Service{
			DB: d.DB, Keys: d.Keys, Secrets: NotifyingSecrets(d), Log: d.Log, Dialer: gatewayDialer(d), LocalGateways: d.Gateways.Local,
		}).Run(ctx)
	}()
	// Gateways in private networks connect to their own port.
	if d.Gateways.Enabled() {
		go func() {
			if err := d.Gateways.Serve(ctx, d.Config.GatewayAddr); err != nil {
				errc <- fmt.Errorf("gateway port: %w", err)
			}
		}()
	}
	go func() {
		d.Log.Info("listening", "addr", srv.Addr, "version", Version)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
