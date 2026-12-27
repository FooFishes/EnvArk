package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/daemon"
	"github.com/FooFishes/EnvArk/internal/agent/gitexclude"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/rundir"
	"github.com/FooFishes/EnvArk/internal/agent/secretstore"
)

// errDevMode is shown when Windows cannot create the .env link.
var errDevMode = i18n.NewError("Windows Developer Mode is off, so the .env link can't be created in the project directory. Nothing was written. Turn on Developer Mode (Settings > System > For developers), or use envark run or envark activate instead", "Windows 未开启开发者模式，无法在项目目录创建 .env 软链接，没有写入任何文件。开启开发者模式（设置 → 系统 → 开发者选项），或改用 envark run 与 envark activate")

type linkFlags struct {
	org, project, env, folder, envFile, secretsDir string
}

func (e *env) linkCmd(f *rootFlags) *cobra.Command {
	lf := &linkFlags{}
	cmd := &cobra.Command{
		Use:   "link",
		Short: i18n.T("Link this directory to a project and keep its .env in sync", "绑定当前目录与项目环境，由 envarkd 托管 .env 并实时同步"),
		Long: i18n.T(`Link the current directory to an EnvArk project and environment: writes .envark.yaml (no
secret values; commit it), adds .env to .git/info/exclude, and lets envarkd maintain the
.env symlink.
An existing .envark.yaml is used as it is, so teammates only need to run envark link once
after cloning the project.`, `把当前目录绑定到 EnvArk 的项目与环境：写入 .envark.yaml（不含任何密钥值，提交进 Git 仓库），
把 .env 写入 .git/info/exclude，再交给 envarkd 维护 .env 软链接。
已有 .envark.yaml 时直接沿用其中的绑定，团队成员克隆项目后执行一次 envark link 即可。`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return e.link(cmd.Context(), f, lf)
		},
	}
	cmd.Flags().StringVar(&lf.org, "org", "", i18n.T("Organization slug (optional when you belong to a single organization)", "组织标识（只属于一个组织时可省略）"))
	cmd.Flags().StringVarP(&lf.project, "project", "p", "", i18n.T("Project name", "项目名称"))
	cmd.Flags().StringVarP(&lf.env, "env", "e", "", i18n.T("Default environment, e.g. dev", "默认环境，例如 dev"))
	cmd.Flags().StringVar(&lf.folder, "folder", "", i18n.T("Only the secrets in this folder and its subfolders, e.g. /api (default: /)", "只取该文件夹及其子文件夹中的键，例如 /api（默认 /）"))
	cmd.Flags().StringVar(&lf.envFile, "env-file", "", i18n.T("Where to put the .env symlink, relative to the project directory (default: .env)", ".env 软链接相对项目目录的位置（默认 .env）"))
	cmd.Flags().StringVar(&lf.secretsDir, "secrets-dir", "", i18n.T("Also write each secret to a file of its own in this directory, for Docker Compose file secrets, e.g. secrets", "另把每个密钥写成该目录中的一个文件，供 Docker Compose 的文件密钥使用，例如 secrets"))
	return cmd
}

