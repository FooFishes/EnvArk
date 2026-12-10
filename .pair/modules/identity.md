---
id: identity
scope:
  - internal/identity/**
  - internal/auth/**
sections:
  org:
    confirmed_hash: "1e859d99d97e"
  share-link:
    confirmed_hash: "f51fda07fc65"
  human-auth:
    confirmed_hash: "aa5eeae6dd51"
  machine-auth:
    confirmed_hash: "859a7f0504f4"
---
# 组织与身份认证

EnvArk 通过组织与用户组管理成员结构，并为人类用户与自动化机器提供对应的登录认证方式。

## 组织结构 {#org}

EnvArk 采用「组织 → 用户组 → 用户」的结构归类成员并分配权限。

- 组织管理员可以把用户加入用户组，例如后端组、移动端组、外部协作组。
- 一个用户可以同时属于多个用户组。
- 组织管理员可以把权限授予用户组，也可以直接授予单个用户。

## 一次性分享链接 {#share-link}

成员可以通过一次性链接，将单条密钥分享给组织外的人员。

- 成员可以为单条密钥生成一次性分享链接。
- 分享链接被打开一次后立即失效。
- 分享链接在 {24} 小时内未被打开时自动失效。

## 用户登录 {#human-auth}

用户可以使用本地账号登录，也可以通过组织接入的身份提供方进行单点登录。

- 用户可以使用本地账号与密码登录。
- 用户可以绑定 Passkey 或 TOTP 作为两步验证。
- 实例管理员可以接入任意标准 OIDC 身份提供方（例如 GitHub、Authentik、Authelia）实现单点登录。

## 机器身份 {#machine-auth}

CI 流水线、自动化脚本与服务器上的 `envarkd` 通过机器身份访问 EnvArk，支持 AppRole 与 OIDC 联邦认证两种方式。

### AppRole {#approle}

AppRole 适用于 Jenkins、服务器上的 `envarkd` 等不支持签发 OIDC 令牌的调用方。

- 组织管理员创建 AppRole 时，EnvArk 生成一组 Client ID 与 Secret。
- 组织管理员可以为 AppRole 配置 IP 白名单、有效期与最大续期次数。
- 请求来源不在 IP 白名单内时，认证失败。
- AppRole 超过有效期或达到最大续期次数时，认证失败。

### OIDC 联邦认证 {#oidc-federation}

OIDC 联邦认证适用于 GitHub Actions 等能签发 OIDC 令牌的流水线，流水线中不需要保存任何静态密钥。

- 组织管理员按仓库名、分支与环境配置信任规则。
- 流水线使用所属平台签发的 OIDC 令牌，向 EnvArk 换取访问令牌。
- 令牌中的仓库名、分支或环境不符合信任规则时，认证失败。
