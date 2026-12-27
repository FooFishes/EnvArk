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

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/clilang"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/usererr"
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
	fmt.Fprintf(e.stderr, i18n.T("%s: %v\n", "%s：%v\n"), root.Name(), clilang.Error(err))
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
		Short: i18n.T("EnvArk command line: log in, link projects, and hand secrets to your apps", "EnvArk 命令行工具：登录、绑定项目，并把密钥交给应用程序"),
		Long: name + i18n.T(` hands the secrets in EnvArk to your local apps. All three ways read the same secrets:
  envark link            a managed .env, kept in sync by envarkd
  envark activate [env]  a subshell with the secrets in its environment
  envark run -- <cmd>    environment variables for a single command, no envarkd needed

envark kms signs and encrypts with the KMS keys in EnvArk; private signing keys never leave
the server.

In CI and on servers, use a machine identity: set ENVARK_TOKEN, or ENVARK_CLIENT_ID and
ENVARK_CLIENT_SECRET. In GitHub Actions, id-token: write is all OIDC federation needs.

Messages follow the language of your system; set ENVARK_LANG to en or zh-CN to choose.`, ` 把 EnvArk 中的密钥交给本地应用程序，三种方式读到的密钥完全相同：
  envark link            托管 .env，由 envarkd 维护并实时同步
  envark activate [env]  开启带密钥的子 Shell
  envark run -- <cmd>    只为一条命令注入环境变量，不需要 envarkd

envark kms 用 EnvArk 中的 KMS 密钥签名与加解密，签名私钥不离开服务端。

CI 与服务器上用机器身份：设置 ENVARK_TOKEN，或 ENVARK_CLIENT_ID 与 ENVARK_CLIENT_SECRET，
GitHub Actions 中开启 id-token: write 即可用 OIDC 联邦认证。

提示文字跟随系统语言，也可以把 ENVARK_LANG 设为 en 或 zh-CN 来指定。`),
		Version:       api.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&f.server, "server", "", i18n.T("Server address, e.g. https://envark.example.com (default: ENVARK_SERVER, .envark.yaml or your last login)", "服务端地址，例如 https://envark.example.com（默认取 ENVARK_SERVER、.envark.yaml 或上次登录的地址）"))
	root.AddCommand(
		e.loginCmd(f), e.logoutCmd(f), e.whoamiCmd(f),
		e.linkCmd(f), e.unlinkCmd(f),
		e.activateCmd(f), e.runCmd(f),
		e.statusCmd(f),
		e.kmsCmd(f), e.certCmd(f),
	)
	clilang.Localize(root)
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
		return "", i18n.NewError("no server address: use --server, e.g. envark login --server https://envark.example.com", "没有服务端地址：用 --server 指定，例如 envark login --server https://envark.example.com")
	}
	s = project.NormalizeServer(s)
	if err := project.ValidServer(s); err != nil {
		return "", i18n.Errorf("server address %s is not an http(s) URL", "服务端地址 %s 不是 http(s) 地址", s)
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
				return nil, "", i18n.Errorf("not logged in to %s; run envark login first", "没有登录 %s：先执行 envark login", server)
			}
			return nil, "", err
		}
		src, kind = &creds.KeychainToken{Server: server}, creds.KindLogin
	}
	c.Auth = src
	return c, kind, nil
}

// explain turns server errors into messages that name the cause.
func explain(err error, cfg *project.Config) error { return usererr.Server(err, cfg) }
