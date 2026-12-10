---
id: deployment
scope:
  - deploy/**
  - docker-compose*.yml
sections:
  scope:
    confirmed_hash: "026186463071"
  components:
    confirmed_hash: "5910789ad949"
---
# 部署与产品边界

EnvArk 是面向个人开发者与多人协作团队的自部署密钥、证书与轻量 KMS 平台。

## 产品边界 {#scope}

EnvArk 聚焦密钥管理、证书托管与内部私有 CA、轻量 KMS 与远程签名，不承担公网证书自动续期、堡垒机代理与代码仓库扫描职责。

| 能力领域 | 定位 | 对应模块或外部工具 |
|---|---|---|
| 密钥管理 | 内置提供 | @secrets |
| 证书托管与内部私有 CA | 内置提供 | @certificates |
| 轻量 KMS 与远程签名 | 内置提供 | @kms |
| 公网 Web 证书自动申请与续期 | 不提供 | Caddy、Traefik、`acme.sh` 等工具 |
| 特权访问堡垒机 | 不提供 | Warpgate、Nexterm 等工具 |
| 平台侧代码仓库扫描 | 暂不提供 | — |

- EnvArk 不向 Let's Encrypt 等公网 CA 自动申请或续期证书。
  - 外部工具签发的证书可以上传到 EnvArk 统一托管与分发，见 @certificates#types。
- EnvArk 不代理 SSH、RDP 等远程连接。
  - 堡垒机所需的登录凭据可以通过 @integrations#sync 同步过去。
- EnvArk 暂不扫描代码仓库中泄漏的密钥。
  - 本地防误提交与防泄漏由 @local-access#link 处理。

## 组成部分 {#components}

部署与使用 EnvArk 时，涉及以下服务端组件与客户端工具。

| 组件 | 运行形态 | 职责 |
|---|---|---|
| Web 控制台 | 独立前端容器（Nginx） | 为不同身份的用户提供浏览器操作界面，见 @access-control#roles |
| 服务端 | Go 后端服务 | 提供 REST API、执行后台任务、维持与 `envarkd` 的长连接 |
| PostgreSQL | 关系型数据库 | 持久化保存密钥、证书、历史版本、权限策略与审计日志 |
| Redis | 缓存与队列 | 处理延迟任务、动态凭据到期回收与实时推送 |
| `envark`（简写 `eva`） | 命令行工具 | 开发者本地、CI 流水线与服务器上的命令行入口 |
| `envarkd` | 本地守护进程 | 托管本地 `.env`、接收服务端实时推送，并可选开启内网网关 |

- Web 控制台与服务端独立发版、独立部署。
- Web 控制台更新时，服务端不需要重启，也不需要重新解封根密钥。
- 服务端、`envark` 与 `envarkd` 都使用 Go 编写，维护在同一个代码仓库中。
- EnvArk 读取的所有环境变量都以 `ENVARK_` 开头。
- 项目级配置文件固定为项目根目录下的 `.envark.yaml`。
