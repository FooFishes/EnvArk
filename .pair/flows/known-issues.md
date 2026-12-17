---
id: known-issues
---
# 待修复问题

这篇文档列出代码与已确认规则不一致的地方，来自 2026-12-18 对全部文档与代码的逐条对照。每条写明开发者或用户实际看到的结果，以及应当遵守的规则。修复一条后，Agent 从这篇文档删除该条。

## 安全相关 {#security}

这些问题会让未授权的人执行操作，或让本该失效的登录、连接继续可用，优先修复。

- 服务端处于封存状态时，任何能访问服务端的人都能输入根密钥或分片，也能清除已输入的分片，不需要是实例管理员。规则见 @encryption#unseal。
- 用户打开 Web 控制台后不操作时，控制台每 {15} 秒查询一次审批数量，每次查询都刷新空闲计时，用户永远不会因为空闲被退出登录。规则见 @web-console#entry/login。
- 实例管理员切换根密钥的保管方式时，距上一次验证身份超过 {10} 分钟也不要求重新验证身份。规则见 @web-console#common/danger。
- 命令行登录可以执行 KMS 签名与加解密、按模板签发证书、上传与删除托管证书、申请与收回动态凭据。@local-access#login 规定命令行登录只能读取，而 @kms#cli 与 @certificates#cli 规定 `envark kms`、`envark cert` 的认证方式与 `envark run` 相同，几篇文档的口径需要先统一。
- 服务端有多个副本时，删除内网网关或重新注册网关后，连在其他副本上的旧网关连接继续工作，直到网关自己断开。规则见 @integrations#gateway。

## 服务端 {#server}

服务端的行为与已确认规则不一致。

- 外部同步失败后重试时，EnvArk 只推送值有变化的键，没有把范围内的全部密钥重新推送一次。规则见 @integrations#sync。
- 自动轮换的新密码保存失败后重试时，EnvArk 再次修改数据库中的密码；数据库连不上时，新密码也无法保存到密钥。规则见 @integrations#rotation。
- 身份提供方被移除后，通过该身份提供方登录的组织管理员仍被算作可以登录，组织可能没有能登录的组织管理员。规则见 @identity#org。
- 用户在登录的第二步第 {10} 次输错验证码时，等待验证码的会话没有立即结束，下一次提交时才失败。规则见 @identity#human-auth。
- AppRole 续期时，访问令牌的到期时间被重设为「当前时间加有效时长」，没有在原到期时间上延长 {1} 小时。规则见 @identity#machine-auth/approle。
- 调用方直接调用 API 新建 AppRole 或 OIDC 信任关系时，有效期、最大续期次数与签发方都必须填写，服务端没有默认值。规则见 @identity#machine-auth/approle 与 @identity#machine-auth/oidc-federation。
- 机器身份不能列出自己提交的审批请求，也不能撤回请求。规则见 @access-control#change-request。
- 成员把环境回滚到删除文件夹之前的版本时，同时被删除的空文件夹没有恢复。规则见 @secrets#hierarchy。
- 服务端在快照完成前停止时，已经推送成功的存储目标也被记为失败。规则见 @backup#snapshots。
- 用户输入格式不正确的根密钥或分片时，「实例审计」没有记录这次解封失败。规则见 @encryption#unseal。

## 命令行 {#cli}

`envark` 与 `envarkd` 的行为与已确认规则不一致。

- 项目目录中已有普通 `.env` 时，`envark link` 执行失败，但失败前已经写入 `.envark.yaml`，并把 `.env` 写入了 `.git/info/exclude`，开发者原有的 `.env` 从此被 Git 忽略。规则见 @local-access#link。
- `envarkd` 没有运行时，`envark unlink` 报错退出，`.env` 软链接留在项目目录中。规则见 @local-access#link。
- 开发者执行 `envark link` 时，被忽略的同名键与没有「读取」权限的键只写进 `envarkd` 的日志，终端不显示。规则见 @local-access#modes。
- Jenkins 等 GitHub Actions 以外的流水线用 OIDC 联邦认证时，`envark` 没有读取 OIDC 令牌的方式。规则见 @remote-signing。

## Web 控制台 {#console}

Web 控制台的界面与已确认规则不一致。

- 用户没有被授权访问任何项目时，侧边菜单仍显示「密钥」与「审批」。规则见 @web-console#visibility。
- 用户打开没有指向任何页面的链接时，控制台总是打开「密钥」，没有打开侧边菜单中的第一个菜单。规则见 @web-console#entry/first-page。
- 用户只有「查看」权限时，「用户」「用户组」「路径策略」页面隐藏了按钮，但没有显示「只读」标签。规则见 @web-console#visibility。
- 以下列表上方没有搜索框，超过 {50} 行时没有分页：KMS 密钥、同步与轮换的 5 个标签页、审批请求、临时授权、审批保护、私有 CA、备份快照。规则见 @web-console#common/lists。
  - 机器身份与身份提供方列表有搜索框，但没有分页。
  - 身份提供方的搜索文字与密钥表的筛选在刷新页面后丢失。
  - KMS 列表只有名称可以点击，整行不能点击。
- KMS 密钥列表没有显示是否开启了审批保护。规则见 @web-console#kms。
- 其他用户在用户填写期间修改了同一资源时，只有密钥的保存与回滚会提示，其他表单直接覆盖；提示文字是「内容已被其他人修改」，应为「内容已被其他用户修改」。规则见 @web-console#common/forms。
- 用户关闭有未保存内容的对话框式表单或邮件发信页时，控制台不要求确认。规则见 @web-console#common/forms。
- 用户关闭审批保护时，控制台没有确认对话框。规则见 @web-console#common/danger。
- 用户的权限被收回时，页面显示「没有权限执行此操作」，应为「无权执行此操作」。规则见 @web-console#common/errors。
- 项目页顶部的路径没有上级的「密钥」。规则见 @web-console#layout。
- 控制台不能修改项目描述，API 可以。规则见 @web-console#configurable。
- 服务端无法连接时，项目页同时显示两条「无法连接服务端」。规则见 @web-console#common/explanations。
- KMS 列表、动态凭据、到期提醒 Webhook、临时授权、证书详情与证书列表的空状态中，有解释系统运作方式的句子。规则见 @web-console#common/explanations。
- 密钥有未保存的改动时，「回滚到此版本」被隐藏，应为不可点击。规则见 @web-console#secrets/history。

## 需要修改文档的地方 {#doc-drift}

代码的做法合理，已确认的文档需要改成与代码一致。

- @encryption#envelope 只写了根密钥、项目主密钥与数据密钥三层。代码还有组织主密钥与系统密钥：CA 私钥由组织主密钥直接加密，KMS 密钥由项目主密钥直接加密，两步验证的种子与身份提供方的 Secret 由系统密钥加密。
- @deployment#components 写的是 Redis 处理延迟任务与动态凭据到期回收。实际上这些任务由服务端轮询 PostgreSQL 完成，Redis 保存登录状态、一次性令牌与变更推送。
- @deployment#server-config 的环境变量表缺少 `ENVARK_GATEWAY_ADDR`、`ENVARK_GATEWAY_PUBLIC_ADDR` 与 `envarkd` 的 `ENVARK_GATEWAY_TOKEN`。
- @deployment#components 写的是全部环境变量都以 `ENVARK_` 开头。`envark` 与 `envarkd` 还读取 `SHELL`、`XDG_RUNTIME_DIR`、`DISPLAY`、`WAYLAND_DISPLAY`、`SSH_CONNECTION` 与 `ACTIONS_ID_TOKEN_REQUEST_URL`。
