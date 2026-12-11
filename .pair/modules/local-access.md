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
    pending: ["4aedc23831a8"]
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
- `.envark.yaml` 提交进项目的 Git 仓库，团队成员克隆项目后执行一次 `envark link` 即可使用同一份绑定。
  - `.envark.yaml` 记录服务端地址、组织、项目、默认环境、文件夹路径、`.env` 的位置与证书的导出路径，不记录任何密钥值。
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

## 命令行登录 {#login}

开发者在自己的电脑上执行 `envark login`，在浏览器中确认后，`envark` 以开发者本人的身份读取密钥。服务器与 CI 上的 `envarkd` 使用机器身份，见 @identity#machine-auth。

- 开发者执行 `envark login` 时，浏览器打开 Web 控制台的确认页，确认页显示设备名称与一个短码。
  - 终端同时显示同一个短码，开发者核对两边的短码一致后再确认。
- 开发者在确认页点击「允许」时，`envark login` 登录成功，终端显示登录的账号与组织。
- 开发者在确认页点击「拒绝」时，`envark login` 登录失败，终端显示「登录已被拒绝」。
- 开发者在没有浏览器的环境（例如 SSH）中执行 `envark login` 时，终端显示一个网址与短码。
  - 开发者在任意设备上打开该网址、登录 Web 控制台并输入短码后，确认页与浏览器登录相同。
- 短码超过 {10} 分钟没有被确认时，`envark login` 登录失败，终端提示重新执行 `envark login`。
- 浏览器中还没有登录 Web 控制台时，确认页先显示登录页面，开发者完成登录（包括两步验证与单点登录）后回到确认页。
- `envark` 把登录凭据保存在系统钥匙串中：Windows 凭据管理器、macOS 钥匙串或 Linux Secret Service。
  - 系统没有可用的钥匙串时，`envark login` 登录失败，终端说明原因，不把凭据写入明文文件。
- 开发者执行 `envark logout` 时，`envark` 删除钥匙串中的凭据，该设备的命令行登录同时失效。
- 开发者在「个人设置」中可以看到每台设备的命令行登录，包括设备名称、登录时间与最近使用时间。
  - 开发者点击某台设备的「吊销」时，该设备的命令行登录立即失效。
- 开发者修改密码或被停用时，开发者全部设备的命令行登录都失效。
