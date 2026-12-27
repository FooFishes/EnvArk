package commands

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/certfiles"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
)

// certFlags choose the project whose templates a command uses.
type certFlags struct{ org, project string }

func (k *certFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&k.org, "org", "", i18n.T("Organization slug (default: .envark.yaml or ENVARK_ORG; optional when your login belongs to a single organization)", "组织标识（默认取 .envark.yaml 或 ENVARK_ORG；命令行登录只属于一个组织时可省略）"))
	cmd.Flags().StringVarP(&k.project, "project", "p", "", i18n.T("Project that holds the issuance template (default: .envark.yaml)", "签发模板所在的项目（默认取 .envark.yaml）"))
}

var usageWords = map[string]i18n.Text{"server": i18n.Textf("Server", "服务端"), "client": i18n.Textf("Client", "客户端"), "both": i18n.Textf("Server and client", "服务端与客户端")}

func (e *env) certCmd(f *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cert",
		Short: i18n.T("Upload, download, issue and renew certificates", "上传与下载托管证书；按签发模板向私有 CA 申请证书，envarkd 在到期前自动续期"),
		Long: i18n.T(`Use upload and download for the hosted certificates of a project; download can convert
between formats.

Use issue to get an internal certificate from an EnvArk private CA, based on an issuance
template.

The private key is generated locally and never leaves this machine: only the certificate
signing request (CSR) is sent. With --server-key the server generates the key and returns
it once, without storing it.

Three files are written: <name>.crt (certificate and intermediate CA), <name>.key (private
key) and <name>-ca.crt (root CA). Once less than 30% of the validity is left, envarkd
renews the certificate and replaces all three.

Use ca to download the certificate and chain of a private CA, to install it as trusted.`, `upload 与 download 上传、下载项目中的托管证书，下载时可以转换格式。

issue 按签发模板向 EnvArk 的私有 CA 申请内部证书。

默认在本地生成私钥，只把证书签名请求（CSR）交给服务端，私钥不离开本机；
加 --server-key 时由服务端生成私钥并返回一次，服务端不保存。

申请成功后写入三个文件：<名称>.crt（证书与中间 CA）、<名称>.key（私钥）、
<名称>-ca.crt（根 CA）。证书剩余有效期少于 30% 时，envarkd 自动续期并替换这三个文件。

ca 下载私有 CA 的证书与证书链，用于安装为受信任的 CA。`),
		Example: `  envark cert upload fullchain.pem --key privkey.pem --name api-example-com
  envark cert download api-example-com --format pkcs12 --password-env P12_PASSWORD
  envark cert templates
  envark cert issue mtls --dns orders.svc.internal --ip 10.0.3.4 --out ./tls
  envark cert renewals
  envark cert ca acme-root --chain`,
	}
	cmd.AddCommand(
		e.certUploadCmd(f), e.certDownloadCmd(f),
		e.certTemplatesCmd(f), e.certIssueCmd(f), e.certRenewalsCmd(), e.certForgetCmd(),
		e.certCACmd(f),
	)
	return cmd
}

// certMessage is the text for one issuing problem code, or "".
func certMessage(code, template string) string {
	switch code {
	case "not_found":
		return i18n.Sprintf("issuance template %s not found, or you don't have permission to view it", "找不到签发模板 %s，或没有查看权限", template)
	case "forbidden":
		return i18n.Sprintf("you don't have permission to issue certificates from template %s", "没有按签发模板 %s 申请证书的权限", template)
	case "domain_not_allowed":
		return i18n.T("the issuance template doesn't allow one of the domains", "签发模板不允许其中的域名")
	case "ip_not_allowed":
		return i18n.T("the issuance template doesn't allow one of the IP addresses", "签发模板不允许其中的 IP 地址")
	case "invalid_domain":
		return i18n.T("invalid domain name", "域名格式不正确")
	case "invalid_ip_range":
		return i18n.T("invalid IP address", "IP 地址格式不正确")
	case "no_names":
		return i18n.T("give at least one name with --dns or --ip", "至少用 --dns 或 --ip 指定一个名称")
	case "validity_exceeds_template":
		return i18n.T("the validity is longer than the issuance template allows", "有效期超过签发模板允许的最长有效期")
	case "validity_exceeds_ca":
		return i18n.T("the certificate would outlive its CA", "有效期超过 CA 的到期时间")
	case "ca_unusable":
		return i18n.T("the CA of this issuance template has expired or been revoked", "签发模板所在的 CA 已吊销或已过期")
	case "invalid_algorithm":
		return i18n.T("unsupported key algorithm", "不支持的密钥算法")
	}
	return ""
}

