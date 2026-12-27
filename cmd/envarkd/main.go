// Command envarkd is the per-user EnvArk daemon. It keeps the .env files of
// projects linked with `envark link` in memory (Linux, macOS) or in a
// protected directory (Windows), and rewrites them within seconds of a
// change on the server. It also renews certificates issued with
// `envark cert issue` once less than 30% of their validity is left.
//
// On a developer's computer it signs in with the `envark login` kept in the
// system keychain. On a server it signs in as a machine identity, from
// ENVARK_TOKEN or ENVARK_CLIENT_ID with ENVARK_CLIENT_SECRET.
//
// With --gateway it runs instead as a gateway of a private network (内网网关):
// registered once with a one-time token from the Web console, it keeps an
// mTLS connection to the server and carries the server's connections to
// databases in its network.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/certfiles"
	"github.com/FooFishes/EnvArk/internal/agent/clilang"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/daemon"
	"github.com/FooFishes/EnvArk/internal/agent/gateway"
	"github.com/FooFishes/EnvArk/internal/agent/secretstore"
)

func main() {
	var (
		verbose bool
		gw      gatewayFlags
	)
	root := &cobra.Command{
		Use:           "envarkd",
		Short:         i18n.T("EnvArk local daemon: manages the .env files of linked projects and keeps them in sync", "EnvArk 本地守护进程：托管已绑定项目的 .env 并实时同步"),
		Version:       api.Version,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			level := slog.LevelInfo
			if verbose {
				level = slog.LevelDebug
			}
			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
			// Ctrl+C, SIGTERM, and on Windows closing the console, logging off
			// or shutting down, all end envarkd, which then wipes its files.
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			if gw.on {
				return runGateway(ctx, log, gw)
			}

			store, err := secretstore.Open()
			if err != nil {
				return err
			}
			for _, n := range store.Notes {
				log.Info("secret store", "detail", n)
			}
			stateDir, err := creds.StateDir()
			if err != nil {
				_ = store.Close()
				return err
			}
			d := &daemon.Daemon{
				Store:     store,
				Log:       log,
				Version:   api.Version,
				StatePath: daemon.StateFile(stateDir),
				Certs:     &certfiles.List{Path: certfiles.ListPath(stateDir)},
			}
			return d.Run(ctx)
		},
	}
	root.Flags().BoolVarP(&verbose, "verbose", "v", false, i18n.T("Print debug logs", "输出调试日志"))
	root.Flags().BoolVar(&gw.on, "gateway", false, i18n.T("Run as a gateway that connects to databases on this network for the server", "作为内网网关运行，代服务端连接本网络中的数据库"))
	root.Flags().StringVar(&gw.server, "server", "", i18n.T("For registration: address of the EnvArk server, e.g. https://envark.example.com", "注册时使用：EnvArk 服务端的地址，例如 https://envark.example.com"))
	root.Flags().StringVar(&gw.token, "token", "", i18n.T("For registration: one-time token from the web console; can also be set as ENVARK_GATEWAY_TOKEN", "注册时使用：Web 控制台生成的一次性注册令牌；也可以用环境变量 ENVARK_GATEWAY_TOKEN"))
	root.Flags().StringSliceVar(&gw.allow, "allow", nil, i18n.T("Only connect to these addresses (CIDR or IP, repeatable); no restriction by default", "只允许连接这些地址，CIDR 或 IP，可重复；默认不限制"))
	root.Flags().StringVar(&gw.file, "file", "", i18n.T("Where to keep the gateway registration (default: envarkd's state directory)", "网关注册信息的保存位置，默认在 envarkd 的状态目录中"))
	clilang.Localize(root)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "envarkd:", clilang.Error(err))
		os.Exit(1)
	}
}

type gatewayFlags struct {
	on     bool
	server string
	token  string
	allow  []string
	file   string
}

// runGateway registers the gateway when given a token, then runs it.
func runGateway(ctx context.Context, log *slog.Logger, f gatewayFlags) error {
	allow, err := gateway.ParseAllow(f.allow)
	if err != nil {
		return err
	}
	path := f.file
	if path == "" {
		dir, err := creds.StateDir()
		if err != nil {
			return err
		}
		path = filepath.Join(dir, "gateway.json")
	}
	token := f.token
	if token == "" {
		token = os.Getenv("ENVARK_GATEWAY_TOKEN")
	}
	if token != "" {
		if f.server == "" {
			return i18n.NewError("--server is required to register", "注册时需要 --server")
		}
		reg, err := gateway.Register(ctx, f.server, token)
		if err != nil {
			return err
		}
		if err := reg.Save(path); err != nil {
			return err
		}
		log.Info("gateway registered", "name", reg.Name, "org", reg.Org, "file", path)
	} else if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return i18n.Errorf("not registered yet: add a gateway in the web console under “Sync and rotation › Gateways”, then run again with --server and --token (the registration is kept in %s)", "还没有注册：先在 Web 控制台「同步与轮换 › 内网网关」添加网关，再带上 --server 与 --token 运行（注册信息保存在 %s）", path)
	}
	return (&gateway.Gateway{Path: path, Log: log, Version: api.Version, Allow: allow}).Run(ctx)
}
