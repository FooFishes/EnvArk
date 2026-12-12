package commands

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/project"
)

// maxPlaintext is the most one encryption takes, as on the server.
const maxPlaintext = 64 << 10

type kmsFlags struct {
	org, project string
}

func (k *kmsFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&k.org, "org", "", "组织标识（默认取 .envark.yaml 或 ENVARK_ORG；命令行登录只属于一个组织时可省略）")
	cmd.Flags().StringVarP(&k.project, "project", "p", "", "密钥所在的项目（默认取 .envark.yaml）")
}

// kmsCall is a signed client and where the key lives.
type kmsCall struct {
	c            *api.Client
	org, project string
	key          string
}

func (e *env) kmsTarget(ctx context.Context, f *rootFlags, k *kmsFlags, key string) (*kmsCall, error) {
	c, cfg, err := e.projectTarget(ctx, f, k.org, k.project)
	if err != nil {
		return nil, err
	}
	return &kmsCall{c: c, org: cfg.Org, project: cfg.Project, key: key}, nil
}

// projectTarget resolves the server, organization and project of a command
// that acts in one project, and a client signed in for them.
func (e *env) projectTarget(ctx context.Context, f *rootFlags, org, proj string) (*api.Client, *project.Config, error) {
	_, cur, err := e.binding()
	if err != nil {
		return nil, nil, err
	}
	cfg := &project.Config{}
	if cur != nil {
		cfg.Org, cfg.Project = cur.Org, cur.Project
	}
	if cfg.Org == "" {
		cfg.Org = e.getenv(creds.EnvOrg)
	}
	if org != "" {
		cfg.Org = org
	}
	if proj != "" {
		cfg.Project = proj
	}
	if cfg.Project == "" {
		return nil, nil, errors.New("没有项目：在已绑定的项目目录中执行，或用 --project 指定")
	}
	if cfg.Server, err = e.serverFor(f, cur); err != nil {
		return nil, nil, err
	}
	c, kind, err := e.signedClient(cfg.Server, cfg.Org)
	if err != nil {
		return nil, nil, err
	}
	if err := e.orgFor(ctx, cfg, c, kind); err != nil {
		return nil, nil, err
	}
	return c, cfg, nil
}

// explain turns KMS errors into messages that name the key.
func (k *kmsCall) explain(err error, right string) error {
	if err == nil {
		return nil
	}
	for _, code := range api.Codes(err) {
		if msg := k.message(code, right); msg != "" {
			return errors.New(msg)
		}
	}
	return explain(err, nil)
}

// message is the text for one KMS problem code, or "".
func (k *kmsCall) message(code, right string) string {
	switch code {
	case "not_found":
		return fmt.Sprintf("找不到项目 %s 中的 KMS 密钥 %s，或没有查看权限", k.project, k.key)
	case "forbidden":
		return fmt.Sprintf("没有 KMS 密钥 %s 的%s权限", k.key, right)
	case "key_purpose_mismatch":
		if right == "签名" {
			return fmt.Sprintf("KMS 密钥 %s 用于加解密，不能签名或验签", k.key)
		}
		return fmt.Sprintf("KMS 密钥 %s 用于签名，不能加解密", k.key)
	case "invalid_digest":
		return "摘要不是 64 位十六进制的 SHA-256 摘要"
	case "invalid_scheme":
		return "只有 RSA 密钥可以使用 --pss"
	case "invalid_signature":
		return "签名值不是有效的 Base64"
	case "invalid_ciphertext":
		return "无法解密：密文不正确、不是这把密钥加密的，或上下文与加密时不同"
	case "plaintext_too_large":
		return "明文超过 64 KiB"
	}
	return ""
}

func (e *env) kmsCmd(f *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "kms",
		Short: "用 EnvArk 中的 KMS 密钥签名、验签、加密与解密，私钥不离开服务端",
		Long: `用 EnvArk 中的 KMS 密钥签名、验签、加密与解密。签名私钥不离开服务端：
签名时只提交制品的 SHA-256 摘要，制品文件不上传。

  envark kms sign android-release --file app.aab -o app.sig
  envark kms verify android-release --file app.aab --signature-file app.sig
  envark kms public-key android-release -o release.pub.pem
  echo -n hello | envark kms encrypt config-encryption > secret.txt
  envark kms decrypt config-encryption --in secret.txt`,
	}
	cmd.AddCommand(e.kmsSignCmd(f), e.kmsVerifyCmd(f), e.kmsPublicKeyCmd(f), e.kmsEncryptCmd(f), e.kmsDecryptCmd(f))
	return cmd
}

// digestFlags take what to sign: a file to hash locally, or a digest.
type digestFlags struct {
	file, digest string
	pss          bool
}

