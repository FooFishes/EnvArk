package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
)

func (e *env) loginCmd(f *rootFlags) *cobra.Command {
	var noBrowser bool
	var device string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "在浏览器中确认后登录，凭据保存在系统钥匙串中",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, cfg, err := e.binding()
			if err != nil {
				return err
			}
			server, err := e.serverFor(f, cfg)
			if err != nil {
				return err
			}
			// Refuse before the developer confirms anything in the browser.
			if err := creds.Probe(); err != nil {
				return fmt.Errorf("系统没有可用的钥匙串（Windows 凭据管理器、macOS 钥匙串或 Linux Secret Service），登录凭据不会写入明文文件（%v）", err)
			}
			if device == "" {
				device = creds.DeviceName()
			}
			return e.login(cmd.Context(), server, device, noBrowser)
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "不打开浏览器，只显示确认页网址与短码")
	cmd.Flags().StringVar(&device, "device", "", "确认页与个人设置中显示的设备名称（默认取主机名）")
	return cmd
}

func (e *env) login(ctx context.Context, server, device string, noBrowser bool) error {
	c := api.New(server, nil)
	d, err := c.StartDeviceLogin(ctx, device)
	if err != nil {
		if api.Code(err) == "rate_limited" {
			return errors.New("登录请求过于频繁，稍后再试")
		}
		return fmt.Errorf("无法连接 %s：%w", server, err)
	}
	out := e.stdout
	complete := c.URL(d.VerificationURIComplete)
	opened := !noBrowser && e.openBrowser(complete) == nil
	if opened {
		fmt.Fprintf(out, "已在浏览器中打开确认页。\n短码：%s\n核对确认页上的短码与此处一致后，点击「允许」。\n浏览器没有打开时，访问 %s\n", d.UserCode, complete)
	} else {
		fmt.Fprintf(out, "在任意设备的浏览器中打开 %s\n登录 Web 控制台后输入短码：%s\n", c.URL(d.VerificationURI), d.UserCode)
	}
	fmt.Fprintf(out, "正在等待确认（%d 分钟内有效）…\n", max(1, d.ExpiresIn/60))

	login, err := c.WaitDeviceLogin(ctx, d)
	switch {
	case errors.Is(err, api.ErrLoginDenied):
		return errors.New("登录已被拒绝")
	case errors.Is(err, api.ErrLoginExpired):
		return errors.New("短码已过期：重新执行 envark login")
	case err != nil:
		return err
	}

	previous, _ := creds.Load(server)
	saved := creds.Saved{Token: login.AccessToken, Username: login.User.Username, DeviceID: login.Device.ID, DeviceName: login.Device.Name}
	if err := creds.Save(server, saved); err != nil {
		// Do not leave a working token nobody holds.
		_ = api.New(server, api.StaticToken(login.AccessToken)).Logout(ctx)
		return fmt.Errorf("登录凭据无法写入系统钥匙串，登录已撤销（%v）", err)
	}
	if previous != nil && previous.Token != login.AccessToken {
		_ = api.New(server, api.StaticToken(previous.Token)).Logout(ctx)
	}
	_ = creds.RememberServer(server)

	fmt.Fprintf(out, "已登录 %s，账号 %s\n", server, userLabel(login.User))
	fmt.Fprintf(out, "组织：%s\n", orgList(login.Orgs))
	return nil
}

func userLabel(u api.User) string {
	if u.DisplayName != "" && u.DisplayName != u.Username {
		return fmt.Sprintf("%s（%s）", u.Username, u.DisplayName)
	}
	return u.Username
}

func orgList(orgs []api.Org) string {
	if len(orgs) == 0 {
		return "—"
	}
	parts := make([]string, len(orgs))
	for i, o := range orgs {
		parts[i] = o.Slug
		if o.Name != "" && o.Name != o.Slug {
			parts[i] = fmt.Sprintf("%s（%s）", o.Slug, o.Name)
		}
	}
	return strings.Join(parts, "、")
}

func (e *env) logoutCmd(f *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "退出登录：删除钥匙串中的凭据，本设备的命令行登录同时失效",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, cfg, err := e.binding()
			if err != nil {
				return err
			}
			server, err := e.serverFor(f, cfg)
			if err != nil {
				return err
			}
			saved, err := creds.Load(server)
			if errors.Is(err, creds.ErrNotLoggedIn) {
				fmt.Fprintf(e.stdout, "没有登录 %s\n", server)
				return nil
			}
			if err != nil {
				return err
			}
			serverErr := api.New(server, api.StaticToken(saved.Token)).Logout(cmd.Context())
			if err := creds.Delete(server); err != nil {
				return err
			}
			_ = creds.ForgetServer(server)
			if serverErr != nil && api.Status(serverErr) != 401 {
				fmt.Fprintf(e.stdout, "已删除钥匙串中的凭据。服务端没有确认退出（%v），可在 Web 控制台「个人设置」中吊销设备 %s\n", serverErr, saved.DeviceName)
				return nil
			}
			fmt.Fprintf(e.stdout, "已退出 %s，本设备的命令行登录已失效\n", server)
			return nil
		},
	}
}

func (e *env) whoamiCmd(f *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "显示当前使用的账号或机器身份",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, cfg, err := e.binding()
			if err != nil {
				return err
			}
			server, err := e.serverFor(f, cfg)
			if err != nil {
				return err
			}
			org := ""
			if cfg != nil {
				org = cfg.Org
			}
			c, kind, err := e.signedClient(server, org)
			if err != nil {
				return err
			}
			out := e.stdout
			if kind != creds.KindLogin {
				info, err := c.MachineToken(cmd.Context())
				if err != nil {
					return explain(err, nil)
				}
				fmt.Fprintf(out, "服务端：%s\n机器身份：%s（%s，%s）\n组织：%s\n令牌到期：%s\n",
					server, info.Identity.Name, info.Identity.Kind, kind, info.Org, info.ExpiresAt.Local().Format("2006-01-02 15:04"))
				return nil
			}
			who, err := c.Whoami(cmd.Context())
			if err != nil {
				return explain(err, nil)
			}
			fmt.Fprintf(out, "服务端：%s\n账号：%s\n组织：%s\n设备：%s（%s 登录）\n",
				server, userLabel(who.User), orgList(who.Orgs), who.Device.Name, who.Device.CreatedAt.Local().Format("2006-01-02 15:04"))
			return nil
		},
	}
}
