package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
)

// hostedFlags choose the project of a hosted certificate.
type hostedFlags struct{ org, project string }

func (k *hostedFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&k.org, "org", "", i18n.T("Organization slug (default: .envark.yaml or ENVARK_ORG; optional when your login belongs to a single organization)", "组织标识（默认取 .envark.yaml 或 ENVARK_ORG；命令行登录只属于一个组织时可省略）"))
	cmd.Flags().StringVarP(&k.project, "project", "p", "", i18n.T("Project that holds the certificate (default: .envark.yaml)", "证书所在的项目（默认取 .envark.yaml）"))
}

// hostedMessage is the text for one problem code of a hosted certificate, or "".
func hostedMessage(code, name string) string {
	switch code {
	case "not_found":
		return i18n.Sprintf("certificate %s not found, or you don't have permission to view it", "找不到证书 %s，或没有查看权限", name)
	case "forbidden":
		return i18n.Sprintf("you don't have permission to upload certificate %s", "没有上传证书 %s 的权限", name)
	case "name_taken":
		return i18n.Sprintf("certificate %s already exists, but you don't have permission to view it", "证书 %s 已存在，但没有查看权限", name)
	case "invalid_name":
		return i18n.T("certificate names can only contain lowercase letters, digits and hyphens, and can't start with a hyphen", "证书名称只能包含小写字母、数字与连字符，不能以连字符开头")
	case "cert_unreadable":
		return i18n.T("no certificate or private key could be recognized in the file", "无法识别文件中的证书或私钥")
	case "cert_unsupported":
		return i18n.T("unsupported certificate format", "不支持这种证书格式")
	case "cert_password_required":
		return i18n.T("the file is password-protected: name the environment variable that holds the password with --password-env", "文件需要密码：用 --password-env 指定存放密码的环境变量")
	case "cert_password_incorrect":
		return i18n.T("wrong password for the file", "文件密码不正确")
	case "cert_key_password_required":
		return i18n.T("the private key is password-protected: name the environment variable that holds the password with --key-password-env", "私钥需要密码：用 --key-password-env 指定存放密码的环境变量")
	case "cert_key_password_incorrect":
		return i18n.T("wrong password for the private key", "私钥密码不正确")
	case "cert_key_mismatch":
		return i18n.T("the private key doesn't match the certificate", "私钥与证书不匹配")
	case "cert_multiple_keys":
		return i18n.T("the file contains more than one private key", "文件中有多个私钥")
	case "cert_key_present":
		return i18n.T("the certificate file already contains the private key; leave out --key", "证书文件已包含私钥，不需要 --key")
	case "cert_empty":
		return i18n.T("the file contains neither a certificate nor a private key", "文件中没有证书或私钥")
	case "format_unavailable":
		return i18n.T("this certificate can't be exported in that format: a private key without a certificate can only be exported as pem or base64", "这张证书不能导出为该格式：只有私钥的证书只能导出为 pem 或 base64")
	case "export_password_required":
		return i18n.T("exporting as pkcs12 or jks needs a password: name the environment variable that holds it with --password-env", "导出为 pkcs12 或 jks 需要密码：用 --password-env 指定存放密码的环境变量")
	case "export_password_too_short":
		return i18n.T("the export password must be at least 6 characters", "导出密码至少 6 位")
	case "export_password_invalid":
		return i18n.T("the export password can only contain ASCII characters", "导出密码不能包含非 ASCII 字符")
	}
	return ""
}

func explainHosted(err error, name string) error {
	for _, code := range api.Codes(err) {
		if msg := hostedMessage(code, name); msg != "" {
			return errors.New(msg)
		}
	}
	return explain(err, nil)
}

// secretFromEnv reads a password from the environment variable name; passwords
// are not taken as arguments, which other users of the machine can read.
func (e *env) secretFromEnv(name, flag string) (string, error) {
	if name == "" {
		return "", nil
	}
	v := e.getenv(name)
	if v == "" {
		return "", i18n.Errorf("environment variable %s is empty (%s)", "环境变量 %s 为空（%s）", name, flag)
	}
	return v, nil
}

