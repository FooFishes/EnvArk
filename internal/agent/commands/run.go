package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/dotenv"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/runenv"
)

type targetFlags struct {
	org, project, env, folder string
}

func (t *targetFlags) register(cmd *cobra.Command, withEnv bool) {
	cmd.Flags().StringVar(&t.org, "org", "", i18n.T("Organization slug (default: .envark.yaml or ENVARK_ORG; optional when your login belongs to a single organization)", "组织标识（默认取 .envark.yaml 或 ENVARK_ORG；命令行登录只属于一个组织时可省略）"))
	cmd.Flags().StringVarP(&t.project, "project", "p", "", i18n.T("Project name (default: .envark.yaml)", "项目名称（默认取 .envark.yaml）"))
	if withEnv {
		cmd.Flags().StringVarP(&t.env, "env", "e", "", i18n.T("Environment (default: the one in .envark.yaml)", "环境（默认取 .envark.yaml 的默认环境）"))
	}
	cmd.Flags().StringVar(&t.folder, "folder", "", i18n.T("Only the secrets in this folder and its subfolders (default: .envark.yaml, or /)", "只取该文件夹及其子文件夹中的键（默认取 .envark.yaml，否则 /）"))
}

// target merges .envark.yaml, ENVARK_ORG and the flags.
func (e *env) target(f *rootFlags, t *targetFlags) (*project.Config, error) {
	_, cur, err := e.binding()
	if err != nil {
		return nil, err
	}
	cfg := &project.Config{}
	if cur != nil {
		*cfg = *cur
	}
	if o := e.getenv(creds.EnvOrg); o != "" && cfg.Org == "" {
		cfg.Org = o
	}
	for _, s := range []struct {
		dst *string
		v   string
	}{{&cfg.Org, t.org}, {&cfg.Project, t.project}, {&cfg.Environment, t.env}, {&cfg.Folder, t.folder}} {
		if s.v != "" {
			*s.dst = s.v
		}
	}
	if cfg.Server, err = e.serverFor(f, cur); err != nil {
		return nil, err
	}
	switch {
	case cfg.Project == "":
		return nil, i18n.NewError("no project: run this in a linked project directory, or use --project", "没有项目：在已绑定的项目目录中执行，或用 --project 指定")
	case cfg.Environment == "":
		return nil, i18n.NewError("no environment: use --env", "没有环境：用 --env 指定")
	}
	return cfg, nil
}

// orgFor fills in the organization when none was given: a command-line
// login that belongs to exactly one organization uses it, as envark link
// does. Machine credentials always name their organization.
func (e *env) orgFor(ctx context.Context, cfg *project.Config, c *api.Client, kind creds.Kind) error {
	if cfg.Org != "" {
		return nil
	}
	if kind != creds.KindLogin {
		return i18n.NewError("no organization: run this in a linked project directory, or use --org", "没有组织：在已绑定的项目目录中执行，或用 --org 指定")
	}
	who, err := c.Whoami(ctx)
	if err != nil {
		return explain(err, nil)
	}
	if len(who.Orgs) != 1 {
		return i18n.Errorf("choose an organization with --org: %s", "用 --org 指定组织：%s", orgList(who.Orgs))
	}
	cfg.Org = who.Orgs[0].Slug
	return nil
}

// prepared is the variables of an environment, with its file values
// written to a private temporary directory.
type prepared struct {
	cfg  *project.Config
	vars []dotenv.Var
	dir  string
}

func (p *prepared) cleanup() {
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
	}
}

func (e *env) prepare(ctx context.Context, f *rootFlags, t *targetFlags) (*prepared, error) {
	cfg, err := e.target(f, t)
	if err != nil {
		return nil, err
	}
	c, kind, err := e.signedClient(cfg.Server, cfg.Org)
	if err != nil {
		return nil, err
	}
	if err := e.orgFor(ctx, cfg, c, kind); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	values, err := c.ReadValues(ctx, cfg.Org, cfg.Project, cfg.Environment, cfg.FolderOrRoot())
	if err != nil {
		return nil, explain(err, cfg)
	}
	dir, err := runenv.TempDir()
	if err != nil {
		return nil, err
	}
	p := &prepared{cfg: cfg, dir: dir}
	vars := runenv.FromValues(values.Values, filepath.Join(dir, "files"))
	if err := runenv.WriteFiles(filepath.Join(dir, "files"), vars.Files); err != nil {
		p.cleanup()
		return nil, err
	}
	p.vars = vars.Vars
	e.warn(values, vars)
	return p, nil
}

// warn tells, on stderr, which keys did not become variables.
func (e *env) warn(values *api.Values, vars runenv.Vars) {
	for _, w := range runenv.Warnings(values.UnreadableKeys(), vars.Skipped, i18n.Textf("not injected", "未注入")) {
		fmt.Fprintf(e.stderr, i18n.T("envark: %s\n", "envark：%s\n"), w)
	}
}

