---
id: local-access
scope:
  - cmd/envark/**
  - cmd/envarkd/**
  - internal/cli/**
  - internal/agent/**
sections:
  modes:
    confirmed_hash: "c26f6552790c"
  link:
    confirmed_hash: "b175fb7bc13c"
  run:
    confirmed_hash: "aaf5a1db6231"
  activate:
    confirmed_hash: "c7ab02438bf5"
---
# 本地接入

开发者在本地电脑、CI 流水线与服务器上，通过命令行工具 `envark`（简写 `eva`）与本地守护进程 `envarkd` 获取和使用密钥。

## 三种接入方式 {#modes}

EnvArk 提供托管 `.env`、交互式会话与单次注入三种命令行接入方式。三种方式读取到的密钥完全一致，区别在于密钥如何传递给应用程序。

| 接入方式 | 命令 | 适用场景 |
|---|---|---|
| 托管 `.env` | `envark link` | 日常本地开发，IDE 调试按钮直接可用 |
| 交互式会话 | `envark activate [env]` | 在当前终端会话中临时使用 |
| 单次注入 | `envark run -- <cmd>` | 一次性脚本、CI 流水线、未运行守护进程的机器 |

- 三种接入方式读取到的密钥完全相同，只是传递给应用程序的形式不同。
- 应用程序也可以不经命令行工具，直接通过 SDK 或 REST API 读取密钥。

## 托管 `.env` {#link}

开发者在项目目录执行一次 `envark link` 后，`envarkd` 自动维护项目目录中的 `.env` 软链接。IDE 与各类框架按普通 `.env` 读取，真实密钥不写进项目目录。

### 绑定项目 {#bind}

每个项目目录只需执行一次 `envark link` 完成绑定，并防止 `.env` 被误提交到 Git 仓库。

- 开发者在项目目录执行 `envark link` 时，`envark` 把当前目录绑定到指定的项目与环境，并写入 `.envark.yaml`。
- `envark link` 自动把 `.env` 写入 `.git/info/exclude`。
  - 项目原有的 `.gitignore` 保持不变。
  - Git 不把 `.env` 列为未跟踪文件，防止开发者误提交 `.env`。

### Linux、macOS 与 WSL2 {#unix}

在类 Unix 系统上，密钥文件只存放在内存盘中，断电或关机后自动消失。

- `envarkd` 把密钥写入内存盘（例如 `/run/user/$UID`），并在项目目录创建指向该文件的 `.env` 软链接。
- 机器关机或断电时，密钥文件随内存盘一起消失。

### Windows {#windows}

Windows 没有通用的用户内存盘，`envarkd` 把密钥存放在仅当前用户可读的受保护目录中，并在用户离开电脑时自动清除。

- `envarkd` 把密钥写入受保护目录，该目录只允许当前用户访问。
  - 系统支持 EFS 时，受保护目录同时启用 EFS 加密。
- Windows 已开启开发者模式时，`envarkd` 在项目目录创建指向受保护目录的 `.env` 软链接。
- Windows 未开启开发者模式时，`envark link` 执行失败，不在项目目录写入任何 `.env`。
  - 终端提示开发者开启开发者模式，或改用 `envark run` 与 `envark activate`。
- 系统锁屏、用户注销或 `envarkd` 退出时，`envarkd` 覆写并删除受保护目录中的密钥文件。
- 系统解锁时，`envarkd` 重新写入密钥文件。

例外：

- 通过 Windows ProjFS 投影 `.env`（实现密钥完全不落盘）的方式只预留，暂不实现。

### 实时同步 {#hot-sync}

服务端的密钥变更通过 `envarkd` 与服务端之间的长连接实时推送到本地。

- 成员在服务端修改密钥时，已绑定项目中的 `.env` 在 {5} 秒内更新。
- 正在运行的应用程序是否重新读取更新后的 `.env`，由应用程序自己决定。

## 交互式会话 {#activate}

`envark activate` 的用法类似 Python 的 `venv`：开启一个带密钥的子 Shell，退出会话后自动清理。

- 开发者执行 `envark activate [env]` 时，`envark` 启动一个子 Shell，并把所选环境的密钥注入为环境变量。
- 子 Shell 的命令提示符显示当前项目名与环境名。
- 所选环境包含证书时，`envark` 把证书写入临时文件，并把文件路径写入对应的环境变量。
- 开发者退出子 Shell 时，`envark` 自动删除这些临时证书文件。

## 单次注入 {#run}

`envark run` 只为单条命令注入环境变量，不需要依赖 `envarkd`。

- 开发者执行 `envark run -- <cmd>` 时，`envark` 把所选环境的密钥作为环境变量注入并启动 `<cmd>`。
- `<cmd>` 运行结束时，`envark` 随之退出，返回与 `<cmd>` 相同的退出码。
