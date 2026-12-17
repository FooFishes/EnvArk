// Package commands is the envark command line (also installed as eva).
package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
	"github.com/FooFishes/EnvArk/internal/agent/project"
)

// exitCode ends envark with a code without printing anything, e.g. the
// code of the program `envark run` started.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

// env holds what the commands read from outside, so tests can replace it.
type env struct {
	getenv func(string) string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	wd     func() (string, error)
	// openBrowser opens a page, or fails when there is no browser.
	openBrowser func(string) error
	// ensureDaemon starts envarkd when it does not run; nil leaves it alone.
	ensureDaemon func(context.Context) error
}

// Execute runs envark and returns the process exit code.
func Execute(ctx context.Context, args []string) int {
	e := &env{
		getenv: os.Getenv, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
		wd: os.Getwd, openBrowser: openBrowser,
	}
	e.ensureDaemon = func(ctx context.Context) error {
		_, err := e.callDaemon(ctx, ipc.Request{Op: ipc.OpStatus})
		return err
	}
	return e.execute(ctx, args)
}

func (e *env) execute(ctx context.Context, args []string) int {
	root := e.root(filepath.Base(args[0]))
	root.SetArgs(args[1:])
	root.SetIn(e.stdin)
	root.SetOut(e.stdout)
	root.SetErr(e.stderr)
	err := root.ExecuteContext(ctx)
	var code exitCode
	switch {
	case err == nil:
		return 0
	case errors.As(err, &code):
		return int(code)
	}
	fmt.Fprintf(e.stderr, "%s: %v\n", root.Name(), err)
	return 1
}

type rootFlags struct {
	server string
}

func (e *env) root(name string) *cobra.Command {
	name = strings.TrimSuffix(name, ".exe")
	if name != "eva" {
		name = "envark"
	}
	f := &rootFlags{}
	root := &cobra.Command{
		Use:   name,
		Short: "EnvArk 命令行工具：登录、绑定项目，并把密钥交给应用程序",
		Long: name + ` 把 EnvArk 中的密钥交给本地应用程序，三种方式读到的密钥完全相同：
  envark link            托管 .env，由 envarkd 维护并实时同步
  envark activate [env]  开启带密钥的子 Shell
  envark run -- <cmd>    只为一条命令注入环境变量，不需要 envarkd

envark kms 用 EnvArk 中的 KMS 密钥签名与加解密，签名私钥不离开服务端。

CI 与服务器上用机器身份：设置 ENVARK_TOKEN，或 ENVARK_CLIENT_ID 与 ENVARK_CLIENT_SECRET，
GitHub Actions 中开启 id-token: write 即可用 OIDC 联邦认证。`,
		Version:       api.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&f.server, "server", "", "服务端地址，例如 https://envark.example.com（默认取 ENVARK_SERVER、.envark.yaml 或上次登录的地址）")
	root.AddCommand(
		e.loginCmd(f), e.logoutCmd(f), e.whoamiCmd(f),
		e.linkCmd(f), e.unlinkCmd(f),
		e.activateCmd(f), e.runCmd(f),
		e.statusCmd(f),
		e.kmsCmd(f), e.certCmd(f),
	)
	return root
}

// workDir is the current directory.
func (e *env) workDir() (string, error) { return e.wd() }

// binding finds .envark.yaml from the current directory upwards; dir is ""
// and cfg nil when there is none.
func (e *env) binding() (dir string, cfg *project.Config, err error) {
	wd, err := e.workDir()
	if err != nil {
		return "", nil, err
	}
	dir, cfg, err = project.Find(wd)
	if errors.Is(err, project.ErrNotFound) {
		return "", nil, nil
	}
	return dir, cfg, err
}

// serverFor picks the server: --server, ENVARK_SERVER, .envark.yaml, then
// the server of the last login.
func (e *env) serverFor(f *rootFlags, cfg *project.Config) (string, error) {
	s := f.server
	if s == "" {
		s = e.getenv(creds.EnvServer)
	}
	if s == "" && cfg != nil {
		s = cfg.Server
	}
	if s == "" {
		s = creds.LastServer()
	}
	if s == "" {
		return "", errors.New("没有服务端地址：用 --server 指定，例如 envark login --server https://envark.example.com")
	}
	s = project.NormalizeServer(s)
	if err := project.ValidServer(s); err != nil {
		return "", fmt.Errorf("服务端地址 %s 不是 http(s) 地址", s)
	}
	return s, nil
}

// signedClient returns a client for the server with the credentials in
// force: machine-mode variables first, then the keychain login.
func (e *env) signedClient(server, org string) (*api.Client, creds.Kind, error) {
	c := api.New(server, nil)
	src, kind, ok, err := creds.Machine(e.getenv, c, org)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		if _, err := creds.Load(server); err != nil {
			if errors.Is(err, creds.ErrNotLoggedIn) {
				return nil, "", fmt.Errorf("没有登录 %s：先执行 envark login", server)
			}
			return nil, "", err
		}
		src, kind = &creds.KeychainToken{Server: server}, creds.KindLogin
	}
	c.Auth = src
	return c, kind, nil
}

// explain turns server errors into messages that name the cause.
func explain(err error, cfg *project.Config) error {
	if err == nil {
		return nil
	}
	switch api.Code(err) {
	case "unauthenticated":
		return errors.New("登录已失效或已被吊销：重新执行 envark login")
	case "cli_not_allowed", "machine_not_allowed":
		return errors.New("当前凭据不能执行此操作")
	case "reauth_required":
		return errors.New("这个操作需要重新验证身份，只能在 Web 控制台执行")
	case "forbidden":
		return errors.New("没有读取这个环境的权限")
	case "not_found":
		if cfg != nil {
			return fmt.Errorf("找不到组织 %s 中的项目 %s 或环境 %s，或没有查看权限", cfg.Org, cfg.Project, cfg.Environment)
		}
		return errors.New("找不到所指的项目或环境，或没有查看权限")
	case "folder_not_found":
		return errors.New("绑定的文件夹不存在")
	case "sealed":
		return errors.New("服务端尚未解封，暂时无法读取密钥")
	case "invalid_credentials":
		return errors.New("机器身份的 Client ID 或 Secret 不正确")
	case "ip_not_allowed":
		return errors.New("本机地址不在机器身份的 IP 白名单内")
	case "approle_expired":
		return errors.New("AppRole 已过期")
	case "oidc_token_invalid", "oidc_claims_mismatch", "oidc_rule_ambiguous":
		return fmt.Errorf("OIDC 联邦认证失败：%v", err)
	}
	if api.Status(err) == 401 {
		return errors.New("登录已失效：重新执行 envark login")
	}
	return err
}
