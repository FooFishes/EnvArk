---
id: kms
scope:
  - internal/kms/**
sections:
  operations:
    confirmed_hash: "592c10755e8d"
  remote-signing:
    confirmed_hash: "240fecbb030d"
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
