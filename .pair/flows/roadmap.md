---
id: roadmap
sections:
  phase-1:
    confirmed_hash: "ba24d7a69c3f"
  phase-2:
    confirmed_hash: "8305f8096437"
    pending: ["a4da1db7582c", "6faa31ea24fd"]
  phase-3:
    confirmed_hash: "7cde704ac88d"
---
# 分阶段落地路线

EnvArk 分三个阶段逐步交付。第一阶段优先替代开发者手头项目中的 `.env` 文件与零散证书，后续阶段依次补齐远程签名、外部同步、自动轮换与高安全部署能力。

## 第一阶段：核心可用 {#phase-1}

第一阶段交付后，个人开发者与团队可以用 EnvArk 统一管理全部项目密钥与外部证书。

- 服务端基础能力：PostgreSQL 与 Redis 存储、三层加密（@encryption#envelope）、急救恢复卡与备份恢复（@backup）、审计日志（@access-control#audit）。
- 组织与密钥结构：组织、项目、环境、文件夹与跨项目引用（@secrets#hierarchy、@secrets#shared）。
- 访问控制：路径策略与动作权限（@access-control#path-policy、@access-control#actions）。
- 用户登录认证：本地账号、两步验证与 OIDC 单点登录（@identity#human-auth）。
- 机器身份认证：AppRole 与 OIDC 联邦认证（@identity#machine-auth）。
- 密钥核心能力：三种值类型、历史版本与回滚（@secrets#types、@secrets#versions）。
- 本地接入工具：`envark` 与 `envarkd`，支持托管 `.env`、交互式会话、单次注入与实时同步（@local-access）。
- 外部证书管理：证书托管、自动解析与到期提醒、格式转换（@certificates#types、@certificates#expiry、@certificates#formats）。
- Web 控制台基础版（@web-console）。

## 第二阶段：远程签名与外部同步 {#phase-2}

第二阶段交付后，发版签名不再需要把私钥放到 CI 节点上，密钥变更可以自动同步到外部平台，并支持内部私有 CA 签发。

- 轻量 KMS 与远程签名：含签名审计与审批保护（@kms、@remote-signing、@access-control#change-request）。
- 外部平台同步：首批支持 GitHub Actions、Jenkins 与 Cloudflare（@integrations#sync）。
- Docker Compose 文件密钥：`envarkd` 把每个密钥写成一个文件并实时更新（@local-access#link/compose）。
- 内置私有 CA：根 CA 与中间 CA 管理、签发模板与内部节点自动续期（@certificates#private-ca）。

## 第三阶段：自动轮换与高安全部署 {#phase-3}

第三阶段交付后，EnvArk 可以穿透内网管理数据库密码与动态凭据，并补齐高安全部署需要的临时授权与手动解封能力。

- 内网网关：基于 `envarkd --gateway` 反向接入内网（@integrations#gateway）。
- 数据库密码自动化：PostgreSQL 与 Redis 的自动轮换与动态凭据（@integrations#rotation）。
- 临时授权：按时间或次数自动收回权限（@access-control#jit）。
- 根密钥手动解封：支持完整根密钥与分片解封（@encryption#unseal）。
