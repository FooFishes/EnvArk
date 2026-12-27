---
id: local-access
scope:
  - cmd/envark/**
  - cmd/envarkd/**
  - internal/cli/**
  - internal/agent/**
sections:
  modes:
    confirmed_hash: "17d928d728ef"
    pending: ["d130d91387d8", "7111e356c71f", "3cc14ab807ac", "4f95296db286", "45564cc25936"]
  link:
    confirmed_hash: "41ffbbd9a221"
    pending: ["479e2d7872c9", "761326328087", "7c1b478757d6", "027328116ee4", "e51f01569067", "c9fe21aaf150", "367ee2d633db", "6795cfdf9eb0", "196069255ed8"]
  run:
    confirmed_hash: "c7ac41131bcf"
    pending: ["c1118a6e6480", "1583e0ca7836", "24871574a9f8", "144b07e0a996", "5803fb2e4829"]
  activate:
    confirmed_hash: "b2d3d7d665a4"
  login:
    confirmed_hash: "ca15bbfcaaa1"
    pending: ["5fb912b92bc9", "ffda33951e6f", "8216eba5f935"]
---
# 本地接入

开发者在本地电脑、CI 流水线与服务器上，通过命令行工具 `envark`（简写 `eva`）与本地守护进程 `envarkd` 获取和使用密钥。

## 终端语言 {#cli-language}

`envark` 与 `envarkd` 的输出有 English 与简体中文两种语言。

- 开发者没有设置 `ENVARK_LANG` 时，`envark` 使用系统语言；系统语言为任何一种中文时显示简体中文，其他情况显示 English。
- 设置 `ENVARK_LANG=en` 或 `ENVARK_LANG=zh-CN` 时，`envark` 使用指定的语言。
- `envarkd` 用执行命令的终端的语言回应 `envark`。

## 三种接入方式 {#modes}

EnvArk 提供托管 `.env`、交互式会话与单次注入三种命令行接入方式。三种方式读取到的密钥完全一致，区别在于密钥如何传递给应用程序。

| 接入方式 | 命令 | 适用场景 |
|---|---|---|
| 托管 `.env` | `envark link` | 日常本地开发，IDE 调试按钮直接可用 |
| 交互式会话 | `envark activate [env]` | 在当前终端会话中临时使用 |
| 单次注入 | `envark run -- <cmd>` | 一次性脚本、CI 流水线、未运行守护进程的机器 |

- 三种接入方式读取到的密钥完全相同，只是传递给应用程序的形式不同。
- 应用程序也可以不经命令行工具，直接通过 SDK 或 REST API 读取密钥。
  - Go 程序使用仓库中 `sdk/go` 目录的 Go 模块，以 AppRole 或 CI 平台的 OIDC 令牌登录，按组织、项目、环境与可选的文件夹读取全部值或单个键的值。
  - 读取单个键时，只有这个键记为一次读取。
  - Go 模块在访问令牌到期前自动续期；访问令牌不能再续期时，Go 模块重新登录。
  - Go 模块按 REST API 的接口定义收发请求，版本号与服务端的发布版本相同。
  - 其他语言的程序直接调用 REST API。
- 绑定的文件夹及其子文件夹中有同名的键时，层级较浅的文件夹中的值生效，被忽略的键名显示在终端。
- 注入的变量覆盖同名的已有环境变量。
- 没有「读取」权限的键不注入，终端列出这些键名。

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
- 项目目录不在 Git 仓库中时，`envark link` 照常绑定，终端提示没有写入排除规则。
- 项目目录中已有普通的 `.env` 文件时，`envark link` 执行失败，`envarkd` 不覆盖该文件。
  - `envark link` 失败时不写入任何文件，`.envark.yaml` 与 `.git/info/exclude` 都保持原样。
- `envarkd` 拒绝绑定时，`envark link` 把 `.envark.yaml` 与 `.git/info/exclude` 还原为执行前的内容，项目目录中不留下 `.env` 软链接。
  - `envarkd` 拒绝绑定的情况包括：`password_key` 写明的键不在绑定的环境中、没有读取环境的权限、找不到托管证书、证书不能按 `format` 导出、`envarkd` 无法启动。
  - 终端写明失败的原因，以及涉及的键、证书或路径。
- 已绑定的项目目录再次执行 `envark link` 失败时，`envarkd` 继续按原来的 `.envark.yaml` 维护 `.env`。
- `.env` 与证书的导出路径都必须在项目目录内。
- `.envark.yaml` 的 `certs` 可以列出项目中的托管证书，每一项写明证书名称（`cert`）、导出路径（`path`）与格式（`format`）。
  - 格式为 `pem`、`pkcs12`、`jks` 或 `base64`，没有写明时为 `pem`。
  - 格式为 `pkcs12` 或 `jks` 时，`password_key` 写明存放导出密码的键，`envarkd` 从绑定的环境读取这个键的值作为导出密码。
  - `password_key` 写明的键不在绑定的环境中时，`envark link` 执行失败，终端写明缺少的键。
  - `envarkd` 把证书写入密钥文件所在的位置，并在导出路径创建指向该文件的软链接。
  - 成员上传新版本后，`envarkd` 在 {10} 秒内写入新版本。
  - 证书没有新版本时，`envarkd` 不重复下载证书。
  - `envarkd` 每次下载证书，审计日志都记录一条。
  - 绑定所用的身份没有该证书的「下载私钥」权限时，`envarkd` 只写入证书，`envark link` 与 `envark status` 提示「<导出路径> 只包含证书 <证书名称>：没有「下载私钥」权限，或证书没有私钥」。
- `envarkd` 没有运行时，`envark link` 在后台启动 `envarkd`。
- `envarkd` 启动时，先清除上次异常退出时留下的密钥文件，再恢复全部已绑定的项目。
- 开发者执行 `envark unlink` 时，`envarkd` 删除 `.env` 软链接与密钥文件，`.envark.yaml` 保留。
  - `envarkd` 没有运行时，`envark unlink` 删除 `.env` 软链接与密钥文件，`envarkd` 下次启动时不再托管这个项目。

### Linux、macOS 与 WSL2 {#unix}

在类 Unix 系统上，密钥文件只存放在内存盘中，断电或关机后自动消失。

- `envarkd` 把密钥写入内存盘（例如 `/run/user/$UID`），并在项目目录创建指向该文件的 `.env` 软链接。
- 机器关机或断电时，密钥文件随内存盘一起消失。
- Linux 与 WSL2 上找不到可用的内存盘时，`envarkd` 启动失败。
  - `envark link` 自动启动的 `envarkd` 启动失败时，终端显示「envarkd 启动失败」与失败的原因。
- macOS 上，`envarkd` 创建一个 {32} MiB 的内存盘存放密钥文件，`envarkd` 退出时推出该内存盘。
- `envarkd` 退出时，覆写并删除内存盘中的密钥文件。

### Windows {#windows}

Windows 没有通用的用户内存盘，`envarkd` 把密钥存放在仅当前用户可读的受保护目录中，并在用户离开电脑时自动清除。

- `envarkd` 把密钥写入受保护目录，该目录只允许当前用户访问。
  - 系统支持 EFS 时，受保护目录同时启用 EFS 加密。
- Windows 已开启开发者模式时，`envarkd` 在项目目录创建指向受保护目录的 `.env` 软链接。
- Windows 未开启开发者模式时，`envark link` 执行失败，不在项目目录写入任何 `.env`。
  - 终端提示开发者开启开发者模式，或改用 `envark run` 与 `envark activate`。
- 系统锁屏、用户注销或 `envarkd` 退出时，`envarkd` 覆写并删除受保护目录中的密钥文件。
- 系统解锁时，`envarkd` 重新写入密钥文件。
- 远程桌面断开或关机时，`envarkd` 同样覆写并删除受保护目录中的密钥文件。
- Windows 未开启开发者模式时，`envark link` 也不写入 `.envark.yaml`。

例外：

- 通过 Windows ProjFS 投影 `.env`（实现密钥完全不落盘）的方式只预留，暂不实现。

### 实时同步 {#hot-sync}

服务端的密钥变更通过 `envarkd` 与服务端之间的长连接实时推送到本地。

- 成员在服务端修改密钥时，已绑定项目中的 `.env` 在 {5} 秒内更新。
- 正在运行的应用程序是否重新读取更新后的 `.env`，由应用程序自己决定。
- 服务端推送给 `envarkd` 的变更只包含项目、环境与键名，不包含密钥值。
- `envarkd` 与服务端的连接断开时，`envarkd` 在 {1} 至 {30} 秒内自动重连。
- `envarkd` 每 {15} 分钟完整刷新一次全部已绑定的项目。
- 命令行登录被吊销、权限被收回或环境被删除时，`envarkd` 删除该项目的密钥文件。
- 变更推送连接每 {20} 秒重新验证一次凭据，凭据失效或权限被收回时，服务端断开连接，不再推送相应变更。
- `envarkd` 与服务端重新建立连接后，重新读取全部已绑定的环境。
- 成员收回或改动绑定所用身份的路径策略时，服务端在下一次重新验证凭据时通知 `envarkd` 重新读取全部已绑定的环境，并断开连接。
  - `envarkd` 不再能读取的键从 `.env` 与 Docker Compose 文件密钥的目录中删除。
- 绑定所用的身份不能再下载某张托管证书，或该证书被删除时，`envarkd` 删除该证书的导出路径指向的文件。
- 同步失败时，`envark status` 显示最近一次失败的原因，写明涉及的键、证书或路径。

### Docker Compose 文件密钥 {#compose}

开发者执行 `envark link` 时加上 `--secrets-dir`，`envarkd` 另在项目目录维护一个目录，每个密钥一个文件，供 Docker Compose 的文件密钥（`secrets` 中的 `file`）使用。

- 开发者执行 `envark link --secrets-dir secrets` 时，`.envark.yaml` 记录 `secrets_dir: secrets`。
- `envarkd` 在项目目录创建 `secrets` 软链接，指向与 `.env` 存放在同一处的目录。
- 目录中的每个文件以键名命名。
  - 文本值的文件内容是值本身，末尾不加换行。
  - 文件类型的值的文件内容是上传的文件本身。
- 绑定的文件夹中有同名的键时，目录中的文件与 `.env` 取同一个键。
- 成员在服务端修改密钥时，对应的文件在 {5} 秒内更新。
  - `envarkd` 在原文件上改写，正在运行的容器不重启也能读到新值。
- 密钥被删除或移出绑定的文件夹时，`envarkd` 覆写并删除对应的文件。
- `envark link` 把该目录写入 `.git/info/exclude`。
- `.env`、证书的导出路径都不能放在该目录中。
- 开发者执行 `envark unlink` 时，`envarkd` 删除该目录的软链接与目录中的文件。
- `envark status` 显示该目录与它指向的位置。

例外：

- Windows 锁屏后解锁时，`envarkd` 重新创建这些文件，正在运行的容器重启后才能读到。

## 交互式会话 {#activate}

`envark activate` 的用法类似 Python 的 `venv`：开启一个带密钥的子 Shell，退出会话后自动清理。

- 开发者执行 `envark activate [env]` 时，`envark` 启动一个子 Shell，并把所选环境的密钥注入为环境变量。
- 子 Shell 的命令提示符显示当前项目名与环境名。
- 所选环境包含证书时，`envark` 把证书写入临时文件，并把文件路径写入对应的环境变量。
- 开发者退出子 Shell 时，`envark` 自动删除这些临时证书文件。
- 开发者已经在 `envark activate` 的子 Shell 中时，再次执行 `envark activate` 失败，终端提示先执行 `exit` 退出。
- `envark activate` 启动 `$SHELL` 指定的 Shell，Windows 上启动 PowerShell。

## 单次注入 {#run}

`envark run` 只为单条命令注入环境变量，不需要依赖 `envarkd`。

- 开发者执行 `envark run -- <cmd>` 时，`envark` 把所选环境的密钥作为环境变量注入并启动 `<cmd>`。
- `<cmd>` 运行结束时，`envark` 随之退出，返回与 `<cmd>` 相同的退出码。
- `<cmd>` 被信号结束时，`envark run` 返回 128 加信号编号。
- 找不到 `<cmd>` 时，`envark run` 返回 127。
- 在 CI 中，`envark run` 依次使用 `ENVARK_TOKEN`、AppRole 的 `ENVARK_CLIENT_ID` 与 `ENVARK_CLIENT_SECRET`、GitHub Actions 的 OIDC 令牌认证，都没有时使用钥匙串中的命令行登录。
  - Jenkins 等其他流水线设置 `ENVARK_OIDC_TOKEN`（令牌本身）或 `ENVARK_OIDC_TOKEN_FILE`（存放令牌的文件）时，`envark run` 在 AppRole 之后、GitHub Actions 之前使用这个 OIDC 令牌认证。
  - 设置 `ENVARK_OIDC_TOKEN_FILE` 时，`envark` 每次登录都重新读取这个文件，流水线可以随时替换文件中的令牌。
  - 使用 OIDC 令牌时，信任规则取自 `ENVARK_OIDC_RULE`。
  - 使用 OIDC 令牌时，`envark` 登录的组织与读取密钥的组织相同。
- `envark` 的各个命令都依次按 `--org`、当前目录的 `.envark.yaml`、`ENVARK_ORG` 确定组织。
- 开发者没有用 `--org` 指定组织、当前目录也没有 `.envark.yaml` 时，`envark run` 与 `envark activate` 使用命令行登录账号所属的组织。
  - 账号属于多个组织时，终端列出这些组织，要求开发者用 `--org` 指定。
  - 使用机器身份时，开发者都要指定组织。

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
- 短码是 {8} 位大写字母，分两组显示，例如 `WDJB-MJHT`；开发者输入短码时不区分大小写。
- 同一个短码只能被允许或拒绝一次。
- 同一 IP 地址在 {10} 分钟内发起超过 {30} 次登录时，`envark login` 失败，终端显示「登录请求过于频繁，稍后再试」。
- 同一账号在 {15} 分钟内输错 {10} 次短码时，确认页显示「尝试次数过多，稍后再试」。
- 开发者在同一服务端重新执行 `envark login` 时，`envark` 吊销该设备之前的命令行登录。
- 某台设备的命令行登录连续 {90} 天没有使用时自动失效。
- 命令行登录以开发者本人的权限执行操作，能执行的操作与开发者在 Web 控制台中相同。
- 以下操作只能在 Web 控制台执行，命令行登录执行时失败，终端显示「当前凭据不能执行此操作」：
  - 完成登录、重新验证身份与退出 Web 控制台。
  - 修改密码与邮箱，绑定或解绑两步验证与 Passkey。
  - 允许或拒绝其他设备的命令行登录，查看与吊销命令行登录。
- 需要重新验证身份的操作，命令行登录执行时失败，终端显示「这个操作需要重新验证身份，只能在 Web 控制台执行」。
- 命令行登录、拒绝登录、退出登录与吊销登录都记入审计日志，登录的操作人是在确认页点击「允许」的用户。
  - 这些记录写入用户所属的每个组织的审计日志。
