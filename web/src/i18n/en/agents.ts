/** English for texts about agents over MCP, in features/agents, instance/mcp and profile/Agents. */
export const agents = {
  无法填写: 'Nothing to enter here',
  '需要时让 Agent 重新请求': 'Have the agent ask again if the values are still needed',
  填写密钥: 'Enter secrets',
  正在读取填写请求: 'Loading the request',
  '回到 {agent} 继续，它只知道值已填好，此页面可以关闭':
    'Go back to {agent} to continue. It only learns that the values are in place; this page can be closed',
  '{environment} 是受保护的环境，审批通过后才会生效':
    '{environment} is a protected environment. The change takes effect once it is approved',
  '查看审批 #{number}': 'View approval request #{number}',
  '没有保存任何内容，{agent} 会得知': 'Nothing was saved, and {agent} will be told',
  '{agent} 需要以下密钥的值。值直接存入 EnvArk，不会交给它':
    '{agent} needs values for these secrets. They go straight into EnvArk and are never given to the agent',
  保存到: 'Save to',
  '{agent} 的说明': 'Note from {agent}',
  请填写值: 'Enter a value',
  '此环境受保护，提交后需要审批才会生效':
    'This environment is protected: the change takes effect once it is approved',
  拒绝填写: 'Decline',
  替换现有值: 'Replaces current value',
  '新建||new': 'New',
  多行输入: 'Multiple lines',
  '无法连接此 Agent': 'This agent cannot be connected',
  '回到 Agent 重新发起连接': 'Go back to the agent and connect again',
  '连接 Agent': 'Connect an agent',
  正在读取授权请求: 'Loading the authorization request',
  '正在返回 {name}，没有自动返回时点击下方按钮':
    'Returning to {name}. If nothing happens, use the button below',
  '返回 {name}': 'Return to {name}',
  '允许 {name} 访问 EnvArk？': 'Allow {name} to access EnvArk?',
  '它将以 {username} 的身份操作，看不到任何密钥的值':
    'It will act as {username} and never sees the value of a secret',
  已验证: 'Verified',
  '未验证，名称由对方自己填写': 'Not verified; the name is only what it calls itself',
  授权后返回: 'Returns to',
  '授权会交给这台电脑上的程序。只有刚刚由你自己发起了连接，才应允许':
    'Access goes to a program on this computer. Allow it only if you started this connection yourself just now',
  '只有刚刚由你自己在 {host} 发起了连接，才应允许':
    'Allow it only if you started this connection yourself at {host} just now',
  '当前账号不属于任何组织，没有可授权的项目':
    'The current account belongs to no organization, so there are no projects to choose',
  指定项目: 'Selected projects',
  '你在此组织能访问的所有项目和环境，包括以后新建的；你的权限变化时随之变化':
    'Every project and environment you can access in this organization, including ones created later. It follows your own permissions as they change',
  至少选择一个项目: 'Select at least one project',
  权限: 'Permissions',
  '查看项目、环境、键名和改动记录': 'View projects, environments, key names and change history',
  允许写入: 'Allow changes',
  '新建环境、文件夹和密钥，修改密钥；密钥的值由你在网页里填写，或由服务端随机生成':
    'Create environments, folders and secrets, and change secrets. You enter the values on a web page, or the server generates random ones',
  '授权 {days} 天后到期，可随时在个人设置里撤销':
    'Access ends after {days} days. You can revoke it at any time in personal settings',
  可访问的项目: 'Projects it can access',
  '已选 {count} 个': '{count} selected',
  此组织没有可授权的项目: 'This organization has no projects to choose',
  '{name} 的环境': 'Environments of {name}',
  包含以后新建的环境: 'Includes environments created later',
  '{project}（{environments}）': '{project} ({environments})',
  '已撤销 Agent 授权': 'Agent access revoked',
  '已授权的 Agent': 'Authorized agents',
  '通过 MCP 以你的身份操作，看不到密钥的值': 'They act as you over MCP and never see the value of a secret',
  项目均已删除: 'all projects deleted',
  撤销: 'Revoke',
  '撤销 {name} 的授权？': 'Revoke access for {name}?',
  '撤销后它立即无法访问 EnvArk，未完成的填写请求一并失效；再次使用需重新授权':
    'It loses access to EnvArk at once, and its open requests for values end. To use it again, authorize it again',
  'Agent 接入': 'Agents',
  '开放 Agent 接入': 'Let agents connect',
  '已开放 Agent 接入': 'Agents can now connect',
  '已关闭 Agent 接入': 'Agents can no longer connect',
  '每个用户自己授权 Agent，并选择它能操作的项目；关闭后所有 Agent 立即无法访问':
    'Each user authorizes their own agents and picks the projects they can work in. Turning this off cuts off every agent at once',
  权限范围: 'What agents can do',
  '新建环境、文件夹和密钥，需用户允许写入':
    'Create environments, folders and secrets, if the user allows changes',
  请用户在网页里填写密钥的值: 'Ask the user to enter values on a web page',
  '可以：': 'Can: ',
  读取密钥的值: 'Read the value of a secret',
  删除或回滚: 'Delete or roll back',
  '审批、管理成员和修改设置': 'Approve, manage members or change settings',
  '不可以：': 'Cannot: ',
  连接方式: 'How to connect',
  '以及其他支持远程 MCP 的 Agent': 'and other agents that support remote MCP',
  '在 Agent 的连接器或 MCP 设置里添加此地址':
    'Add this address in the connector or MCP settings of the agent',
  '在 Claude Code 里添加': 'Add it to Claude Code',
  'Claude 网页版和 ChatGPT 从厂商的服务器连接，此地址需要能从公网访问':
    'Claude on the web and ChatGPT connect from their vendors’ servers, so this address must be reachable from the internet',
} as const;