func (e *env) runCmd(f *rootFlags) *cobra.Command {
	t := &targetFlags{}
	cmd := &cobra.Command{
		Use:   "run [flags] -- <cmd> [args...]",
		Short: i18n.T("Run a command with secrets as environment variables", "把所选环境的密钥注入为环境变量并运行一条命令，返回命令的退出码"),
		Long: i18n.T(`Inject environment variables for a single command; envarkd is not needed.
File values such as certificates are written to temporary files, with the variable holding
the path; the files are deleted when the command ends.
In CI, set ENVARK_SERVER and ENVARK_TOKEN (or ENVARK_CLIENT_ID and ENVARK_CLIENT_SECRET, or
grant id-token: write in GitHub Actions).`, `只为一条命令注入环境变量，不需要 envarkd。
文件类型的值（例如证书）写入临时文件，变量保存文件路径，命令结束后删除。
CI 中设置 ENVARK_SERVER 与 ENVARK_TOKEN（或 ENVARK_CLIENT_ID 与 ENVARK_CLIENT_SECRET，或开启 GitHub Actions 的 id-token: write）即可使用。`),
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() != 0 {
				return i18n.NewError("put the command after --, e.g. envark run -- npm start", "命令写在 -- 之后，例如 envark run -- npm start")
			}
			p, err := e.prepare(cmd.Context(), f, t)
			if err != nil {
				return err
			}
			defer p.cleanup()
			env := runenv.Environ(os.Environ(), p.vars, creds.SecretVariables...)
			code, err := runenv.Run(runenv.Command{Path: args[0], Args: args[1:], Env: env, Stdin: e.stdin, Stdout: e.stdout, Stderr: e.stderr})
			if err != nil {
				fmt.Fprintf(e.stderr, i18n.T("envark: %v\n", "envark：%v\n"), err)
			}
			return exitCode(code)
		},
	}
	t.register(cmd, true)
	return cmd
}

func (e *env) activateCmd(f *rootFlags) *cobra.Command {
	t := &targetFlags{}
	var shell string
	cmd := &cobra.Command{
		Use:   "activate [env]",
		Short: i18n.T("Open a subshell with the secrets of an environment", "开启带密钥的子 Shell，提示符显示项目与环境，exit 退出后清除临时文件"),
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if active := e.getenv(runenv.EnvActive); active != "" {
				return i18n.Errorf("already in an envark session for %s; run exit to leave it first", "已在 %s 的 envark 会话中，先执行 exit 退出", active)
			}
			if len(args) == 1 {
				t.env = args[0]
			}
			sh := runenv.DetectShell(e.getenv)
			if shell != "" {
				var err error
				if sh, err = runenv.ParseShell(shell); err != nil {
					return err
				}
			}
			p, err := e.prepare(cmd.Context(), f, t)
			if err != nil {
				return err
			}
			defer p.cleanup()
			label := p.cfg.Project + "/" + p.cfg.Environment
			startDir := filepath.Join(p.dir, "shell")
			if err := os.MkdirAll(startDir, 0o700); err != nil {
				return err
			}
			plan := runenv.PromptPlan(sh, label, startDir, e.getenv)
			for name, body := range plan.Files {
				if err := os.WriteFile(filepath.Join(startDir, name), []byte(body), 0o600); err != nil {
					return err
				}
			}
			vars := append(p.vars, dotenv.Var{Name: runenv.EnvActive, Value: label})
			env := append(runenv.Environ(os.Environ(), vars, creds.SecretVariables...), plan.Env...)
			fmt.Fprintf(e.stdout, i18n.T("Entered %s with %s; run exit to leave\n", "已进入 %s（%s），执行 exit 退出\n"), label, secretCount(len(p.vars)))
			code, err := runenv.Run(runenv.Command{Path: plan.Path, Args: plan.Args, Env: env, Stdin: e.stdin, Stdout: e.stdout, Stderr: e.stderr})
			p.cleanup()
			if err != nil {
				return i18n.Errorf("can't start %s: %w", "无法启动 %s：%w", sh.Path, err)
			}
			fmt.Fprintf(e.stdout, i18n.T("Left %s; temporary files deleted\n", "已退出 %s，临时文件已删除\n"), label)
			if code != 0 {
				return exitCode(code)
			}
			return nil
		},
	}
	t.register(cmd, false)
	cmd.Flags().StringVar(&shell, "shell", "", i18n.T("Shell to use: bash, zsh, fish, sh, pwsh or powershell (default: $SHELL, or PowerShell on Windows)", "使用的 Shell：bash、zsh、fish、sh、pwsh 或 powershell（默认取 $SHELL，Windows 上为 PowerShell）"))
	return cmd
}
