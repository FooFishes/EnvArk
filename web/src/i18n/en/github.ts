/** English for texts used only in features/github and where sync targets use it. */
export const github = {
  'GitHub 授权': 'GitHub access',
  '创建一个属于此实例的 GitHub App 后，同步到 GitHub Actions 时可以选仓库授权，不用填写访问令牌':
    'With a GitHub App of this instance, members connect repositories to sync to GitHub Actions instead of entering an access token',
  'App 归属': 'App owner',
  个人账号: 'Personal account',
  'GitHub 组织': 'GitHub organization',
  'GitHub 组织名': 'GitHub organization name',
  需要是该组织的所有者: 'You must be an owner of it',
  安装范围: 'Who can install it',
  仅归属账号: 'Only the owner',
  '任何 GitHub 账号': 'Any GitHub account',
  '可以同步到其他账号或组织的仓库；别人安装此 App 也无法读取 EnvArk 中的内容':
    'Repositories of other accounts and organizations can be synced too. Installing the app lets nobody read anything in EnvArk',
  只能同步到归属账号自己的仓库: 'Only repositories of the owner can be synced',
  '前往 GitHub 创建': 'Create on GitHub',
  'App 只申请写入仓库与部署环境 Secrets 的权限，私钥自动传回并加密保存':
    'The app asks only to write the secrets of repositories and deployment environments. Its private key is sent back automatically and stored encrypted',
  归属账号: 'Owner',
  使用中: 'In use',
  '{count} 个同步目标': '{count} {count, plural, one {sync target} other {sync targets}}',
  '移除 GitHub App': 'Remove GitHub App',
  '已移除 GitHub App': 'GitHub App removed',
  '移除 GitHub App {name}？': 'Remove GitHub App {name}?',
  '先删除使用它的同步目标，或把它们改为访问令牌':
    'First delete the sync targets that use it, or switch them to an access token',
  'EnvArk 删除保存的私钥，并断开所有组织已连接的仓库。App 仍留在 GitHub 上，需要由归属账号在 GitHub 删除。':
    'EnvArk deletes the stored private key and disconnects the repositories of every organization. The app stays on GitHub until its owner deletes it there.',
  '返回 EnvArk': 'Back to EnvArk',
  '已创建 GitHub App': 'GitHub App created',
  'GitHub 没有完成创建': 'GitHub did not finish creating the app',
  '创建 GitHub App': 'Create GitHub App',
  '正在保存 GitHub App': 'Saving the GitHub App',
  等待批准: 'Waiting for approval',
  'GitHub 组织的所有者批准安装后，再回来连接仓库':
    'Once an owner of the GitHub organization approves the installation, come back to connect repositories',
  '已安装 GitHub App': 'GitHub App installed',
  '在「同步与轮换」的「GitHub 仓库」中连接仓库':
    'Connect repositories under “GitHub repositories” in “Sync & rotation”',
  '连接 GitHub 仓库': 'Connect GitHub repositories',
  正在读取仓库: 'Loading repositories',
  '已在 GitHub 拒绝授权': 'Authorization was refused on GitHub',
  'GitHub 没有完成授权': 'GitHub did not finish the authorization',
  '已连接 {count} 个仓库': '{count} {count, plural, one {repository} other {repositories}} connected',
  '在 GitHub 上安装': 'Install on GitHub',
  '在 GitHub 上添加仓库': 'Add repositories on GitHub',
  '{org} 中能管理同步目标的用户，都可以把密钥同步到所选仓库':
    'Everyone in {org} who may manage sync targets can sync secrets to the chosen repositories',
  '还没有可连接的仓库。先在 GitHub 上安装此 App 并选择仓库，你需要是这些仓库的管理员。':
    'No repositories to connect yet. First install the app on GitHub and choose repositories; you must be an admin of them.',
  筛选仓库: 'Filter repositories',
  没有匹配的仓库: 'No matching repositories',
  已连接: 'Connected',
  '只列出已安装此 App、并且你是管理员的仓库':
    'Lists only repositories that have the app installed and that you administer',
  连接: 'Connect',
  'GitHub 仓库': 'GitHub repositories',
  连接仓库: 'Connect repositories',
  已断开仓库: 'Repository disconnected',
  '还没有连接仓库。连接后，同步到这些仓库不需要访问令牌。':
    'No repositories connected yet. Syncing to a connected repository needs no access token.',
  '由 {name} 连接': 'Connected by {name}',
  '断开 {name}': 'Disconnect {name}',
  断开: 'Disconnect',
  认证方式: 'Authentication',
  选择仓库: 'Choose a repository',
  '管理员需先在实例设置中创建 GitHub App，才能使用 GitHub 授权':
    'GitHub access needs a GitHub App, which an instance administrator creates in instance settings',
  '没有需要的仓库？': 'Repository missing?',
  'EnvArk 每次推送时换取一小时有效的令牌，不保存访问令牌':
    'EnvArk gets a token valid for one hour for each push and stores no access token',
  '从访问令牌改为 GitHub 授权后，已保存的访问令牌会删除':
    'Switching to GitHub access deletes the stored access token',
  '添加 GitHub App': 'Add GitHub App',
  '连接 GitHub 仓库||action': 'Connect GitHub repository',
  '断开 GitHub 仓库': 'Disconnect GitHub repository',
  'GitHub 仓库||short': 'GitHub repos',
  '创建||when': 'Created',
  'GitHub 仓库||one': 'GitHub repository',
  'GitHub 组织名仅限字母、数字与连字符（-）': 'Letters, digits and hyphens (-) only',
  '此实例已有 GitHub App': 'This instance already has a GitHub App',
  '此实例还没有 GitHub App': 'This instance has no GitHub App yet',
  '还有同步目标使用此 GitHub App': 'Sync targets still use this GitHub App',
  '请求已过期，或不是由当前用户发起的': 'The request expired or was started by another user',
  还有同步目标使用此仓库: 'Sync targets still use this repository',
  '此仓库未连接，先连接仓库': 'This repository is not connected; connect it first',
} as const;
