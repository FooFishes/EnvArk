---
id: integrations
scope:
  - internal/providers/**
  - internal/gateway/**
sections:
  sync:
    confirmed_hash: "9286f1457cc9"
  rotation:
    confirmed_hash: "31f8fe89c3af"
  gateway:
    confirmed_hash: "2e4a7253721c"
---
# 外部同步、自动轮换与内网网关

EnvArk 支持把密钥同步到外部平台、定期轮换数据库密码并按需签发动态凭据，并通过内网网关访问内网数据库。外部平台与数据库接入支持按平台扩展。

## 外部同步 {#sync}

成员为环境或文件夹绑定同步目标后，EnvArk 会在密钥变更时自动把最新值推送到外部平台。

| 首批同步目标 | 推送目标位置 |
|---|---|
| GitHub Actions | 仓库或环境的 Secrets |
| Jenkins | Credentials |
| Cloudflare | Workers 等服务的 Secrets 与环境变量 |
| Docker | Docker Secrets |

- 成员可以为环境或文件夹配置外部同步目标，首批支持 GitHub Actions、Jenkins、Cloudflare 与 Docker。
- 成员修改已配置同步的密钥时，EnvArk 自动把新值推送到同步目标。

## 自动轮换与动态凭据 {#rotation}

EnvArk 支持定期更换数据库密码，也支持按需为成员创建有时限的临时数据库账号。

| 能力 | 行为说明 | 首批支持的数据库 |
|---|---|---|
| 自动轮换 | 定期更换数据库密码，并更新 EnvArk 中保存的值 | PostgreSQL、Redis |
| 动态凭据 | 按需创建临时数据库账号，到期后自动删除 | PostgreSQL、Redis |

- 成员为数据库密码开启自动轮换时，EnvArk 每 {30} 天更换一次密码，并更新 EnvArk 中保存的值。
- 成员申请动态凭据时，EnvArk 在目标数据库中创建一个临时账号。
- 临时账号在 {1} 小时后到期，EnvArk 自动删除该账号。
- 自动轮换与动态凭据首批支持 PostgreSQL 与 Redis。

## 内网网关 {#gateway}

数据库部署在内网、服务端无法直接访问时，可以由内网服务器上的 `envarkd` 充当网关，不需要部署独立的网关组件。

- 组织管理员在内网服务器上执行 `envarkd --gateway` 时，`envarkd` 主动连接服务端，并保持一条 mTLS 长连接。
- 服务端通过这条连接访问内网数据库，执行密码轮换与动态凭据操作。
- 内网环境不需要开放任何入站端口。