func (e *env) link(ctx context.Context, f *rootFlags, lf *linkFlags) error {
	// Without Developer Mode nothing is written, .envark.yaml included.
	if err := secretstore.SymlinksAllowed(); errors.Is(err, secretstore.ErrDevModeOff) {
		return errDevMode
	}
	dir, cfg, err := e.binding()
	if err != nil {
		return err
	}
	if dir == "" {
		if dir, err = e.workDir(); err != nil {
			return err
		}
	}
	next, err := e.linkConfig(ctx, f, cfg, lf)
	if err != nil {
		return err
	}
	// A regular .env (or certificate, or secrets directory) stays where it
	// is, and nothing is written: .envark.yaml and the Git exclusion would
	// otherwise hide the developer's own file from Git.
	if p := fileInTheWay(dir, next); p != "" {
		return i18n.Errorf("a regular file is in the way and envarkd won't overwrite it: %s. Move it, then run envark link again", "项目中已有同名的普通文件，envarkd 不会覆盖它：%s。移走该文件后重新执行 envark link", p)
	}
	// Whatever fails from here on, envarkd's refusal included (a password_key
	// that is not in the environment, no permission, a missing certificate,
	// envarkd that cannot start), leaves .envark.yaml and .git/info/exclude
	// as they were: nothing is written unless the link succeeds.
	var written []string
	undo, err := e.writeBinding(dir, cfg, next, &written)
	if err != nil {
		return err
	}
	res, err := e.callDaemon(ctx, ipc.Request{Op: ipc.OpLink, Dir: dir})
	if err == nil && !res.OK {
		err = daemonError(res)
	}
	if err != nil {
		if uerr := undo(); uerr != nil {
			return i18n.Errorf("%w\nrestoring .envark.yaml and .git/info/exclude failed: %v", "%w\n还原 .envark.yaml 与 .git/info/exclude 失败：%v", err, uerr)
		}
		return err
	}
	for _, w := range written {
		fmt.Fprintln(e.stdout, w)
	}
	s := res.Links[0]
	fmt.Fprintf(e.stdout, i18n.T(
		"Linked to %s/%s, environment %s, folder %s: %s\n%s → %s\n",
		"已绑定 %s/%s 的 %s 环境（文件夹 %s），%s\n%s → %s\n"),
		s.Org, s.Project, s.Environment, s.Folder, secretCount(s.Keys), s.EnvFile, s.Target)
	if s.SecretsDir != "" {
		fmt.Fprintf(e.stdout, i18n.T("%s → %s (one file per secret, for Docker Compose file secrets)\n", "%s → %s（每个键一个文件，供 Docker Compose 的文件密钥使用）\n"), s.SecretsDir, s.SecretsTarget)
	}
	for _, n := range s.Notices {
		fmt.Fprintf(e.stdout, i18n.T("Note: %s\n", "注意：%s\n"), n)
	}
	return nil
}

// writeBinding writes .envark.yaml and the Git exclusions of next, noting
// what it wrote. undo puts both files back as they were.
func (e *env) writeBinding(dir string, cur, next *project.Config, written *[]string) (undo func() error, err error) {
	yamlFile := filepath.Join(dir, project.FileName)
	var snaps []*fileSnapshot
	undo = func() error {
		var errs []error
		for i := len(snaps) - 1; i >= 0; i-- {
			errs = append(errs, snaps[i].restore())
		}
		return errors.Join(errs...)
	}
	fail := func(err error) (func() error, error) {
		if uerr := undo(); uerr != nil {
			return nil, i18n.Errorf("%w\nrestoring .envark.yaml and .git/info/exclude failed: %v", "%w\n还原 .envark.yaml 与 .git/info/exclude 失败：%v", err, uerr)
		}
		return nil, err
	}
	if !sameConfig(cur, next) {
		snap, err := takeSnapshot(yamlFile)
		if err != nil {
			return nil, err
		}
		snaps = append(snaps, snap)
		if err := project.Save(dir, next); err != nil {
			return fail(err)
		}
		*written = append(*written, i18n.Sprintf("Wrote %s", "已写入 %s", yamlFile))
	}

	excluded := []string{filepath.Join(dir, filepath.FromSlash(next.EnvFileOrDefault()))}
	for _, ce := range next.Certs {
		excluded = append(excluded, filepath.Join(dir, filepath.FromSlash(ce.Path)))
	}
	if next.SecretsDir != "" {
		excluded = append(excluded, filepath.Join(dir, filepath.FromSlash(next.SecretsDir)))
	}
	_, excludeFile, err := gitexclude.Repository(dir)
	if errors.Is(err, gitexclude.ErrNoRepository) {
		*written = append(*written, i18n.T("Not in a Git repository, so no exclude rule was written", "不在 Git 仓库中，没有写入排除规则"))
		return undo, nil
	}
	if err != nil {
		return fail(i18n.Errorf("writing .git/info/exclude failed: %w", "写入 .git/info/exclude 失败：%w", err))
	}
	snap, err := takeSnapshot(excludeFile)
	if err != nil {
		return fail(i18n.Errorf("writing .git/info/exclude failed: %w", "写入 .git/info/exclude 失败：%w", err))
	}
	snaps = append(snaps, snap)
	added, err := gitexclude.Add(excluded...)
	if err != nil {
		return fail(i18n.Errorf("writing .git/info/exclude failed: %w", "写入 .git/info/exclude 失败：%w", err))
	}
	if len(added) > 0 {
		*written = append(*written, i18n.Sprintf("Added to .git/info/exclude: %s", "已写入 .git/info/exclude：%s", i18n.List(added)))
	}
	return undo, nil
}

