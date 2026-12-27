package commands

import (
	"errors"
	"fmt"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
)

func (e *env) statusCmd(f *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: i18n.T("Show login, project and sync status", "显示登录、项目绑定与 envarkd 的同步状态"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := e.stdout
			dir, cfg, err := e.binding()
			if err != nil {
				return err
			}
			server, serverErr := e.serverFor(f, cfg)
			if serverErr != nil {
				fmt.Fprintln(out, i18n.T("Server: —", "服务端：—"))
			} else {
				fmt.Fprintf(out, i18n.T("Server: %s\n", "服务端：%s\n"), server)
				fmt.Fprintf(out, i18n.T("Credentials: %s\n", "凭据：%s\n"), e.credentialLine(server))
			}

			if cfg == nil {
				fmt.Fprintln(out, i18n.T("Project: — (no .envark.yaml in this directory)", "项目：—（当前目录没有 .envark.yaml）"))
			} else {
				fmt.Fprintf(out, i18n.T("Project: %s/%s, default environment %s, folder %s\n", "项目：%s/%s，默认环境 %s，文件夹 %s\n"), cfg.Org, cfg.Project, cfg.Environment, cfg.FolderOrRoot())
				fmt.Fprintf(out, i18n.T("Linked in: %s\n", "绑定文件：%s\n"), dir)
			}

			res, err := ipc.Call(cmd.Context(), ipc.Request{Op: ipc.OpStatus})
			switch {
			case errors.Is(err, ipc.ErrNotRunning):
				fmt.Fprintln(out, i18n.T("envarkd: not running", "envarkd：没有运行"))
				return nil
			case err != nil:
				return err
			}
			d := res.Daemon
			state := i18n.T("running", "运行中")
			if d.Locked {
				state = i18n.T("screen locked; secret files are wiped and will be written again on unlock", "已锁屏，密钥文件已清除，解锁后重写")
			}
			fmt.Fprintf(out, i18n.T("envarkd: %s (PID %d, version %s), secret files in %s\n", "envarkd：%s（进程 %d，版本 %s），密钥文件位于 %s\n"), state, d.PID, d.Version, d.Store)
			found := false
			for _, l := range res.Links {
				if l.Dir != dir {
					continue
				}
				found = true
				live := i18n.T("live sync disconnected, reconnecting", "实时同步已断开，正在重连")
				if l.Live {
					live = i18n.T("live sync connected", "实时同步已连接")
				}
				synced := "—"
				if l.SyncedAt != nil {
					synced = l.SyncedAt.Local().Format(time.DateTime)
				}
				fmt.Fprintf(out, i18n.T("Managed .env: %s → %s\n", "托管 .env：%s → %s\n"), l.EnvFile, l.Target)
				if l.SecretsDir != "" {
					fmt.Fprintf(out, i18n.T("Docker Compose file secrets: %s → %s\n", "Docker Compose 文件密钥：%s → %s\n"), l.SecretsDir, l.SecretsTarget)
				}
				fmt.Fprintf(out, i18n.T("%s, last synced %s, %s\n", "%s，最近同步 %s，%s\n"), secretCount(l.Keys), synced, live)
				if l.Error != "" {
					fmt.Fprintf(out, i18n.T("Last sync failed: %s\n", "最近一次同步失败：%s\n"), l.Error)
				}
				for _, n := range l.Notices {
					fmt.Fprintf(out, i18n.T("Note: %s\n", "注意：%s\n"), n)
				}
			}
			if cfg != nil && !found {
				fmt.Fprintln(out, i18n.T("Managed .env: — (run envark link to start)", "托管 .env：—（执行 envark link 开始托管）"))
			}
			if n := len(res.Links); n > 0 {
				fmt.Fprintln(out, i18n.T(
					"envarkd manages "+i18n.Count(n, "project directory", "project directories"),
					fmt.Sprintf("envarkd 共托管 %d 个项目目录", n)))
			}
			return nil
		},
	}
}

// credentialLine says what envark signs in with, without contacting the server.
func (e *env) credentialLine(server string) string {
	for _, v := range []struct{ name, label string }{
		{creds.EnvToken, i18n.T("ENVARK_TOKEN (machine identity)", "ENVARK_TOKEN（机器身份）")},
		{creds.EnvClientID, i18n.T("AppRole (ENVARK_CLIENT_ID)", "AppRole（ENVARK_CLIENT_ID）")},
		{creds.EnvOIDCToken, i18n.T("OIDC federation (ENVARK_OIDC_TOKEN)", "OIDC 联邦认证（ENVARK_OIDC_TOKEN）")},
		{creds.EnvOIDCTokenFile, i18n.T("OIDC federation (ENVARK_OIDC_TOKEN_FILE)", "OIDC 联邦认证（ENVARK_OIDC_TOKEN_FILE）")},
	} {
		if e.getenv(v.name) != "" {
			return v.label
		}
	}
	if e.getenv("ACTIONS_ID_TOKEN_REQUEST_URL") != "" {
		return i18n.T("GitHub Actions OIDC federation", "GitHub Actions OIDC 联邦认证")
	}
	saved, err := creds.Load(server)
	switch {
	case errors.Is(err, creds.ErrNotLoggedIn):
		return i18n.T("not logged in (run envark login)", "未登录（执行 envark login）")
	case err != nil:
		return i18n.Sprintf("can't read the system keychain: %v", "无法读取系统钥匙串：%v", err)
	}
	return i18n.Sprintf("command-line login, account %s, device %s", "命令行登录，账号 %s，设备 %s", saved.Username, saved.DeviceName)
}
