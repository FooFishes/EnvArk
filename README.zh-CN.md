<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.png">
  <img src="docs/images/logo.png" width="112" alt="EnvArk 标志">
</picture>

# EnvArk

**面向开发者与团队的自托管密钥、证书与轻量 KMS 平台。**

散落在各台电脑上的 `.env`、躺在聊天记录里的证书、放在每台 CI 机器上的签名私钥，都交给一台你自己运行的服务端。

[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-1d1d1f)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![React](https://img.shields.io/badge/React-19-149ECA?logo=react&logoColor=white)](web/package.json)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-18-4169E1?logo=postgresql&logoColor=white)](docker-compose.yml)
[![Status](https://img.shields.io/badge/status-pre--release-e8c468)](#项目状态)

[English](README.md)&emsp;简体中文

<img src="docs/images/secrets-zh.png" alt="EnvArk 控制台：一个项目环境中的密钥" width="100%">

</div>

## 为什么用 EnvArk

大多数团队从 `.env` 文件起步。然后某个值被提交进了 Git，同事拿着过期的副本跑程序，证书在周五深夜到期，发版签名私钥出现在每一台 CI 机器上。EnvArk 把这些都收进一个由你掌控的地方：

- **每个密钥只有一份。** 项目、环境、文件夹三层结构，带历史版本、回滚与跨项目引用，共用的 API Key 只需要改一次。
- **不用再到处复制。** `envark` 把密钥交给应用：托管的 `.env`、带密钥的子 Shell、或者只对一条命令生效的 `envark run`，并且实时同步。
- **证书会提醒你。** 上传任何证书（Web、移动推送、支付、mTLS），自动解析并在到期前提醒；内部服务的证书可以由你自己的私有 CA 签发。
- **签名不必交出私钥。** CI 只发送摘要，EnvArk 用不出服务端的私钥签名，可以要求先经过审批。
- **为审计而设计。** 路径权限、审批、临时授权与完整的审计日志。

## 功能

<table>
<tr>
<td width="50%" valign="top">

### 🔑 密钥管理
- 项目 → 环境 → 文件夹，可以并排对比环境
- 单行、多行与文件三种值类型（最大 100 MiB）
- 完整的历史版本，可回滚单条密钥或整个环境
- `${shared.prod.OPENAI_API_KEY}` 形式的引用，跟随来源变化
- 一次性分享链接、全局搜索、从 `.env` 导入

</td>
<td width="50%" valign="top">

### 💻 本地接入
- `envark link`：托管的 `.env` 软链接，由 `envarkd` 实时同步
- `envark activate`：环境变量里带密钥的子 Shell
- `envark run -- <命令>`：只为一条命令注入，不落盘
- 通过 `--secrets-dir` 提供 Docker Compose 文件密钥
- 凭据存进系统钥匙串，密钥文件放在内存盘中

</td>
</tr>
<tr>
<td valign="top">

### 📜 证书与私有 CA
- 托管 Web、移动推送、支付与客户端证书及其私钥
- 自动解析、证书链检查，到期前通过邮件或 Webhook 提醒
- 格式转换：PEM、DER、PKCS #12、JKS
- 内置根 CA 与中间 CA、签发模板、CRL
- `envark cert issue` 申请证书，由 `envarkd` 自动续期

</td>
<td valign="top">

### ✍️ KMS 与远程签名
- 签名（RSA、ECDSA）与加解密（AES-256-GCM）密钥，私钥不可导出
- `envark kms sign --file app.aab`：只发送 SHA-256 摘要
- 可选的审批保护：审批通过后才能签名发版
- 每一次签名都记入审计日志

</td>
</tr>
<tr>
<td valign="top">

### 🔄 同步、轮换与内网网关
- 把密钥推送到 GitHub Actions、Jenkins 与 Cloudflare Workers；同步到 GitHub 时，可以通过实例自己的 GitHub App 授权仓库，也可以填写访问令牌
- PostgreSQL 与 Redis 密码自动轮换
- 短期有效的数据库动态凭据
- 通过 `envarkd --gateway` 接入内网，不需要开放入站端口

</td>
<td valign="top">

### 🛡️ 权限与审计
- 组织、用户组、内置与自定义身份、路径策略
- 密码、Passkey、邮件链接、OIDC 单点登录可并存；两步验证支持 TOTP 与 Passkey
- 机器身份：AppRole，或面向 CI 的 OIDC 联邦认证（无需保存 Secret）
- AI Agent 通过远程 MCP 接入，只能在你授权的范围内操作，看不到任何值
- 审批、临时授权（按时间或单次有效）、可导出的审计日志

</td>
</tr>
</table>

## 截图

<table>
<tr>
<td width="50%" valign="top"><img src="docs/images/certs-zh.png" alt="托管证书与到期标记"><p align="center"><b>证书</b></p></td>
<td width="50%" valign="top"><img src="docs/images/kms-zh.png" alt="开启了审批保护的 KMS 密钥"><p align="center"><b>KMS</b></p></td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/sync-zh.png" alt="GitHub Actions、Jenkins 与 Cloudflare 同步目标"><p align="center"><b>同步与轮换</b></p></td>
<td width="50%" valign="top"><img src="docs/images/approvals-zh.png" alt="待审批的签名与密钥变更"><p align="center"><b>审批</b></p></td>
</tr>
</table>

<details>
<summary>审计日志</summary>

<img src="docs/images/audit-zh.png" alt="带筛选与导出的审计日志">

</details>

## 快速开始

需要 Docker（含 Compose）与 Go 1.27（只用来生成根密钥）。

```sh
git clone https://github.com/FooFishes/EnvArk.git
cd EnvArk

# 1. 生成根密钥。妥善保管：它能解密全部数据。
echo "ENVARK_MASTER_KEY=$(go run ./cmd/envark-server keygen)" > .env

# 2. 启动 PostgreSQL、Redis、服务端与控制台。
docker compose up --build
```

打开 <http://localhost:8080>。首次访问时会引导你创建管理员并打印**急救恢复卡**；根密钥丢失时，用它在新实例上恢复快照。

> [!NOTE]
> compose 文件在本机以 HTTP 提供服务。本机试用以外的场景，请放在 HTTPS 之后，并设置 `ENVARK_PUBLIC_URL`（见[配置](#配置)）。

## 使用命令行

安装 `envark`（以及简写 `eva`）与常驻进程 `envarkd`：

```sh
go install github.com/FooFishes/EnvArk/cmd/envark@latest
go install github.com/FooFishes/EnvArk/cmd/envarkd@latest
```

登录一次，然后绑定项目目录：

```sh
envark login --server https://envark.example.com   # 在浏览器中确认
cd ~/code/payment-api
envark link -p payment-api -e dev                  # 写入 .envark.yaml（提交进仓库）与托管的 .env
```

同事克隆仓库后执行一次 `envark link`，就得到相同的绑定。同一份密钥的其他用法：

```sh
envark activate staging          # 带 staging 密钥的子 Shell，exit 后清理
envark run -e prod -- ./migrate  # 只为一条命令注入
envark status                    # 登录、绑定与同步状态
```

### 在 CI 中

GitHub Actions 用 OIDC 联邦认证登录：在控制台为仓库添加一条信任规则后，不需要保存任何 Secret：

```yaml
permissions:
  id-token: write
steps:
  - run: envark run -p payment-api -e prod -- ./deploy.sh
    env:
      ENVARK_SERVER: https://envark.example.com
      ENVARK_ORG: acme
```

其他平台可以用 AppRole（`ENVARK_CLIENT_ID` 与 `ENVARK_CLIENT_SECRET`）、访问令牌（`ENVARK_TOKEN`），或该平台的 OIDC 令牌（`ENVARK_OIDC_TOKEN` 或 `ENVARK_OIDC_TOKEN_FILE`）。

签名发版，私钥不离开服务端：

```sh
envark kms sign android-release --file app-release.aab -o app-release.sig
```

输出跟随系统语言，有 English 与简体中文；可以用 `ENVARK_LANG=en` 或 `ENVARK_LANG=zh-CN` 指定。

### 在 AI Agent 中（MCP）

Claude、ChatGPT、Cursor 等 Agent 可以通过远程 MCP 操作 EnvArk，在云端或任何机器上都可以使用，不需要在那里登录命令行。实例管理员先在「实例设置 → Agent 接入」开放，再把地址添加到 Agent，例如在 Claude Code 中：

```sh
claude mcp add --transport http envark https://envark.example.com/mcp
```

每个用户在浏览器里授权自己的 Agent，选择它能操作全部项目还是指定的项目与环境，以及是否允许写入。Agent 能看到键名与改动记录，看不到值：需要填写值时，Agent 给出一个链接，由你在 EnvArk 的网页里输入，或者由服务端随机生成。EnvArk 的其他功能它也都能使用：删除、回滚、审批、权限改动和涉及机密的操作，都要由你在网页里确认后才执行，结果里的机密只显示给你。管理组织需要另外允许。

MCP 需要设置 `ENVARK_PUBLIC_URL`。自己在 `envark-server` 前放置反向代理时，除 `/api/` 外还要转发 `/mcp`、`/oauth/` 与 `/.well-known/oauth-*`。Claude 网页版与 ChatGPT 从厂商的服务器连接，需要能从公网访问的地址。

### 在 Go 程序中

```go
c, err := envark.New("https://envark.example.com", envark.AppRole(clientID, secret))
if err != nil { /* ... */ }
defer c.Close(ctx)

url, err := c.Get(ctx, envark.Ref{Project: "payment-api", Environment: "prod"}, "DATABASE_URL")
```

SDK 位于 [`sdk/go`](sdk/go)。其他语言直接调用 [`api/openapi.json`](api/openapi.json) 描述的 REST API。

## 架构

<img src="docs/images/architecture-zh.svg" alt="EnvArk 架构：客户端访问 envark-server，数据存入 PostgreSQL 与 Redis；内网中的网关通过出站隧道接入数据库" width="100%">

| 组件 | 作用 |
| --- | --- |
| `envark-server` | Go 编写的 REST API；全部数据加密后存入 PostgreSQL；Redis 保存会话、限流与变更通知 |
| Web 控制台 | 独立的 React 应用，位于 [`web/`](web)，Docker 镜像中由 nginx 提供 |
| `envark` / `eva` | 给人和流水线用的命令行 |
| `envarkd` | 本地常驻进程：托管 `.env`、实时同步、证书续期，以及内网网关 |

### 安全模型

- **分层信封加密。** 根密钥加密每个项目一把的项目主密钥（以及每个组织一把的组织主密钥和系统密钥）；项目主密钥加密每条值的每个版本各自的数据密钥。轮换根密钥只重新加密主密钥，不重新加密底层数据。
- **根密钥保管方式。** 根密钥可以放在部署环境中（自动解封），也可以在每次重启后手动解封：输入完整根密钥，或由多名管理员各自输入 Shamir 分片。
- **急救恢复卡。** 初始化时打印一次；根密钥丢失时，用它在新实例上恢复快照。
- **加密备份。** 定时快照，可用 age 公钥加密，推送到本地磁盘、S3、Cloudflare R2 或 WebDAV，并按份数保留。
- **客户端磁盘上尽量不留东西。** 命令行凭据存进系统钥匙串；`envarkd` 把密钥文件放在内存盘（Linux、macOS），或放在锁屏即清除的 EFS 加密用户目录（Windows）。

## 配置

服务端从环境变量读取设置：

| 变量 | 默认值 | 作用 |
| --- | --- | --- |
| `ENVARK_DATABASE_URL` | — | PostgreSQL 连接地址 |
| `ENVARK_REDIS_URL` | — | Redis 连接地址（Redis 7 及以上） |
| `ENVARK_MASTER_KEY` / `ENVARK_MASTER_KEY_FILE` | — | 根密钥，或保存根密钥的文件；都不设置时手动解封 |
| `ENVARK_PUBLIC_URL` | — | 用户打开控制台的地址；通知与邀请邮件中的链接、单点登录、Passkey、登录链接、开放注册、Agent 接入与 GitHub App 都需要它 |
| `ENVARK_HTTP_ADDR` | `:8080` | API 的监听地址 |
| `ENVARK_COOKIE_SECURE` | `true` | 会话 Cookie 带 Secure 标记；只在 HTTP 试用时设为 `false` |
| `ENVARK_TRUSTED_PROXIES` | — | 信任其 `X-Forwarded-For` 的代理网段 |
| `ENVARK_SESSION_IDLE` / `ENVARK_SESSION_MAX_AGE` | `30m` / `24h` | 控制台无操作退出时间 / 最长登录时间 |
| `ENVARK_MACHINE_TOKEN_TTL` | `1h` | 机器身份访问令牌的有效期 |
| `ENVARK_GATEWAY_ADDR` / `ENVARK_GATEWAY_PUBLIC_ADDR` | — | 网关端口（自行终止 TLS，需在 TCP 层转发）与网关连接的地址 |
| `ENVARK_WEBAUTHN_RP_ID` / `ENVARK_WEBAUTHN_ORIGINS` | 取自公开地址 | Passkey 依赖方设置 |
| `ENVARK_LOG_LEVEL` / `ENVARK_LOG_FORMAT` | `info` / `json` | 日志 |

`envark-server` 还提供 `migrate`、`keygen`、`openapi` 与 `version` 命令。

## 开发

```text
cmd/            envark-server、envark、eva、envarkd
internal/       服务端各模块（secrets、pki、ca、kms……），agent/ 为命令行与常驻进程
api/            由服务端生成的 OpenAPI 接口契约
web/            React 19 + TypeScript 控制台（TanStack Router 与 Query、Base UI、MSW、Vitest）
sdk/go/         Go 客户端库
deploy/         Dockerfile 与控制台的 nginx 配置
.pair/          产品规则：每个功能的行为，写给人看
```

```sh
go test ./...        # 集成测试另需 ENVARK_TEST_DATABASE_URL 与 ENVARK_TEST_REDIS_URL
go generate ./api    # 修改接口后重新生成 api/openapi.json

cd web
pnpm install
pnpm dev             # 用模拟数据运行控制台，不需要服务端（alice / envark-demo）
pnpm dev:server      # 连接运行中的服务端
pnpm test && pnpm lint
```

控制台的说明见 [`web/README.md`](web/README.md)；提交 Pull Request 前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 项目状态

EnvArk 处于**预发布**阶段。规划的三个阶段都已实现：核心能力（密钥、身份、本地接入、证书、控制台），远程签名、外部同步与私有 CA，以及自动轮换、动态凭据、临时授权与手动解封。首个正式版本发布前，数据库结构可能直接改动而不提供迁移；暂时不要存放无法重建的数据。

发现安全漏洞？请按 [SECURITY.md](SECURITY.md) 私下报告，不要公开提 Issue。

## 许可证

EnvArk 以 [GNU Affero 通用公共许可证 v3.0](LICENSE) 发布。把修改后的版本作为网络服务提供时，必须向它的用户提供修改后的源码。
