// Command envarkd is the per-user EnvArk daemon. It keeps the .env files of
// projects linked with `envark link` in memory (Linux, macOS) or in a
// protected directory (Windows), and rewrites them within seconds of a
// change on the server. It also renews certificates issued with
// `envark cert issue` once less than 30% of their validity is left.
//
// On a developer's computer it signs in with the `envark login` kept in the
// system keychain. On a server it signs in as a machine identity, from
// ENVARK_TOKEN or ENVARK_CLIENT_ID with ENVARK_CLIENT_SECRET.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/certfiles"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/daemon"
	"github.com/FooFishes/EnvArk/internal/agent/secretstore"
)

func main() {
	var verbose bool
	root := &cobra.Command{
		Use:           "envarkd",
		Short:         "EnvArk 本地守护进程：托管已绑定项目的 .env 并实时同步",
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
				StatePath: filepath.Join(stateDir, "links.json"),
				Certs:     &certfiles.List{Path: certfiles.ListPath(stateDir)},
			}
			return d.Run(ctx)
		},
	}
	root.Flags().BoolVarP(&verbose, "verbose", "v", false, "输出调试日志")
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "envarkd:", err)
		os.Exit(1)
	}
}
