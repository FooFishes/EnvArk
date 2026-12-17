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

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
)

// hostedFlags choose the project of a hosted certificate.
type hostedFlags struct{ org, project string }

func (k *hostedFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&k.org, "org", "", "组织标识（默认取 .envark.yaml 或 ENVARK_ORG；命令行登录只属于一个组织时可省略）")
	cmd.Flags().StringVarP(&k.project, "project", "p", "", "证书所在的项目（默认取 .envark.yaml）")
}

// hostedMessage is the text for one problem code of a hosted certificate, or "".
func hostedMessage(code, name string) string {
	switch code {
	case "not_found":
		return fmt.Sprintf("找不到证书 %s，或没有查看权限", name)
	case "forbidden":
		return fmt.Sprintf("没有上传证书 %s 的权限", name)
	case "name_taken":
		return fmt.Sprintf("证书 %s 已存在，但没有查看权限", name)
	case "invalid_name":
		return "证书名称只能包含小写字母、数字与连字符，不能以连字符开头"
	case "cert_unreadable":
		return "无法识别文件中的证书或私钥"
	case "cert_unsupported":
		return "不支持这种证书格式"
	case "cert_password_required":
		return "文件需要密码：用 --password-env 指定存放密码的环境变量"
	case "cert_password_incorrect":
		return "文件密码不正确"
	case "cert_key_password_required":
		return "私钥需要密码：用 --key-password-env 指定存放密码的环境变量"
	case "cert_key_password_incorrect":
		return "私钥密码不正确"
	case "cert_key_mismatch":
		return "私钥与证书不匹配"
	case "cert_multiple_keys":
		return "文件中有多个私钥"
	case "cert_key_present":
		return "证书文件已包含私钥，不需要 --key"
	case "cert_empty":
		return "文件中没有证书或私钥"
	case "format_unavailable":
		return "这张证书不能导出为该格式：只有私钥的证书只能导出为 pem 或 base64"
	case "export_password_required":
		return "导出为 pkcs12 或 jks 需要密码：用 --password-env 指定存放密码的环境变量"
	case "export_password_too_short":
		return "导出密码至少 6 位"
	case "export_password_invalid":
		return "导出密码不能包含非 ASCII 字符"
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
		return "", fmt.Errorf("环境变量 %s 为空（%s）", name, flag)
	}
	return v, nil
}

func (e *env) certUploadCmd(f *rootFlags) *cobra.Command {
	var k hostedFlags
	var name, category, keyPath, passwordEnv, keyPasswordEnv string
	cmd := &cobra.Command{
		Use:   "upload <证书文件>",
		Short: "上传托管证书；同名证书已存在时上传为新版本",
		Long: `把证书文件上传到项目，作为托管证书保存。
支持 PEM、DER、PKCS#12、JKS 与单独的私钥文件（例如 Apple .p8）。
同名证书已存在时，文件作为新版本替换当前版本，适合在 acme.sh 或 Certbot 续期后执行。
文件需要密码时，把密码放在环境变量中，用 --password-env 给出变量名。`,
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
			what := fmt.Sprintf("已上传新版本 v%d", out.Current.Version)
			if created {
				what = "已上传证书"
			}
			fmt.Fprintf(e.stdout, "%s %s/%s\n", what, cfg.Project, out.Certificate.Name)
			if out.Current.Subject != "" {
				fmt.Fprintf(e.stdout, "  主题  %s\n", out.Current.Subject)
			}
			if out.Current.NotAfter != nil {
				fmt.Fprintf(e.stdout, "  到期  %s\n", out.Current.NotAfter.Local().Format(time.DateOnly))
			}
			return nil
		},
	}
	k.register(cmd)
	cmd.Flags().StringVar(&name, "name", "", "证书名称（默认取文件名）")
	cmd.Flags().StringVar(&category, "category", "", "新证书的类别：web、mobile、payment 或 client（默认按文件内容判断）")
	cmd.Flags().StringVar(&keyPath, "key", "", "证书文件不含私钥时，另外上传的私钥文件")
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", "存放文件密码的环境变量名")
	cmd.Flags().StringVar(&keyPasswordEnv, "key-password-env", "", "存放私钥密码的环境变量名")
	return cmd
}

// Formats envark cert download writes.
var certFormats = []string{"pem", "pkcs12", "jks", "base64"}

func (e *env) certDownloadCmd(f *rootFlags) *cobra.Command {
	var k hostedFlags
	var format, out, passwordEnv string
	var version int
	cmd := &cobra.Command{
		Use:   "download <证书名称>",
		Short: "下载托管证书，按需转换格式",
		Long: `下载托管证书，格式可选 pem、pkcs12、jks 或 base64。
有「下载私钥」权限时文件包含私钥，否则只包含证书。
导出为 pkcs12 或 jks 时需要导出密码，把密码放在环境变量中，用 --password-env 给出变量名。`,
		Example: `  envark cert download api-example-com --out ./tls/api.pem
  ENVARK_JKS_PASSWORD=... envark cert download android-release --format jks --password-env ENVARK_JKS_PASSWORD`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := args[0]
			if !slices.Contains(certFormats, format) {
				return fmt.Errorf("--format 只能是 %s", strings.Join(certFormats, "、"))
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
			fmt.Fprintf(e.stdout, "已写入 %s\n", path)
			if !file.PrivateKey {
				fmt.Fprintln(e.stdout, "文件只包含证书：没有这张证书的「下载私钥」权限，或证书没有私钥")
			}
			return nil
		},
	}
	k.register(cmd)
	cmd.Flags().StringVarP(&format, "format", "f", "pem", "格式："+strings.Join(certFormats, "、"))
	cmd.Flags().StringVarP(&out, "out", "o", "", "写入的文件或目录（默认当前目录，文件名由服务端给出）")
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", "存放导出密码的环境变量名（pkcs12、jks 必填）")
	cmd.Flags().IntVar(&version, "version", 0, "下载的版本（默认当前版本）")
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