func explainIssue(err error, template string) error {
	for _, code := range api.Codes(err) {
		if msg := certMessage(code, template); msg != "" {
			return errors.New(msg)
		}
	}
	return explain(err, nil)
}

func (e *env) certTemplatesCmd(f *rootFlags) *cobra.Command {
	var k certFlags
	cmd := &cobra.Command{
		Use:   "templates",
		Short: i18n.T("List the issuance templates you can see in a project", "列出项目中可以看到的签发模板"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, cfg, err := e.projectTarget(cmd.Context(), f, k.org, k.project)
			if err != nil {
				return err
			}
			list, err := c.ListCertTemplates(cmd.Context(), cfg.Org, cfg.Project)
			if err != nil {
				return explain(err, nil)
			}
			if len(list) == 0 {
				fmt.Fprintf(e.stdout, i18n.T("No issuance templates to show in project %s\n", "项目 %s 中没有可以看到的签发模板\n"), cfg.Project)
				return nil
			}
			w := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, i18n.T("TEMPLATE\tCA\tALLOWED NAMES\tUSAGE\tMAX VALIDITY\tCAN ISSUE", "模板\tCA\t允许的名称\t用途\t最长有效期\t可以申请"))
			for _, t := range list {
				can := i18n.T("no", "否")
				if t.CanIssue {
					can = i18n.T("yes", "是")
				}
				names := strings.Join(append(append([]string{}, t.Domains...), t.IPRanges...), ", ")
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", t.Name, t.CA, names, usageWords[t.Usage], i18n.T(i18n.Count(t.MaxDays, "day", "days"), fmt.Sprintf("%d 天", t.MaxDays)), can)
			}
			return w.Flush()
		},
	}
	k.register(cmd)
	return cmd
}

func (e *env) renewList() (*certfiles.List, error) {
	dir, err := creds.StateDir()
	if err != nil {
		return nil, err
	}
	return &certfiles.List{Path: certfiles.ListPath(dir)}, nil
}