func (d *digestFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&d.file, "file", "", "在本地计算这个文件的 SHA-256 摘要，文件不上传")
	cmd.Flags().StringVar(&d.digest, "digest", "", "直接给出 SHA-256 摘要（64 位十六进制，可带 sha256: 前缀）")
	cmd.Flags().BoolVar(&d.pss, "pss", false, "RSA 密钥改用 PSS（默认 PKCS #1 v1.5）")
	cmd.MarkFlagsMutuallyExclusive("file", "digest")
	cmd.MarkFlagsOneRequired("file", "digest")
}

func (d *digestFlags) value() (string, error) {
	if d.digest != "" {
		return d.digest, nil
	}
	f, err := os.Open(d.file)
	if err != nil {
		return "", fmt.Errorf("无法读取 %s：%w", d.file, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("无法读取 %s：%w", d.file, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (d *digestFlags) scheme() string {
	if d.pss {
		return "pss"
	}
	return ""
}

// approvalPoll is how often a held signing request is checked.
var approvalPoll = 5 * time.Second

// awaitSignature waits until the request holding a signature is decided.
func (e *env) awaitSignature(ctx context.Context, c *api.Client, org, key string, ref *api.ApprovalRef, wait time.Duration) (string, error) {
	fmt.Fprintf(e.stderr, "密钥 %s 开启了审批保护，已提交签名请求 #%d，等待批准…\n", key, ref.Number)
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	tick := time.NewTicker(approvalPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("等待超时：签名请求 #%d 仍在等待审批，批准后重新运行本命令", ref.Number)
		case <-tick.C:
		}
		r, err := c.GetApproval(ctx, org, ref.Number)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			return "", err
		}
		switch r.Status {
		case "pending":
			continue
		case "approved":
			fmt.Fprintf(e.stderr, "签名请求 #%d 已由 %s 批准\n", r.Number, r.Decision.By)
			return r.Signature, nil
		case "rejected":
			return "", fmt.Errorf("签名请求 #%d 被拒绝：%s", r.Number, r.Decision.Reason)
		case "withdrawn":
			return "", fmt.Errorf("签名请求 #%d 已撤回", r.Number)
		case "expired":
			return "", fmt.Errorf("签名请求 #%d 已过期，没有人处理", r.Number)
		default:
			return "", fmt.Errorf("签名请求 #%d 已批准，但签名失败（%s）", r.Number, r.Decision.Failure)
		}
	}
}

func (e *env) kmsSignCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var d digestFlags
	var out, note string
	var wait time.Duration
	cmd := &cobra.Command{
		Use:   "sign <密钥>",
		Short: "签名制品的 SHA-256 摘要，输出 Base64 签名值",
		Long: `签名制品的 SHA-256 摘要。默认把 Base64 签名值输出到标准输出；
用 -o 时写入原始字节（ECDSA 为 ASN.1 DER），可直接交给 openssl dgst -verify。
密钥开启了审批保护时，命令提交签名请求并等待批准，最长等待 --wait。`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			digest, err := d.value()
			if err != nil {
				return err
			}
			call, err := e.kmsTarget(cmd.Context(), f, &k, args[0])
			if err != nil {
				return err
			}
			sig, err := call.c.KMSSign(cmd.Context(), call.org, call.project, call.key, digest, d.scheme(), note)
			if err != nil {
				return call.explain(err, "签名")
			}
			if sig.Approval != nil {
				if sig.Signature, err = e.awaitSignature(cmd.Context(), call.c, call.org, call.key, sig.Approval, wait); err != nil {
					return err
				}
			}
			if out == "" {
				fmt.Fprintln(e.stdout, sig.Signature)
				return nil
			}
			raw, err := base64.StdEncoding.DecodeString(sig.Signature)
			if err != nil {
				return err
			}
			return os.WriteFile(out, raw, 0o644)
		},
	}
	k.register(cmd)
	d.register(cmd)
	cmd.Flags().StringVarP(&out, "out", "o", "", "把签名值的原始字节写入文件")
	cmd.Flags().StringVar(&note, "note", "", "签名请求的说明，密钥开启审批保护时审批人可以看到")
	cmd.Flags().DurationVar(&wait, "wait", 30*time.Minute, "密钥开启审批保护时，等待批准的最长时间")
	return cmd
}

