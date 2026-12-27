package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/project"
)

var caKindWords = map[string]i18n.Text{"root": i18n.Textf("Root CA", "根 CA"), "intermediate": i18n.Textf("Intermediate CA", "中间 CA")}

func (e *env) certCACmd(f *rootFlags) *cobra.Command {
	var org, out string
	var chain bool
	cmd := &cobra.Command{
		Use:   i18n.T("ca [name]", "ca [CA 名称]"),
		Short: i18n.T("Download the certificate and chain of a private CA to install it as trusted; without a name, list the CAs", "下载私有 CA 的证书与证书链，用于安装为受信任的 CA；不带名称时列出可以下载的 CA"),
		Long: i18n.T(`Download the certificate of a private CA in the organization to the current directory, or to
the file or directory given with --out.
With --chain, the certificates of its parent CAs follow, up to the root CA.
CA certificates are public: every member and machine identity of the organization can
download them. Without a name, the CAs available for download are listed.`, `下载组织中私有 CA 的证书，写入当前目录或 --out 给出的文件或目录。
加 --chain 时在 CA 证书之后附上上级 CA 的证书，直到根 CA。
CA 证书是公开的：组织的成员与机器身份都可以下载。不带 CA 名称时列出可以下载的 CA。`),
		Example: `  envark cert ca
  envark cert ca acme-root
  envark cert ca acme-services --chain --out ./tls`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, orgSlug, err := e.orgTarget(ctx, f, org)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				list, err := c.ListCACertificates(ctx, orgSlug)
				if err != nil {
					return explain(err, nil)
				}
				if len(list) == 0 {
					fmt.Fprintf(e.stdout, i18n.T("No CAs to download in organization %s\n", "组织 %s 中没有可以下载的 CA\n"), orgSlug)
					return nil
				}
				w := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
				fmt.Fprintln(w, i18n.T("CA\tTYPE", "CA\t类型"))
				for _, ca := range list {
					kind := caKindWords[ca.Kind].String()
					if kind == "" {
						kind = "—"
					}
					fmt.Fprintf(w, "%s\t%s\n", ca.Name, kind)
				}
				return w.Flush()
			}
			name := args[0]
			got, err := c.GetCACertificate(ctx, orgSlug, name, chain)
			if err != nil {
				if api.Code(err) == "not_found" {
					return i18n.Errorf("organization %s has no CA named %s; run envark cert ca to list the ones available", "组织 %s 中没有 CA %s：执行 envark cert ca 列出可以下载的 CA", orgSlug, name)
				}
				return explain(err, nil)
			}
			path := out
			if path == "" {
				path = got.FileName
			} else if st, err := os.Stat(path); err == nil && st.IsDir() {
				path = filepath.Join(path, got.FileName)
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			// CA certificates are public: anyone on the machine may read them.
			if err := writeFile(path, []byte(got.PEM), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(e.stdout, i18n.T("Wrote %s\n", "已写入 %s\n"), path)
			return nil
		},
	}
	cmd.Flags().StringVar(&org, "org", "", i18n.T("Organization slug (default: .envark.yaml or ENVARK_ORG; optional when your login belongs to a single organization)", "组织标识（默认取 .envark.yaml 或 ENVARK_ORG；命令行登录只属于一个组织时可省略）"))
	cmd.Flags().BoolVar(&chain, "chain", false, i18n.T("Append the certificates of the parent CAs, up to the root CA", "在 CA 证书之后附上上级 CA 的证书，直到根 CA"))
	cmd.Flags().StringVarP(&out, "out", "o", "", i18n.T("File or directory to write to (default: the current directory, with the file name the server suggests)", "写入的文件或目录（默认当前目录，文件名由服务端给出）"))
	return cmd
}

// orgTarget resolves the server and organization of a command that acts on
// the whole organization, and a client signed in for them. The organization
// is --org, then .envark.yaml, then ENVARK_ORG.
func (e *env) orgTarget(ctx context.Context, f *rootFlags, org string) (*api.Client, string, error) {
	_, cur, err := e.binding()
	if err != nil {
		return nil, "", err
	}
	cfg := &project.Config{}
	if cur != nil {
		cfg.Org = cur.Org
	}
	if cfg.Org == "" {
		cfg.Org = e.getenv(creds.EnvOrg)
	}
	if org != "" {
		cfg.Org = org
	}
	if cfg.Server, err = e.serverFor(f, cur); err != nil {
		return nil, "", err
	}
	c, kind, err := e.signedClient(cfg.Server, cfg.Org)
	if err != nil {
		return nil, "", err
	}
	if err := e.orgFor(ctx, cfg, c, kind); err != nil {
		return nil, "", err
	}
	return c, cfg.Org, nil
}