func (e *env) certIssueCmd(f *rootFlags) *cobra.Command {
	var k certFlags
	var r certfiles.Request
	var serverKey, noRenew bool
	cmd := &cobra.Command{
		Use:   i18n.T("issue <template>", "issue <模板>"),
		Short: i18n.T("Issue a certificate from a template and write it to files", "按签发模板申请证书并写入文件"),
		Long: i18n.T(`Issue a certificate from a template and write <dir>/<name>.crt, .key and -ca.crt.
The name defaults to the common name, the first domain or the first IP address.
The private key is generated locally, or by the server with --server-key.
envarkd renews the certificate once less than 30% of its validity is left; use --no-renew
to turn that off.`, `按签发模板申请证书，写入 <目录>/<名称>.crt、.key 与 -ca.crt。
名称默认取通用名称、第一个域名或第一个 IP 地址。
默认在本地生成私钥；加 --server-key 时由服务端生成。
申请成功后 envarkd 在剩余有效期少于 30% 时自动续期；加 --no-renew 不续期。`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, cfg, err := e.projectTarget(cmd.Context(), f, k.org, k.project)
			if err != nil {
				return err
			}
			r.Server, r.Org, r.Project, r.Template = cfg.Server, cfg.Org, cfg.Project, args[0]
			if r.Name == "" {
				r.Name = certfiles.DefaultName(r.CN, r.DNS, r.IPs)
			}
			if r.Dir, err = filepath.Abs(r.Dir); err != nil {
				return err
			}
			out, err := certfiles.Issue(cmd.Context(), c, r, serverKey)
			if err != nil {
				return explainIssue(err, r.Template)
			}
			files := r.Files()
			fmt.Fprintf(e.stdout, i18n.T("Issued certificate %s, expires %s\n", "已签发证书 %s，%s 到期\n"), out.Serial, out.NotAfter.Local().Format("2006-01-02 15:04"))
			fmt.Fprintf(e.stdout, i18n.T("  Certificate and intermediate CA  %s\n  Private key                      %s\n  Root CA                          %s\n", "  证书与中间 CA  %s\n  私钥          %s\n  根 CA         %s\n"), files.Cert, files.Key, files.Root)
			if noRenew {
				return nil
			}
			list, err := e.renewList()
			if err != nil {
				return err
			}
			entry := certfiles.Entry{Request: r, Serial: out.Serial, NotBefore: out.NotBefore, NotAfter: out.NotAfter}
			if err := list.Put(entry); err != nil {
				return i18n.Errorf("the certificate was written, but automatic renewal could not be set up: %w", "证书已写入，但记录自动续期失败：%w", err)
			}
			fmt.Fprintf(e.stdout, i18n.T("envarkd will renew it after %s, when less than 30%% of the validity is left\n", "envarkd 会在 %s 之后自动续期（剩余有效期少于 30%% 时）\n"), entry.RenewAfter().Local().Format("2006-01-02 15:04"))
			if e.ensureDaemon != nil {
				if err := e.ensureDaemon(cmd.Context()); err != nil {
					fmt.Fprintf(e.stderr, i18n.T("Note: %v. The certificate is only renewed while envarkd is running\n", "注意：%v。envarkd 运行后才会自动续期\n"), err)
				}
			}
			return nil
		},
	}
	k.register(cmd)
	cmd.Flags().StringVar(&r.CN, "cn", "", i18n.T("Common name (default: the first domain or IP address)", "通用名称（默认取第一个域名或 IP 地址）"))
	cmd.Flags().StringSliceVar(&r.DNS, "dns", nil, i18n.T("Domain name in the certificate (repeatable)", "证书中的域名，可重复"))
	cmd.Flags().StringSliceVar(&r.IPs, "ip", nil, i18n.T("IP address in the certificate (repeatable)", "证书中的 IP 地址，可重复"))
	cmd.Flags().IntVar(&r.Days, "days", 0, i18n.T("Validity in days (default: the longest the template allows)", "有效期天数（默认取签发模板的最长有效期）"))
	cmd.Flags().StringVar(&r.Algorithm, "key-algorithm", "ecdsa-p256", i18n.Sprintf("Private key algorithm: %s", "私钥算法：%s", i18n.List(certfiles.Algorithms)))
	cmd.Flags().BoolVar(&serverKey, "server-key", false, i18n.T("Have the server generate the private key and return it once", "由服务端生成私钥并返回一次"))
	cmd.Flags().StringVarP(&r.Dir, "out", "o", ".", i18n.T("Directory to write the files to", "写入文件的目录"))
	cmd.Flags().StringVar(&r.Name, "name", "", i18n.T("File name, without extension", "文件名（不含扩展名）"))
	cmd.Flags().BoolVar(&noRenew, "no-renew", false, i18n.T("Don't let envarkd renew the certificate", "不由 envarkd 自动续期"))
	return cmd
}

func (e *env) certRenewalsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "renewals",
		Short: i18n.T("List the certificates envarkd renews", "列出 envarkd 自动续期的证书"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, err := e.renewList()
			if err != nil {
				return err
			}
			all, err := list.Load()
			if err != nil {
				return err
			}
			if len(all) == 0 {
				fmt.Fprintln(e.stdout, i18n.T("No certificates are renewed automatically", "没有自动续期的证书"))
				return nil
			}
			w := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, i18n.T("CERTIFICATE\tPROJECT/TEMPLATE\tEXPIRES\tRENEWS AFTER\tLAST RENEWAL", "证书\t项目/模板\t到期\t续期时间\t上次续期"))
			for _, x := range all {
				last := "—"
				switch {
				case x.LastError != "":
					last = i18n.Sprintf("failed: %s", "失败：%s", x.LastError)
				case x.RenewedAt != nil:
					last = x.RenewedAt.Local().Format("2006-01-02 15:04")
				}
				fmt.Fprintf(w, "%s\t%s/%s\t%s\t%s\t%s\n", x.Files().Cert, x.Project, x.Template,
					x.NotAfter.Local().Format(time.DateOnly), x.RenewAfter().Local().Format("2006-01-02 15:04"), last)
			}
			return w.Flush()
		},
	}
}

func (e *env) certForgetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   i18n.T("forget <certificate-file>", "forget <证书文件>"),
		Short: i18n.T("Stop renewing a certificate; its files stay in place", "不再自动续期这张证书，文件保留"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			list, err := e.renewList()
			if err != nil {
				return err
			}
			ok, err := list.Remove(path)
			if err != nil {
				return err
			}
			if !ok {
				return i18n.Errorf("%s is not renewed automatically", "%s 不在自动续期列表中", path)
			}
			fmt.Fprintf(e.stdout, i18n.T("Stopped renewing %s\n", "不再自动续期 %s\n"), path)
			return nil
		},
	}
}