func (e *env) kmsVerifyCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var d digestFlags
	var sig, sigFile string
	cmd := &cobra.Command{
		Use:   "verify <密钥>",
		Short: "验证签名值，签名无效时以退出码 1 结束",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			digest, err := d.value()
			if err != nil {
				return err
			}
			if sigFile != "" {
				raw, err := os.ReadFile(sigFile)
				if err != nil {
					return fmt.Errorf("无法读取 %s：%w", sigFile, err)
				}
				sig = base64.StdEncoding.EncodeToString(raw)
			}
			call, err := e.kmsTarget(cmd.Context(), f, &k, args[0])
			if err != nil {
				return err
			}
			valid, err := call.c.KMSVerify(cmd.Context(), call.org, call.project, call.key, digest, strings.TrimSpace(sig), d.scheme())
			if err != nil {
				return call.explain(err, "签名")
			}
			if !valid {
				fmt.Fprintln(e.stderr, "签名无效")
				return exitCode(1)
			}
			fmt.Fprintln(e.stdout, "签名有效")
			return nil
		},
	}
	k.register(cmd)
	d.register(cmd)
	cmd.Flags().StringVar(&sig, "signature", "", "Base64 签名值")
	cmd.Flags().StringVar(&sigFile, "signature-file", "", "存有签名值原始字节的文件，例如 envark kms sign -o 写出的文件")
	cmd.MarkFlagsMutuallyExclusive("signature", "signature-file")
	cmd.MarkFlagsOneRequired("signature", "signature-file")
	return cmd
}

func (e *env) kmsPublicKeyCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var out string
	cmd := &cobra.Command{
		Use:   "public-key <密钥>",
		Short: "输出签名密钥的公钥（PEM）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			call, err := e.kmsTarget(cmd.Context(), f, &k, args[0])
			if err != nil {
				return err
			}
			key, err := call.c.GetKMSKey(cmd.Context(), call.org, call.project, call.key)
			if err != nil {
				return call.explain(err, "签名")
			}
			if key.PublicKey == "" {
				return fmt.Errorf("KMS 密钥 %s 用于加解密，没有公钥", call.key)
			}
			if out == "" {
				fmt.Fprint(e.stdout, key.PublicKey)
				return nil
			}
			return os.WriteFile(out, []byte(key.PublicKey), 0o644)
		},
	}
	k.register(cmd)
	cmd.Flags().StringVarP(&out, "out", "o", "", "把公钥写入文件")
	return cmd
}

// readInput reads --in, or standard input, up to limit bytes.
func (e *env) readInput(in string, limit int) ([]byte, error) {
	var r io.Reader = e.stdin
	if in != "" {
		f, err := os.Open(in)
		if err != nil {
			return nil, fmt.Errorf("无法读取 %s：%w", in, err)
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

var errTooLarge = errors.New("明文超过 64 KiB")

func (e *env) kmsEncryptCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var in, ctxText string
	cmd := &cobra.Command{
		Use:   "encrypt <密钥>",
		Short: "加密标准输入或 --in 文件（最多 64 KiB），输出 envark:v1: 开头的密文",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := e.readInput(in, maxPlaintext)
			if err != nil {
				return err
			}
			call, err := e.kmsTarget(cmd.Context(), f, &k, args[0])
			if err != nil {
				return err
			}
			ct, err := call.c.KMSEncrypt(cmd.Context(), call.org, call.project, call.key, base64.StdEncoding.EncodeToString(data), ctxText)
			if err != nil {
				return call.explain(err, "加解密")
			}
			fmt.Fprintln(e.stdout, ct)
			return nil
		},
	}
	k.register(cmd)
	cmd.Flags().StringVar(&in, "in", "", "要加密的文件（默认读标准输入）")
	cmd.Flags().StringVar(&ctxText, "context", "", "上下文，解密时须给出相同的上下文")
	return cmd
}

func (e *env) kmsDecryptCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var in, out, ctxText string
	cmd := &cobra.Command{
		Use:   "decrypt <密钥>",
		Short: "解密标准输入或 --in 文件中的密文，输出明文",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The ciphertext of 64 KiB is about 88 KiB of text.
			data, err := e.readInput(in, 2*maxPlaintext)
			if errors.Is(err, errTooLarge) {
				return errors.New("密文过长")
			}
			if err != nil {
				return err
			}
			call, err := e.kmsTarget(cmd.Context(), f, &k, args[0])
			if err != nil {
				return err
			}
			pt, err := call.c.KMSDecrypt(cmd.Context(), call.org, call.project, call.key, strings.TrimSpace(string(data)), ctxText)
			if err != nil {
				return call.explain(err, "加解密")
			}
			raw, err := base64.StdEncoding.DecodeString(pt)
			if err != nil {
				return err
			}
			if out == "" {
				_, err = e.stdout.Write(raw)
				return err
			}
			return os.WriteFile(out, raw, 0o600)
		},
	}
	k.register(cmd)
	cmd.Flags().StringVar(&in, "in", "", "存有密文的文件（默认读标准输入）")
	cmd.Flags().StringVarP(&out, "out", "o", "", "把明文写入文件（权限 0600）")
	cmd.Flags().StringVar(&ctxText, "context", "", "加密时给出的上下文")
	return cmd
}