// fileSnapshot is a file as it was before envark link wrote it.
type fileSnapshot struct {
	path    string
	existed bool
	data    []byte
	mode    fs.FileMode
	// madeDirs are the parent directories that did not exist yet.
	madeDirs []string
}

func takeSnapshot(path string) (*fileSnapshot, error) {
	s := &fileSnapshot{path: path}
	fi, err := os.Stat(path)
	switch {
	case err == nil:
		if s.data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
		s.existed, s.mode = true, fi.Mode().Perm()
		return s, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil || filepath.Dir(d) == d {
			break
		}
		s.madeDirs = append(s.madeDirs, d)
	}
	return s, nil
}

// restore puts the file back, or removes it and the directories made for it.
func (s *fileSnapshot) restore() error {
	if s.existed {
		return os.WriteFile(s.path, s.data, s.mode)
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, d := range s.madeDirs {
		_ = os.Remove(d) // only when empty
	}
	return nil
}

// fileInTheWay is the first path envarkd would link that already holds
// something other than a link, empty when there is none.
func fileInTheWay(dir string, cfg *project.Config) string {
	paths := []string{cfg.EnvFileOrDefault()}
	for _, ce := range cfg.Certs {
		paths = append(paths, ce.Path)
	}
	if cfg.SecretsDir != "" {
		paths = append(paths, cfg.SecretsDir)
	}
	for _, p := range paths {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if fi, err := os.Lstat(full); err == nil && fi.Mode()&fs.ModeSymlink == 0 {
			return full
		}
	}
	return ""
}

// sameConfig reports whether saving b would change nothing.
func sameConfig(a, b *project.Config) bool {
	return a != nil && a.Server == b.Server && a.Org == b.Org && a.Project == b.Project &&
		a.Environment == b.Environment && a.FolderOrRoot() == b.FolderOrRoot() &&
		a.EnvFileOrDefault() == b.EnvFileOrDefault() && slices.Equal(a.Certs, b.Certs) &&
		path.Clean(a.SecretsDir) == path.Clean(b.SecretsDir)
}

// linkConfig merges the flags into the existing binding and checks the
// result against the server.
func (e *env) linkConfig(ctx context.Context, f *rootFlags, cur *project.Config, lf *linkFlags) (*project.Config, error) {
	cfg := &project.Config{}
	if cur != nil {
		*cfg = *cur
		cfg.Certs = slices.Clone(cur.Certs)
	}
	server, err := e.serverFor(f, cur)
	if err != nil {
		return nil, err
	}
	cfg.Server = server
	for _, s := range []struct {
		dst *string
		v   string
	}{{&cfg.Org, lf.org}, {&cfg.Project, lf.project}, {&cfg.Environment, lf.env}, {&cfg.Folder, lf.folder}, {&cfg.EnvFile, lf.envFile}, {&cfg.SecretsDir, strings.TrimPrefix(lf.secretsDir, "./")}} {
		if s.v != "" {
			*s.dst = s.v
		}
	}
	c, _, err := e.signedClient(cfg.Server, cfg.Org)
	if err != nil {
		return nil, err
	}
	if cfg.Org == "" {
		who, err := c.Whoami(ctx)
		if err != nil {
			return nil, explain(err, nil)
		}
		if len(who.Orgs) != 1 {
			return nil, i18n.Errorf("choose an organization with --org: %s", "用 --org 指定组织：%s", orgList(who.Orgs))
		}
		cfg.Org = who.Orgs[0].Slug
	}
	if cfg.Project == "" {
		return nil, i18n.NewError("choose a project with --project", "用 --project 指定项目")
	}
	p, err := c.GetProject(ctx, cfg.Org, cfg.Project)
	if err != nil {
		return nil, explain(err, &project.Config{Org: cfg.Org, Project: cfg.Project, Environment: "—"})
	}
	names := make([]string, len(p.Environments))
	for i, en := range p.Environments {
		names[i] = en.Name
	}
	if cfg.Environment == "" {
		return nil, i18n.Errorf("choose an environment with --env: %s", "用 --env 指定环境：%s", i18n.List(names))
	}
	if !slices.Contains(names, cfg.Environment) {
		return nil, i18n.Errorf("project %s has no environment %s; choose one of %s", "项目 %s 没有环境 %s，可选：%s", cfg.Project, cfg.Environment, i18n.List(names))
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (e *env) unlinkCmd(*rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "unlink",
		Short: i18n.T("Stop managing the .env of this project (keeps .envark.yaml)", "停止托管当前项目的 .env：删除软链接与密钥文件，保留 .envark.yaml"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, cfg, err := e.binding()
			if err != nil {
				return err
			}
			if dir == "" {
				return i18n.NewError("this directory is not linked to a project (no .envark.yaml found)", "当前目录没有绑定项目（找不到 .envark.yaml）")
			}
			res, err := ipc.Call(cmd.Context(), ipc.Request{Op: ipc.OpUnlink, Dir: dir})
			if errors.Is(err, ipc.ErrNotRunning) {
				// envarkd is not there to do it: remove its links here, and
				// keep the next envarkd from linking the project again.
				stateDir, err := creds.StateDir()
				if err != nil {
					return err
				}
				found, err := daemon.UnlinkOffline(daemon.StateFile(stateDir), dir, cfg)
				if err != nil {
					return i18n.Errorf("failed to stop managing the .env in %s: %w", "停止托管 %s 的 .env 失败：%w", dir, err)
				}
				if !found {
					fmt.Fprintf(e.stdout, i18n.T("envarkd is not managing a .env in %s\n", "%s 的 .env 没有由 envarkd 托管\n"), dir)
					return nil
				}
				fmt.Fprintf(e.stdout, i18n.T("Stopped managing the .env in %s\n", "已停止托管 %s 的 .env\n"), dir)
				return nil
			}
			if err != nil {
				return err
			}
			if !res.OK {
				return daemonError(res)
			}
			fmt.Fprintf(e.stdout, i18n.T("Stopped managing the .env in %s\n", "已停止托管 %s 的 .env\n"), dir)
			return nil
		},
	}
}

// secretCount is a number of secrets, e.g. "3 secrets".
func secretCount(n int) string {
	return i18n.T(i18n.Count(n, "secret", "secrets"), fmt.Sprintf("%d 个键", n))
}

// callDaemon sends a request to envarkd, starting it first when it does
// not run.
func (e *env) callDaemon(ctx context.Context, req ipc.Request) (*ipc.Response, error) {
	res, err := ipc.Call(ctx, req)
	if !errors.Is(err, ipc.ErrNotRunning) {
		return res, callError(err)
	}
	proc, err := startDaemon()
	if err != nil {
		return nil, i18n.Errorf("envarkd is not running and couldn't be started: %w", "envarkd 没有运行，也无法自动启动：%w", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err = ipc.Call(ctx, req)
		if !errors.Is(err, ipc.ErrNotRunning) || time.Now().After(deadline) {
			if errors.Is(err, ipc.ErrNotRunning) {
				return nil, i18n.Errorf("envarkd started but isn't responding; see the log at %s", "envarkd 启动后没有响应，查看日志 %s", proc.log)
			}
			return res, callError(err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-proc.exited:
			// It may have quit because another envarkd started meanwhile.
			if res, err = ipc.Call(ctx, req); err == nil {
				return res, nil
			}
			reason := proc.reason()
			if reason == "" {
				reason = i18n.Sprintf("see the log at %s", "查看日志 %s", proc.log)
			}
			return nil, i18n.Errorf("envarkd failed to start: %s", "envarkd 启动失败：%s", reason)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// callError words a failure to reach envarkd.
func callError(err error) error {
	if errors.Is(err, rundir.ErrNoMemoryDir) {
		return i18n.Errorf("envarkd can't start: %v. Use envark run or envark activate instead", "envarkd 无法启动：%v。改用 envark run 与 envark activate", err)
	}
	if err != nil {
		return i18n.Errorf("can't reach envarkd: %w", "无法连接 envarkd：%w", err)
	}
	return nil
}

// daemonError turns envarkd's refusal into a message.
func daemonError(res *ipc.Response) error {
	switch res.Code {
	case ipc.CodeDevModeRequired:
		return errDevMode
	case ipc.CodeNotLoggedIn:
		return i18n.NewError("envarkd can't read the secrets: you are not logged in, or your login is no longer valid. Run envark login first", "envarkd 无法读取密钥：没有登录或登录已失效，先执行 envark login")
	}
	// envarkd words its other refusals for the terminal, naming the key,
	// certificate or path involved.
	return errors.New(res.Error)
}
