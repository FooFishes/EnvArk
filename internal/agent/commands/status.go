package commands

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
)

func (e *env) statusCmd(f *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "显示登录、项目绑定与 envarkd 的同步状态",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := e.stdout
			dir, cfg, err := e.binding()
			if err != nil {
				return err
			}
			server, serverErr := e.serverFor(f, cfg)
			if serverErr != nil {
				fmt.Fprintln(out, "服务端：—")
			} else {
				fmt.Fprintf(out, "服务端：%s\n", server)
				fmt.Fprintf(out, "凭据：%s\n", e.credentialLine(server))
			}

			if cfg == nil {
				fmt.Fprintln(out, "项目：—（当前目录没有 .envark.yaml）")
			} else {
				fmt.Fprintf(out, "项目：%s/%s，默认环境 %s，文件夹 %s\n", cfg.Org, cfg.Project, cfg.Environment, cfg.FolderOrRoot())
				fmt.Fprintf(out, "绑定文件：%s\n", dir)
			}

			res, err := ipc.Call(cmd.Context(), ipc.Request{Op: ipc.OpStatus})
			switch {
			case errors.Is(err, ipc.ErrNotRunning):
				fmt.Fprintln(out, "envarkd：没有运行")
				return nil
			case err != nil:
				return err
			}
			d := res.Daemon
			state := "运行中"
			if d.Locked {
				state = "已锁屏，密钥文件已清除，解锁后重写"
			}
			fmt.Fprintf(out, "envarkd：%s（进程 %d，版本 %s），密钥文件位于 %s\n", state, d.PID, d.Version, d.Store)
			found := false
			for _, l := range res.Links {
				if l.Dir != dir {
					continue
				}
				found = true
				live := "实时同步已断开，正在重连"
				if l.Live {
					live = "实时同步已连接"
				}
				synced := "—"
				if l.SyncedAt != nil {
					synced = l.SyncedAt.Local().Format(time.DateTime)
				}
				fmt.Fprintf(out, "托管 .env：%s → %s\n", l.EnvFile, l.Target)
				if l.SecretsDir != "" {
					fmt.Fprintf(out, "Docker Compose 文件密钥：%s → %s\n", l.SecretsDir, l.SecretsTarget)
				}
				fmt.Fprintf(out, "%d 个键，最近同步 %s，%s\n", l.Keys, synced, live)
				if l.Error != "" {
					fmt.Fprintf(out, "最近一次同步失败：%s\n", l.Error)
				}
				for _, n := range l.Notices {
					fmt.Fprintf(out, "注意：%s\n", n)
				}
			}
			if cfg != nil && !found {
				fmt.Fprintln(out, "托管 .env：—（执行 envark link 开始托管）")
			}
			if n := len(res.Links); n > 0 {
				fmt.Fprintf(out, "envarkd 共托管 %d 个项目目录\n", n)
			}
			return nil
		},
	}
}

// credentialLine says what envark signs in with, without contacting the server.
func (e *env) credentialLine(server string) string {
	for _, v := range []struct{ name, label string }{
		{creds.EnvToken, "ENVARK_TOKEN（机器身份）"},
		{creds.EnvClientID, "AppRole（ENVARK_CLIENT_ID）"},
		{creds.EnvOIDCToken, "OIDC 联邦认证（ENVARK_OIDC_TOKEN）"},
		{creds.EnvOIDCTokenFile, "OIDC 联邦认证（ENVARK_OIDC_TOKEN_FILE）"},
	} {
		if e.getenv(v.name) != "" {
			return v.label
		}
	}
	if e.getenv("ACTIONS_ID_TOKEN_REQUEST_URL") != "" {
		return "GitHub Actions OIDC 联邦认证"
	}
	saved, err := creds.Load(server)
	switch {
	case errors.Is(err, creds.ErrNotLoggedIn):
		return "未登录（执行 envark login）"
	case err != nil:
		return "无法读取系统钥匙串：" + err.Error()
	}
	return fmt.Sprintf("命令行登录，账号 %s，设备 %s", saved.Username, saved.DeviceName)
}