func (e *env) certUploadCmd(f *rootFlags) *cobra.Command {
	var k hostedFlags
	var name, category, keyPath, passwordEnv, keyPasswordEnv string
	cmd := &cobra.Command{
		Use:   i18n.T("upload <certificate-file>", "upload <证书文件>"),
		Short: i18n.T("Upload a hosted certificate, or a new version of an existing one", "上传托管证书；同名证书已存在时上传为新版本"),
		Long: i18n.T(`Upload a certificate file to a project as a hosted certificate.
Accepts PEM, DER, PKCS#12, JKS and standalone private key files such as an Apple .p8.
If the project already has a certificate with this name, the file becomes its new current
version, which is handy after acme.sh or Certbot renews it.
For a password-protected file, put the password in an environment variable and name it with
--password-env.`, `把证书文件上传到项目，作为托管证书保存。
支持 PEM、DER、PKCS#12、JKS 与单独的私钥文件（例如 Apple .p8）。
同名证书已存在时，文件作为新版本替换当前版本，适合在 acme.sh 或 Certbot 续期后执行。
文件需要密码时，把密码放在环境变量中，用 --password-env 给出变量名。`),
		Example: `  envark cert upload fullchain.pem --key privkey.pem --name api-example-com
  ENVARK_P12_PASSWORD=... envark cert upload apple.p12 --name ios-push --password-env ENVARK_P12_PASSWORD`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			up := api.CertUpload{FileName: filepath.Base(args[0])}
			var err error
			if up.File, err = os.ReadFile(args[0]); err != nil {
				return err
			}
			if keyPath != "" {
				if up.KeyFile, err = os.ReadFile(keyPath); err != nil {
					return err
				}
			}
			if up.Password, err = e.secretFromEnv(passwordEnv, "--password-env"); err != nil {
				return err
			}
			if up.KeyPassword, err = e.secretFromEnv(keyPasswordEnv, "--key-password-env"); err != nil {
				return err
			}
			if name == "" {
				name = strings.ToLower(strings.TrimSuffix(up.FileName, filepath.Ext(up.FileName)))
			}
			c, cfg, err := e.projectTarget(ctx, f, k.org, k.project)
			if err != nil {
				return err
			}
			out, err := c.UploadCertificateVersion(ctx, cfg.Org, cfg.Project, name, up)
			created := false
			if api.Status(err) == http.StatusNotFound {
				if category == "" {
					if category, err = c.InspectCertificate(ctx, cfg.Org, cfg.Project, up); err != nil {
						return explainHosted(err, name)
					}
				}
				out, err = c.CreateCertificate(ctx, cfg.Org, cfg.Project, name, category, up)
				created = true
			}
			if err != nil {
				return explainHosted(err, name)
			}
			what := i18n.Sprintf("Uploaded v%d of", "已上传新版本 v%d", out.Current.Version)
			if created {
				what = i18n.T("Uploaded certificate", "已上传证书")
			}
			fmt.Fprintf(e.stdout, "%s %s/%s\n", what, cfg.Project, out.Certificate.Name)
			if out.Current.Subject != "" {
				fmt.Fprintf(e.stdout, i18n.T("  Subject  %s\n", "  主题  %s\n"), out.Current.Subject)
			}
			if out.Current.NotAfter != nil {
				fmt.Fprintf(e.stdout, i18n.T("  Expires  %s\n", "  到期  %s\n"), out.Current.NotAfter.Local().Format(time.DateOnly))
			}
			return nil
		},
	}
	k.register(cmd)
	cmd.Flags().StringVar(&name, "name", "", i18n.T("Certificate name (default: the file name)", "证书名称（默认取文件名）"))
	cmd.Flags().StringVar(&category, "category", "", i18n.T("Category of a new certificate: web, mobile, payment or client (default: detected from the file)", "新证书的类别：web、mobile、payment 或 client（默认按文件内容判断）"))
	cmd.Flags().StringVar(&keyPath, "key", "", i18n.T("Private key file to upload along, when the certificate file has none", "证书文件不含私钥时，另外上传的私钥文件"))
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", i18n.T("Name of the environment variable that holds the file password", "存放文件密码的环境变量名"))
	cmd.Flags().StringVar(&keyPasswordEnv, "key-password-env", "", i18n.T("Name of the environment variable that holds the private key password", "存放私钥密码的环境变量名"))
	return cmd
}

