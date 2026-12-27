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

	"github.com/FooFishes/EnvArk/internal/i18n"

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
	cmd.Flags().StringVar(&k.org, "org", "", i18n.T("Organization slug (default: .envark.yaml or ENVARK_ORG; optional when your login belongs to a single organization)", "组织标识（默认取 .envark.yaml 或 ENVARK_ORG；命令行登录只属于一个组织时可省略）"))
	cmd.Flags().StringVarP(&k.project, "project", "p", "", i18n.T("Project that holds the key (default: .envark.yaml)", "密钥所在的项目（默认取 .envark.yaml）"))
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
		return nil, nil, i18n.NewError("no project: run this in a linked project directory, or use --project", "没有项目：在已绑定的项目目录中执行，或用 --project 指定")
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
func (k *kmsCall) explain(err error, right kmsRight) error {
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

// kmsRight is the permission a KMS command needs.
type kmsRight int

const (
	rightSign kmsRight = iota
	rightCrypt
)

func (r kmsRight) denied(key string) string {
	if r == rightCrypt {
		return i18n.Sprintf("you don't have permission to encrypt or decrypt with KMS key %s", "没有 KMS 密钥 %s 的加解密权限", key)
	}
	return i18n.Sprintf("you don't have permission to sign with KMS key %s", "没有 KMS 密钥 %s 的签名权限", key)
}

// message is the text for one KMS problem code, or "".
func (k *kmsCall) message(code string, right kmsRight) string {
	switch code {
	case "not_found":
		return i18n.Sprintf("project %s has no KMS key %s, or you don't have permission to view it", "找不到项目 %s 中的 KMS 密钥 %s，或没有查看权限", k.project, k.key)
	case "forbidden":
		return right.denied(k.key)
	case "key_purpose_mismatch":
		if right == rightSign {
			return i18n.Sprintf("KMS key %s is for encryption and can't sign or verify", "KMS 密钥 %s 用于加解密，不能签名或验签", k.key)
		}
		return i18n.Sprintf("KMS key %s is for signing and can't encrypt or decrypt", "KMS 密钥 %s 用于签名，不能加解密", k.key)
	case "invalid_digest":
		return i18n.T("the digest is not a SHA-256 digest of 64 hexadecimal digits", "摘要不是 64 位十六进制的 SHA-256 摘要")
	case "invalid_scheme":
		return i18n.T("--pss only works with RSA keys", "只有 RSA 密钥可以使用 --pss")
	case "invalid_signature":
		return i18n.T("the signature is not valid Base64", "签名值不是有效的 Base64")
	case "invalid_ciphertext":
		return i18n.T("can't decrypt: the ciphertext is damaged, was encrypted with another key, or the context is different", "无法解密：密文不正确、不是这把密钥加密的，或上下文与加密时不同")
	case "plaintext_too_large":
		return i18n.T("the plaintext is larger than 64 KiB", "明文超过 64 KiB")
	}
	return ""
}

func (e *env) kmsCmd(f *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "kms",
		Short: i18n.T("Sign, verify, encrypt and decrypt with KMS keys", "用 EnvArk 中的 KMS 密钥签名、验签、加密与解密，私钥不离开服务端"),
		Long: i18n.T(`Sign, verify, encrypt and decrypt with the KMS keys in EnvArk. Private signing keys never
leave the server: signing sends only the SHA-256 digest of an artifact, not the file.

  envark kms sign android-release --file app.aab -o app.sig
  envark kms verify android-release --file app.aab --signature-file app.sig
  envark kms public-key android-release -o release.pub.pem
  echo -n hello | envark kms encrypt config-encryption > secret.txt
  envark kms decrypt config-encryption --in secret.txt`, `用 EnvArk 中的 KMS 密钥签名、验签、加密与解密。签名私钥不离开服务端：
签名时只提交制品的 SHA-256 摘要，制品文件不上传。

  envark kms sign android-release --file app.aab -o app.sig
  envark kms verify android-release --file app.aab --signature-file app.sig
  envark kms public-key android-release -o release.pub.pem
  echo -n hello | envark kms encrypt config-encryption > secret.txt
  envark kms decrypt config-encryption --in secret.txt`),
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
	cmd.Flags().StringVar(&d.file, "file", "", i18n.T("Compute the SHA-256 digest of this file locally; the file is not uploaded", "在本地计算这个文件的 SHA-256 摘要，文件不上传"))
	cmd.Flags().StringVar(&d.digest, "digest", "", i18n.T("SHA-256 digest: 64 hexadecimal digits, with or without a sha256: prefix", "直接给出 SHA-256 摘要（64 位十六进制，可带 sha256: 前缀）"))
	cmd.Flags().BoolVar(&d.pss, "pss", false, i18n.T("Use PSS with an RSA key (default: PKCS #1 v1.5)", "RSA 密钥改用 PSS（默认 PKCS #1 v1.5）"))
	cmd.MarkFlagsMutuallyExclusive("file", "digest")
	cmd.MarkFlagsOneRequired("file", "digest")
}

func (d *digestFlags) value() (string, error) {
	if d.digest != "" {
		return d.digest, nil
	}
	f, err := os.Open(d.file)
	if err != nil {
		return "", i18n.Errorf("can't read %s: %w", "无法读取 %s：%w", d.file, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", i18n.Errorf("can't read %s: %w", "无法读取 %s：%w", d.file, err)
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
	fmt.Fprintf(e.stderr, i18n.T("Key %s has approval protection. Submitted signing request #%d; waiting for approval…\n", "密钥 %s 开启了审批保护，已提交签名请求 #%d，等待批准…\n"), key, ref.Number)
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	tick := time.NewTicker(approvalPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", i18n.Errorf("timed out: signing request #%d is still waiting for approval; run this command again once it is approved", "等待超时：签名请求 #%d 仍在等待审批，批准后重新运行本命令", ref.Number)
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
			fmt.Fprintf(e.stderr, i18n.T("Signing request #%d approved by %s\n", "签名请求 #%d 已由 %s 批准\n"), r.Number, r.Decision.By)
			return r.Signature, nil
		case "rejected":
			return "", i18n.Errorf("signing request #%d was rejected: %s", "签名请求 #%d 被拒绝：%s", r.Number, r.Decision.Reason)
		case "withdrawn":
			return "", i18n.Errorf("signing request #%d was withdrawn", "签名请求 #%d 已撤回", r.Number)
		case "expired":
			return "", i18n.Errorf("signing request #%d expired without a decision", "签名请求 #%d 已过期，没有人处理", r.Number)
		default:
			return "", i18n.Errorf("signing request #%d was approved, but signing failed (%s)", "签名请求 #%d 已批准，但签名失败（%s）", r.Number, r.Decision.Failure)
		}
	}
}

func (e *env) kmsSignCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var d digestFlags
	var out, note string
	var wait time.Duration
	cmd := &cobra.Command{
		Use:   i18n.T("sign <key>", "sign <密钥>"),
		Short: i18n.T("Sign the SHA-256 digest of an artifact and print the signature in Base64", "签名制品的 SHA-256 摘要，输出 Base64 签名值"),
		Long: i18n.T(`Sign the SHA-256 digest of an artifact. The signature is printed in Base64; with -o it is
written as raw bytes (ASN.1 DER for ECDSA), ready for openssl dgst -verify.
If the key has approval protection, the command submits a signing request and waits for
approval, up to --wait.`, `签名制品的 SHA-256 摘要。默认把 Base64 签名值输出到标准输出；
用 -o 时写入原始字节（ECDSA 为 ASN.1 DER），可直接交给 openssl dgst -verify。
密钥开启了审批保护时，命令提交签名请求并等待批准，最长等待 --wait。`),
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
				return call.explain(err, rightSign)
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
	cmd.Flags().StringVarP(&out, "out", "o", "", i18n.T("Write the raw bytes of the signature to a file", "把签名值的原始字节写入文件"))
	cmd.Flags().StringVar(&note, "note", "", i18n.T("Note for the signing request, shown to approvers when the key has approval protection", "签名请求的说明，密钥开启审批保护时审批人可以看到"))
	cmd.Flags().DurationVar(&wait, "wait", 30*time.Minute, i18n.T("How long to wait for approval when the key has approval protection", "密钥开启审批保护时，等待批准的最长时间"))
	return cmd
}

func (e *env) kmsVerifyCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var d digestFlags
	var sig, sigFile string
	cmd := &cobra.Command{
		Use:   i18n.T("verify <key>", "verify <密钥>"),
		Short: i18n.T("Verify a signature; exits with code 1 if it is invalid", "验证签名值，签名无效时以退出码 1 结束"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			digest, err := d.value()
			if err != nil {
				return err
			}
			if sigFile != "" {
				raw, err := os.ReadFile(sigFile)
				if err != nil {
					return i18n.Errorf("can't read %s: %w", "无法读取 %s：%w", sigFile, err)
				}
				sig = base64.StdEncoding.EncodeToString(raw)
			}
			call, err := e.kmsTarget(cmd.Context(), f, &k, args[0])
			if err != nil {
				return err
			}
			valid, err := call.c.KMSVerify(cmd.Context(), call.org, call.project, call.key, digest, strings.TrimSpace(sig), d.scheme())
			if err != nil {
				return call.explain(err, rightSign)
			}
			if !valid {
				fmt.Fprintln(e.stderr, i18n.T("Invalid signature", "签名无效"))
				return exitCode(1)
			}
			fmt.Fprintln(e.stdout, i18n.T("Valid signature", "签名有效"))
			return nil
		},
	}
	k.register(cmd)
	d.register(cmd)
	cmd.Flags().StringVar(&sig, "signature", "", i18n.T("Signature in Base64", "Base64 签名值"))
	cmd.Flags().StringVar(&sigFile, "signature-file", "", i18n.T("File holding the raw bytes of the signature, e.g. written by envark kms sign -o", "存有签名值原始字节的文件，例如 envark kms sign -o 写出的文件"))
	cmd.MarkFlagsMutuallyExclusive("signature", "signature-file")
	cmd.MarkFlagsOneRequired("signature", "signature-file")
	return cmd
}

func (e *env) kmsPublicKeyCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var out string
	cmd := &cobra.Command{
		Use:   i18n.T("public-key <key>", "public-key <密钥>"),
		Short: i18n.T("Print the public key of a signing key (PEM)", "输出签名密钥的公钥（PEM）"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			call, err := e.kmsTarget(cmd.Context(), f, &k, args[0])
			if err != nil {
				return err
			}
			key, err := call.c.GetKMSKey(cmd.Context(), call.org, call.project, call.key)
			if err != nil {
				return call.explain(err, rightSign)
			}
			if key.PublicKey == "" {
				return i18n.Errorf("KMS key %s is for encryption and has no public key", "KMS 密钥 %s 用于加解密，没有公钥", call.key)
			}
			if out == "" {
				fmt.Fprint(e.stdout, key.PublicKey)
				return nil
			}
			return os.WriteFile(out, []byte(key.PublicKey), 0o644)
		},
	}
	k.register(cmd)
	cmd.Flags().StringVarP(&out, "out", "o", "", i18n.T("Write the public key to a file", "把公钥写入文件"))
	return cmd
}

