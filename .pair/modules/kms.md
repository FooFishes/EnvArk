---
id: kms
scope:
  - internal/kms/**
sections:
  operations:
    confirmed_hash: "7255667c1fbf"
  remote-signing:
    confirmed_hash: "240fecbb030d"
  cli:
    confirmed_hash: "878df1992bdb"
    pending: ["be177c1b1978"]
---
# 轻量 KMS 与远程签名

EnvArk 提供轻量 KMS 能力，支持加密、解密、签名与验签四种基础操作。核心场景是远程代码签名：签名私钥始终保存在服务端，CI 节点或协作者的电脑被入侵时，签名私钥也不会泄漏。

## 基础操作 {#operations}

KMS 对外提供加密、解密、签名与验签四种操作，每种操作都需要对应的动作权限。

| 操作 | 调用方提交 | EnvArk 返回 |
|---|---|---|
| 加密 | 明文 | 密文 |
| 解密 | 密文 | 明文 |
| 签名 | 摘要 | 签名值 |
| 验签 | 摘要与签名值 | 校验是否有效 |

- 加密、解密、签名与验签都需要单独授予对应权限，见 @access-control#actions。
- 调用方没有对应权限时，操作被拒绝，并写入审计日志。
- 每把 KMS 密钥属于一个项目，密钥名称在项目内唯一。
- 用户新建 KMS 密钥时选择算法，算法决定密钥的用途。

  | 用途 | 可选的算法 |
  |---|---|
  | 签名与验签 | ECDSA P-256、ECDSA P-384、RSA 2048 位、RSA 3072 位、RSA 4096 位 |
  | 加密与解密 | AES-256-GCM |

- 调用方用签名密钥加解密，或用加解密密钥签名时，操作被拒绝。
- 验签使用「签名」权限。
- RSA 密钥签名时默认使用 PKCS #1 v1.5，调用方可以改用 PSS。
- ECDSA 签名值按 ASN.1 DER 编码返回，与 OpenSSL 和 Cosign 的格式一致。
- 调用方加密时可以附带一段上下文，解密时必须提供相同的上下文，否则解密失败。
- 一次加密的明文最多 {64} KiB。
- 密文只能由加密它的那把 KMS 密钥解密。

## 远程签名 {#remote-signing}

签名私钥始终留在服务端，调用方只向 EnvArk 提交制品摘要，取回签名值后在本地自行封装。完整交互链路见 @remote-signing。

| 典型签名密钥 | 常见调用方 |
|---|---|
| Android 发版密钥 | Jenkins 流水线、开发者本地打包环境 |
| Docker 镜像的 Cosign 密钥 | CI 流水线 |
| 固件签名密钥 | 固件构建机 |

- 签名私钥不可导出，任何成员都无法下载或查看签名私钥。
- 调用方提交制品的 SHA-256 摘要时，EnvArk 返回签名值。
  - 制品文件本身不上传到 EnvArk。
- 每次签名都在审计日志中记录制品摘要、调用方与时间。
- 签名密钥开启审批保护时，签名请求进入待审批列表，等待组织管理员批准，见 @access-control#change-request。

## 命令行 {#cli}

`envark kms` 在命令行中调用 KMS 密钥，用于 CI 流水线与开发者本地的发版签名。

| 命令 | 输入 | 输出 |
|---|---|---|
| `envark kms sign <密钥>` | `--file` 或 `--digest` | Base64 签名值；带 `-o` 时把签名值的原始字节写入文件 |
| `envark kms verify <密钥>` | `--file` 或 `--digest`，加上 `--signature` 或 `--signature-file` | 「签名有效」或「签名无效」 |
| `envark kms public-key <密钥>` | — | 公钥（PEM）；带 `-o` 时写入文件 |
| `envark kms encrypt <密钥>` | 标准输入或 `--in` 文件 | `envark:v1:` 开头的密文 |
| `envark kms decrypt <密钥>` | 标准输入或 `--in` 文件中的密文 | 明文；带 `-o` 时写入权限为 0600 的文件 |

- 开发者给出 `--file` 时，`envark` 在本地计算文件的 SHA-256 摘要，只把摘要提交给 EnvArk。
- `envark kms` 按 `--project`、当前目录的 `.envark.yaml` 的顺序确定密钥所在的项目。
- `envark kms` 的认证方式与 `envark run` 相同，见 @local-access#run。
- 签名无效时，`envark kms verify` 以退出码 1 结束。
- 开发者给出 `--pss` 时，RSA 密钥改用 PSS 签名与验签。
- `envark kms encrypt` 读到的明文超过 {64} KiB 时，`envark` 不提交请求，直接报错。
- 调用方没有权限时，`envark` 写明密钥名称与缺少的权限，例如「没有 KMS 密钥 conf 的签名权限」。
- 调用方看不到密钥时，`envark` 提示「找不到项目 web 中的 KMS 密钥 cosign，或没有查看权限」。
- 解密失败时，`envark` 提示密文不正确、不是这把密钥加密的，或上下文与加密时不同。
- 签名密钥开启审批保护时，`envark kms sign` 提交签名请求，在标准错误输出中写明请求编号，然后等待批准。
  - 请求被批准时，`envark kms sign` 输出签名值，与没有审批保护时相同。
  - 请求被拒绝时，`envark kms sign` 写明拒绝原因，以退出码 1 结束。
  - 请求被撤回、过期或批准后无法签名时，`envark kms sign` 写明原因，以退出码 1 结束。
  - 等待超过 `--wait` 时，`envark kms sign` 以退出码 1 结束，请求保持待审批；`--wait` 默认为 {30} 分钟。
  - 开发者给出 `--note` 时，审批人在请求中看到这段说明。
