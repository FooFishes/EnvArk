---
id: deployment
scope:
  - deploy/**
  - docker-compose*.yml
  - cmd/**
  - api/**
  - internal/server/**
  - internal/httpapi/**
  - internal/apierr/**
  - internal/config/**
  - internal/db/**
sections:
  scope:
    confirmed_hash: "026186463071"
  components:
    confirmed_hash: "fe942aea5747"
    pending: ["1b5b34e19d7b", "ef0680b85eb8", "86c4ee0ce6b8"]
  server-config:
    confirmed_hash: "76df6a17ac42"
    pending: ["ab5581505432", "72b3fa5a1bea", "e0a557081d76", "33bc3c96b81d", "78961f491f0c"]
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
| Redis | 缓存与消息通道 | 保存登录状态与一次性令牌，在多个服务端之间转发变更推送 |
| `envark`（简写 `eva`） | 命令行工具 | 开发者本地、CI 流水线与服务器上的命令行入口 |
| `envarkd` | 本地守护进程 | 托管本地 `.env`、接收服务端实时推送，并可选开启内网网关 |

- Web 控制台与服务端独立发版、独立部署。
- Web 控制台更新时，服务端不需要重启，也不需要重新解封根密钥。
- 服务端、`envark` 与 `envarkd` 都使用 Go 编写，维护在同一个代码仓库中。
- EnvArk 定义的环境变量都以 `ENVARK_` 开头。
  - `envark` 与 `envarkd` 还读取操作系统与 CI 设置的 `SHELL`、`ZDOTDIR`、`XDG_RUNTIME_DIR`、`DISPLAY`、`WAYLAND_DISPLAY`、`SSH_CONNECTION`、`ACTIONS_ID_TOKEN_REQUEST_URL` 与 `ACTIONS_ID_TOKEN_REQUEST_TOKEN`。
- 延迟任务与动态凭据的到期回收由服务端定时查询 PostgreSQL 执行。
- 项目级配置文件固定为项目根目录下的 `.envark.yaml`。
- Web 控制台使用 React 与 TypeScript 编写，源码在仓库的 `web/` 目录，是独立的前端工程。
  - Web 控制台不嵌入服务端的二进制文件。
  - 开发者构建或开发 Web 控制台时，不需要安装 Go，也不需要运行服务端。
  - 开发者执行 `pnpm dev` 时，Web 控制台用模拟数据响应全部接口。
  - 开发者执行 `pnpm dev:server` 时，Web 控制台把 `/api/`、`/mcp`、`/oauth/` 与 `/.well-known/oauth-` 下的请求转发到 `ENVARK_SERVER_URL` 指定的服务端，没有设置时转发到 `http://localhost:8080`。
- Web 控制台容器把 `/api/`、`/mcp`、`/oauth/` 与 `/.well-known/oauth-` 下的请求转发到环境变量 `ENVARK_SERVER_URL` 指定的服务端。
- 服务端在 Go 代码中声明 REST API，并把接口契约导出为仓库中的 `api/openapi.json`。
  - Web 控制台的接口类型与请求函数都从 `api/openapi.json` 生成。
  - 服务端新增或修改接口时，开发者执行 `go generate ./api` 重新导出 `api/openapi.json`，并与代码一起提交。
- 开发者在仓库根目录执行 `docker compose up --build` 时，本机启动 PostgreSQL、Redis、服务端与 Web 控制台，浏览器访问 `http://localhost:8080`。
  - 开发者第一次启动前，把 `envark-server keygen` 输出的根密钥写入仓库根目录 `.env` 文件的 `ENVARK_MASTER_KEY`。

## 服务端配置 {#server-config}

服务端的配置都来自环境变量。运维人员部署服务端时，按下表设置。

| 环境变量 | 作用 | 没有设置时 |
|---|---|---|
| `ENVARK_DATABASE_URL` | PostgreSQL 连接地址 | 服务端无法启动 |
| `ENVARK_REDIS_URL` | Redis 连接地址 | 服务端无法启动 |
| `ENVARK_MASTER_KEY` 或 `ENVARK_MASTER_KEY_FILE` | 根密钥，或保存根密钥的文件路径，见 @encryption#unseal | 服务端无法启动 |
| `ENVARK_HTTP_ADDR` | 监听地址 | `:8080` |
| `ENVARK_COOKIE_SECURE` | 登录凭据只通过 HTTPS 发送 | `true` |
| `ENVARK_SESSION_IDLE` | 用户多久没有操作时登录失效 | {30} 分钟 |
| `ENVARK_SESSION_MAX_AGE` | 用户登录多久后登录失效 | {24} 小时 |
| `ENVARK_TRUSTED_PROXIES` | 可信反向代理的网段；审计日志只采信这些代理转发的来源 IP | 不采信任何转发的来源 IP |
| `ENVARK_PUBLIC_URL` | 用户打开 Web 控制台的地址，例如 `https://envark.example.com`；单点登录的回调地址、Passkey 的来源、提醒与邀请邮件中的链接、Agent 接入与 GitHub 授权的地址都由它生成 | 单点登录、Passkey、开放注册、Agent 接入与 GitHub 授权不可用，邀请链接需要手动转交，提醒中不带链接 |
| `ENVARK_WEBAUTHN_RP_ID` | Passkey 绑定的域名 | `ENVARK_PUBLIC_URL` 的主机名 |
| `ENVARK_WEBAUTHN_ORIGINS` | 允许发起 Passkey 验证的来源，多个来源用逗号分隔 | `ENVARK_PUBLIC_URL` 的来源 |
| `ENVARK_MACHINE_TOKEN_TTL` | 机器身份访问令牌的有效期 | {1} 小时 |
| `ENVARK_GATEWAY_ADDR` | 内网网关端口的监听地址，例如 `:8444` | 不开启内网网关 |
| `ENVARK_GATEWAY_PUBLIC_ADDR` | 内网网关连接网关端口使用的地址，例如 `envark.example.com:8444` | `ENVARK_PUBLIC_URL` 的主机名加 `ENVARK_GATEWAY_ADDR` 的端口 |
| `ENVARK_LOG_LEVEL`、`ENVARK_LOG_FORMAT` | 日志级别与格式（`json` 或 `text`） | `info`、`json` |

- 服务端启动时，自动把数据库结构升级到当前版本。
- 服务端启动时读取到的根密钥与实例初始化时的根密钥不一致时，服务端拒绝启动。
- 根密钥的保管方式为手动解封时，部署中不设置 `ENVARK_MASTER_KEY` 与 `ENVARK_MASTER_KEY_FILE`，服务端启动后处于封存状态，见 @encryption#unseal。
- 运维人员在本机通过 HTTP 访问 EnvArk 时，把 `ENVARK_COOKIE_SECURE` 设为 `false`。
- `ENVARK_PUBLIC_URL` 不是以 http 或 https 开头的完整地址时，服务端拒绝启动。
- 网关端口自己处理 TLS。运维人员在网关端口前放置反向代理时，按 TCP 转发，不按 HTTPS 转发。
- 设置了 `ENVARK_GATEWAY_ADDR`，但 `ENVARK_GATEWAY_PUBLIC_ADDR` 与 `ENVARK_PUBLIC_URL` 都没有设置时，服务端拒绝启动。
- `envarkd` 注册内网网关使用的 `ENVARK_GATEWAY_TOKEN` 见 @integrations#gateway。