// readInput reads --in, or standard input, up to limit bytes.
func (e *env) readInput(in string, limit int) ([]byte, error) {
	var r io.Reader = e.stdin
	if in != "" {
		f, err := os.Open(in)
		if err != nil {
			return nil, i18n.Errorf("can't read %s: %w", "无法读取 %s：%w", in, err)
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

var errTooLarge = i18n.NewError("the plaintext is larger than 64 KiB", "明文超过 64 KiB")

func (e *env) kmsEncryptCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var in, ctxText string
	cmd := &cobra.Command{
		Use:   i18n.T("encrypt <key>", "encrypt <密钥>"),
		Short: i18n.T("Encrypt standard input or the --in file (up to 64 KiB) and print ciphertext starting with envark:v1:", "加密标准输入或 --in 文件（最多 64 KiB），输出 envark:v1: 开头的密文"),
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
				return call.explain(err, rightCrypt)
			}
			fmt.Fprintln(e.stdout, ct)
			return nil
		},
	}
	k.register(cmd)
	cmd.Flags().StringVar(&in, "in", "", i18n.T("File to encrypt (default: standard input)", "要加密的文件（默认读标准输入）"))
	cmd.Flags().StringVar(&ctxText, "context", "", i18n.T("Context; decryption needs the same one", "上下文，解密时须给出相同的上下文"))
	return cmd
}

func (e *env) kmsDecryptCmd(f *rootFlags) *cobra.Command {
	var k kmsFlags
	var in, out, ctxText string
	cmd := &cobra.Command{
		Use:   i18n.T("decrypt <key>", "decrypt <密钥>"),
		Short: i18n.T("Decrypt ciphertext from standard input or the --in file and print the plaintext", "解密标准输入或 --in 文件中的密文，输出明文"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The ciphertext of 64 KiB is about 88 KiB of text.
			data, err := e.readInput(in, 2*maxPlaintext)
			if errors.Is(err, errTooLarge) {
				return i18n.NewError("the ciphertext is too long", "密文过长")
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
				return call.explain(err, rightCrypt)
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
	cmd.Flags().StringVar(&in, "in", "", i18n.T("File holding the ciphertext (default: standard input)", "存有密文的文件（默认读标准输入）"))
	cmd.Flags().StringVarP(&out, "out", "o", "", i18n.T("Write the plaintext to a file (mode 0600)", "把明文写入文件（权限 0600）"))
	cmd.Flags().StringVar(&ctxText, "context", "", i18n.T("Context given when encrypting", "加密时给出的上下文"))
	return cmd
}