// Formats envark cert download writes.
var certFormats = []string{"pem", "pkcs12", "jks", "base64"}

func (e *env) certDownloadCmd(f *rootFlags) *cobra.Command {
	var k hostedFlags
	var format, out, passwordEnv string
	var version int
	cmd := &cobra.Command{
		Use:   i18n.T("download <certificate>", "download <证书名称>"),
		Short: i18n.T("Download a hosted certificate, converting its format if needed", "下载托管证书，按需转换格式"),
		Long: i18n.T(`Download a hosted certificate as pem, pkcs12, jks or base64.
The file includes the private key if you have the “Download private key” permission, and
only the certificate otherwise.
Exporting as pkcs12 or jks needs an export password: put it in an environment variable and
name it with --password-env.`, `下载托管证书，格式可选 pem、pkcs12、jks 或 base64。
有「下载私钥」权限时文件包含私钥，否则只包含证书。
导出为 pkcs12 或 jks 时需要导出密码，把密码放在环境变量中，用 --password-env 给出变量名。`),
		Example: `  envark cert download api-example-com --out ./tls/api.pem
  ENVARK_JKS_PASSWORD=... envark cert download android-release --format jks --password-env ENVARK_JKS_PASSWORD`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := args[0]
			if !slices.Contains(certFormats, format) {
				return i18n.Errorf("--format must be one of %s", "--format 只能是 %s", i18n.List(certFormats))
			}
			password, err := e.secretFromEnv(passwordEnv, "--password-env")
			if err != nil {
				return err
			}
			c, cfg, err := e.projectTarget(ctx, f, k.org, k.project)
			if err != nil {
				return err
			}
			file, err := c.ExportCertificate(ctx, cfg.Org, cfg.Project, name, api.CertExport{Format: format, Password: password, Version: version})
			if err != nil {
				return explainHosted(err, name)
			}
			path := out
			if path == "" {
				path = file.FileName
			} else if st, err := os.Stat(path); err == nil && st.IsDir() {
				path = filepath.Join(path, file.FileName)
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			// The file may hold a private key: only its owner reads it.
			if err := writeFile(path, file.Content, 0o600); err != nil {
				return err
			}
			fmt.Fprintf(e.stdout, i18n.T("Wrote %s\n", "已写入 %s\n"), path)
			if !file.PrivateKey {
				fmt.Fprintln(e.stdout, i18n.T("The file contains only the certificate: you don't have the “Download private key” permission for it, or it has no private key", "文件只包含证书：没有这张证书的「下载私钥」权限，或证书没有私钥"))
			}
			return nil
		},
	}
	k.register(cmd)
	cmd.Flags().StringVarP(&format, "format", "f", "pem", i18n.Sprintf("Format: %s", "格式：%s", i18n.List(certFormats)))
	cmd.Flags().StringVarP(&out, "out", "o", "", i18n.T("File or directory to write to (default: the current directory, with the file name the server suggests)", "写入的文件或目录（默认当前目录，文件名由服务端给出）"))
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", i18n.T("Name of the environment variable that holds the export password (required for pkcs12 and jks)", "存放导出密码的环境变量名（pkcs12、jks 必填）"))
	cmd.Flags().IntVar(&version, "version", 0, i18n.T("Version to download (default: the current one)", "下载的版本（默认当前版本）"))
	return cmd
}

// writeFile replaces path with data through a temporary file in the same directory.
func writeFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".envark-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
