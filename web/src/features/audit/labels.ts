import type { EventView } from '@/api/gen/types.gen';
import { operationLabels } from '@/features/agents/actionLabels';
import { kindLabels, type TargetKind } from '@/features/instance/backup/labels';
import { tr } from '@/i18n';
import { dateTimeSeconds } from '@/lib/format';

/** Chinese name of each action code the server records. */
const actions: Record<string, string> = {
  'secret.read': tr('读取密钥'),
  'secret.create': tr('新建密钥'),
  'secret.update': tr('修改密钥'),
  'secret.delete': tr('删除密钥'),
  'secret.rollback': tr('回滚密钥'),
  'secret.share': tr('分享密钥'),
  'secret.share_open': tr('打开分享链接'),
  'environment.rollback': tr('回滚环境'),
  'project.create': tr('新建项目'),
  'project.update': tr('修改项目'),
  'project.delete': tr('删除项目'),
  'environment.create': tr('新建环境'),
  'environment.delete': tr('删除环境'),
  'folder.create': tr('新建文件夹'),
  'folder.delete': tr('删除文件夹'),
  'settings.update': tr('修改组织设置'),
  'auth.login': tr('登录'),
  'auth.login_failed': tr('登录失败'),
  'auth.logout': tr('退出登录'),
  'instance.init': tr('初始化实例'),
  'member.create': tr('添加用户'),
  'member.disable': tr('停用用户'),
  'member.enable': tr('启用用户'),
  'member.password_reset': tr('重设用户密码'),
  'identity.bind': tr('绑定登录方式'),
  'identity.unbind': tr('解绑登录方式'),
  'group.create': tr('新建用户组'),
  'group.update': tr('修改用户组'),
  'group.delete': tr('删除用户组'),
  'group.member_add': tr('加入用户组'),
  'group.member_remove': tr('移出用户组'),
  'role.create': tr('新建身份'),
  'role.update': tr('修改身份'),
  'role.delete': tr('删除身份'),
  'role.grant': tr('授予身份'),
  'role.revoke': tr('收回身份'),
  'policy.create': tr('新建路径策略'),
  'policy.delete': tr('收回路径策略'),
  'policy.expire': tr('临时授权到期收回'),
  'policy.used_up': tr('单次有效授权用完收回'),
  'backup.target_create': tr('添加存储目标'),
  'backup.target_update': tr('修改存储目标'),
  'backup.target_delete': tr('移除存储目标'),
  'backup.key_set': tr('设置备份公钥'),
  'backup.key_clear': tr('清除备份公钥'),
  'backup.snapshot': tr('生成快照'),
  'backup.retention_update': tr('修改快照保留份数'),
  'instance.restore': tr('从快照恢复实例'),
  'machine.create': tr('新建机器身份'),
  'machine.update': tr('修改机器身份'),
  'machine.delete': tr('删除机器身份'),
  'machine.secret_regenerate': tr('重新生成 Secret'),
  'machine.login': tr('机器身份认证'),
  'machine.login_failed': tr('机器身份认证失败'),
  'machine.renew': tr('续期访问令牌'),
  'cert.create': tr('上传证书'),
  'cert.version': tr('上传证书新版本'),
  'cert.delete': tr('删除证书'),
  'cert.export': tr('下载证书'),
  'cert.expiry_reminder': tr('发送证书到期提醒'),
  'mail.update': tr('修改邮件发信设置'),
  'instance.unseal': tr('解封服务端'),
  'instance.custody': tr('切换根密钥的保管方式'),
  'instance.root_key_rotate': tr('轮换根密钥'),
  'instance.limits_update': tr('修改全局上限与默认值'),
  'instance.registration_update': tr('修改注册设置'),
  'instance.mcp_update': tr('修改 Agent 接入设置'),
  'instance.login_update': tr('修改登录设置'),
  'user.register': tr('注册账号||action'),
  'instance.admin_grant': tr('添加实例管理员'),
  'instance.admin_revoke': tr('移除实例管理员'),
  'org.create': tr('新建组织'),
  'idp.create': tr('新增身份提供方'),
  'idp.update': tr('修改身份提供方'),
  'idp.delete': tr('移除身份提供方'),
  'passkey.create': tr('添加 Passkey'),
  'passkey.delete': tr('解绑 Passkey'),
  'cli.login': tr('命令行登录'),
  'cli.login_denied': tr('拒绝命令行登录'),
  'cli.logout': tr('命令行退出登录'),
  'cli.revoke': tr('吊销命令行登录'),
  'agent.authorize': tr('授权 Agent'),
  'agent.update': tr('修改 Agent 授权'),
  'agent.deny': tr('拒绝 Agent'),
  'agent.revoke': tr('撤销 Agent'),
  'agent.input': tr('填写密钥'),
  'agent.decline': tr('拒绝 Agent 的操作'),
  'member.email_change': tr('修改邮箱'),
  'member.invite': tr('邀请用户'),
  'member.invite_withdraw': tr('撤回邀请'),
  'member.invite_decline': tr('拒绝邀请'),
  'member.join': tr('接受邀请并加入'),
  'sync.target_create': tr('添加同步目标'),
  'sync.target_update': tr('修改同步目标'),
  'sync.target_delete': tr('删除同步目标'),
  'sync.run': tr('立即同步'),
  'sync.push': tr('推送到同步目标'),
  'kms.key_create': tr('新建 KMS 密钥'),
  'kms.key_delete': tr('删除 KMS 密钥'),
  'kms.sign': tr('签名'),
  'kms.verify': tr('验签'),
  'kms.encrypt': tr('加密'),
  'kms.decrypt': tr('解密'),
  'ca.create': tr('新建 CA'),
  'ca.delete': tr('删除 CA'),
  'ca.revoke': tr('吊销 CA'),
  'ca.template_create': tr('新建签发模板'),
  'ca.template_update': tr('修改签发模板'),
  'ca.template_delete': tr('删除签发模板'),
  'ca.issue': tr('签发证书'),
  'ca.certificate_revoke': tr('吊销已签发证书'),
  'database.create': tr('添加数据库连接'),
  'database.update': tr('修改数据库连接'),
  'database.delete': tr('删除数据库连接'),
  'database.rotation_create': tr('开启自动轮换'),
  'database.rotation_update': tr('修改轮换周期'),
  'database.rotation_delete': tr('关闭自动轮换'),
  'database.rotate': tr('轮换数据库密码'),
  'database.credential_create': tr('申请动态凭据'),
  'database.credential_revoke': tr('提前收回临时账号'),
  'database.credential_drop': tr('删除临时账号'),
  'gateway.token_create': tr('生成内网网关注册命令'),
  'gateway.register': tr('注册内网网关'),
  'gateway.delete': tr('删除内网网关'),
  'github.app_create': tr('添加 GitHub App'),
  'github.app_delete': tr('移除 GitHub App'),
  'github.repository_connect': tr('连接 GitHub 仓库||action'),
  'github.repository_disconnect': tr('断开 GitHub 仓库'),
};

/** The name of an action; unknown codes are shown as sent. */
export function actionLabel(code: string): string {
  return actions[code] ?? code;
}

const resourceTypes: Record<string, string> = {
  secret: tr('密钥||one'),
  environment: tr('环境'),
  project: tr('项目'),
  folder: tr('文件夹||one'),
  user: tr('用户||one'),
  auth: tr('用户||one'),
  org: tr('组织'),
  instance: tr('实例'),
  group: tr('用户组||one'),
  role: tr('身份||one'),
  backup: tr('快照'),
  backup_target: tr('存储目标||one'),
  backup_key: tr('备份公钥'),
  backup_retention: tr('快照保留份数'),
  machine: tr('机器身份||one'),
  certificate: tr('证书||one'),
  idp: tr('身份提供方||one'),
  cli: tr('命令行设备'),
  agent: 'Agent',
  sync_target: tr('同步目标||one'),
  kms_key: tr('KMS 密钥||one'),
  ca: 'CA',
  cert_template: tr('签发模板||one'),
  database: tr('数据库连接||one'),
  gateway: tr('内网网关||one'),
  github_app: 'GitHub App',
  github_repository: tr('GitHub 仓库||one'),
};

export function resourceTypeLabel(type: string): string | undefined {
  return resourceTypes[type];
}

export const actorTypeLabels: Record<EventView['actor_type'], string> = {
  user: tr('用户||one'),
  machine: tr('机器身份||one'),
  system: tr('系统'),
};

export const resultLabels: Record<EventView['result'], string> = {
  success: tr('成功'),
  failure: tr('失败'),
  denied: tr('被拒绝'),
};

const settingNames: Record<string, string> = {
  file_size_limit: tr('单个文件的大小上限'),
  expiry_reminders: tr('证书到期提醒的时间点'),
  expiry_webhooks: tr('接收证书到期提醒的 Webhook'),
};

const certCategories: Record<string, string> = {
  web: tr('Web 服务器'),
  mobile: tr('移动与推送'),
  payment: tr('支付'),
  client: tr('客户端身份'),
};

const certFormats: Record<string, string> = {
  pem: 'PEM',
  der: 'DER',
  pkcs12: 'PKCS#12',
  jks: 'JKS',
  pkcs8: tr('PKCS#8 私钥'),
  base64: tr('Base64 字符串'),
};

const purposes: Record<string, string> = {
  show: tr('显示'),
  copy: tr('复制'),
  download: tr('下载'),
  export: tr('批量读取'),
};

const machineKinds: Record<string, string> = { approle: 'AppRole', oidc: tr('OIDC 联邦认证') };

const machineFields: Record<string, string> = {
  name: tr('名称'),
  ip_allowlist: tr('IP 白名单'),
  expires_at: tr('有效期'),
  max_renewals: tr('最大续期次数'),
};

const machineReasons: Record<string, string> = {
  invalid_credentials: tr('Client ID 或 Secret 不正确'),
  ip_not_allowed: tr('来源不在 IP 白名单内'),
  approle_expired: tr('AppRole 已过期'),
  refresh_token_reused: tr('续期令牌被重复使用，可能已泄露'),
  renewal_limit_reached: tr('已达到最大续期次数'),
  oidc_claims_mismatch: tr('令牌的仓库、分支或环境不符合信任规则'),
};

const list = (value: unknown, names: Record<string, string> = {}) =>
  Array.isArray(value) ? value.map((v) => names[String(v)] ?? String(v)).join(tr('、')) : plain(value);

const subjectTypes: Record<string, string> = {
  user: tr('用户||one'),
  group: tr('用户组||one'),
  machine: tr('机器身份||one'),
};

const actionNames: Record<string, string> = {
  list: tr('列出键名'),
  read: tr('读取值'),
  write: tr('写入'),
  delete: tr('删除'),
  rollback: tr('回滚'),
};

export interface DetailRow {
  label: string;
  value: string;
  /** Machine-read values (versions, key names) use the monospace font. */
  mono?: boolean;
}

function plain(value: unknown): string {
  if (value === null || value === undefined || value === '') return '—';
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

const snapshotOrigins: Record<string, string> = { schedule: tr('定时快照'), manual: tr('立即备份') };

const dateTime = (value: unknown) =>
  typeof value === 'string' && !Number.isNaN(Date.parse(value)) ? dateTimeSeconds(value) : plain(value);

/** Per-target counts such as { local: 2 }: local 2 份. */
const counts = (value: unknown) =>
  value && typeof value === 'object' && !Array.isArray(value)
    ? Object.entries(value as Record<string, unknown>)
        .map(([name, n]) => tr('{name} {n} 份', { name, n: plain(n) }))
        .join(tr('、'))
    : plain(value);

/**
 * The detail object of an event as labelled rows. Unknown fields keep their
 * names. The action tells apart fields two kinds of event share, such as kind.
 */
export function detailRows(detail: unknown, action = ''): DetailRow[] {
  if (!detail || typeof detail !== 'object' || Array.isArray(detail)) return [];
  const backup = action.startsWith('backup.');
  return Object.entries(detail as Record<string, unknown>).map(([key, value]): DetailRow => {
    if (backup && key === 'kind')
      return { label: tr('存储类型'), value: kindLabels[String(value) as TargetKind] ?? plain(value) };
    switch (key) {
      case 'origin':
        return { label: tr('触发方式'), value: snapshotOrigins[String(value)] ?? plain(value) };
      case 'pushed':
        return { label: tr('推送成功'), value: list(value) || '—' };
      case 'failed':
        return { label: tr('推送失败'), value: list(value) || '—' };
      case 'pruned':
        return { label: tr('清理旧快照'), value: counts(value) };
      case 'prune_failed':
        return { label: tr('旧快照未清理'), value: list(value) };
      case 'location':
        return { label: tr('位置'), value: plain(value), mono: true };
      case 'secret_changed':
        return { label: tr('更换密钥'), value: value ? tr('是') : tr('否') };
      case 'snapshot_created_at':
        return { label: tr('快照时间'), value: dateTime(value), mono: true };
      case 'source_version':
        return { label: tr('快照来源版本'), value: plain(value), mono: true };
      case 'schema_from':
        return { label: tr('快照的数据结构版本'), value: plain(value), mono: true };
      case 'schema_to':
        return { label: tr('恢复后的数据结构版本'), value: plain(value), mono: true };
      case 'rows':
        return { label: tr('恢复的行数'), value: tr('{plain} 行', { plain: plain(value) }) };
      case 'purpose':
        return { label: tr('用途'), value: purposes[String(value)] ?? plain(value) };
      case 'version':
        return {
          label: tr('版本'),
          value: typeof value === 'number' ? `v${value}` : plain(value),
          mono: true,
        };
      case 'renamed_from':
        return { label: tr('原键名'), value: plain(value), mono: true };
      case 'deleted_keys':
        return { label: tr('删除的键'), value: tr('{plain} 个', { plain: plain(value) }) };
      case 'changed':
        return { label: tr('改动'), value: tr('{plain} 项', { plain: plain(value) }) };
      case 'at':
        return {
          label: tr('回滚到'),
          value:
            typeof value === 'string' && !Number.isNaN(Date.parse(value))
              ? dateTimeSeconds(value)
              : plain(value),
          mono: true,
        };
      case 'settings':
        return {
          label: tr('设置项'),
          value: Array.isArray(value)
            ? value.map((v) => settingNames[String(v)] ?? String(v)).join(tr('、'))
            : plain(value),
        };
      case 'user':
        return { label: tr('用户||one'), value: plain(value), mono: true };
      case 'subject':
        return { label: tr('授权对象'), value: plain(value), mono: true };
      case 'subject_type':
        return { label: tr('授权对象类型'), value: subjectTypes[String(value)] ?? plain(value) };
      case 'scope':
        return { label: tr('授权范围'), value: plain(value), mono: true };
      case 'actions':
        return {
          label: tr('动作权限'),
          value: Array.isArray(value)
            ? value.map((a) => actionNames[String(a)] ?? String(a)).join(tr('、'))
            : plain(value),
        };
      case 'previous_name':
        return { label: tr('原名称'), value: plain(value) };
      case 'kind':
      case 'method':
        return { label: tr('认证方式'), value: machineKinds[String(value)] ?? plain(value) };
      case 'fields':
        return { label: tr('改动'), value: list(value, machineFields) };
      case 'ip_allowlist':
        return { label: tr('IP 白名单'), value: list(value), mono: true };
      case 'category':
        return { label: tr('证书类别'), value: certCategories[String(value)] ?? plain(value) };
      case 'format':
        return { label: tr('格式'), value: certFormats[String(value)] ?? plain(value) };
      case 'private_key':
        return { label: tr('私钥'), value: value ? tr('包含') : tr('不包含') };
      case 'versions':
        return { label: tr('版本数'), value: plain(value) };
      case 'days':
        return { label: tr('提醒时间点'), value: tr('距到期 {plain} 天', { plain: plain(value) }) };
      case 'expires_at':
        return {
          label: tr('到期时间'),
          value:
            typeof value === 'string' && !Number.isNaN(Date.parse(value))
              ? dateTimeSeconds(value)
              : plain(value),
          mono: true,
        };
      case 'max_renewals':
        return { label: tr('最大续期次数'), value: tr('{plain} 次', { plain: plain(value) }) };
      case 'renewals':
        return { label: tr('已续期'), value: tr('{plain} 次', { plain: plain(value) }) };
      case 'renewal':
        return { label: tr('发生于'), value: value ? tr('续期') : tr('登录') };
      case 'policies':
        return { label: tr('一并删除的路径策略'), value: tr('{plain} 条', { plain: plain(value) }) };
      case 'reason':
        return { label: tr('原因'), value: machineReasons[String(value)] ?? plain(value) };
      case 'issuer':
        return { label: 'Issuer', value: plain(value), mono: true };
      case 'audience':
        return { label: tr('受众'), value: plain(value), mono: true };
      case 'repository':
        return { label: tr('仓库'), value: plain(value), mono: true };
      case 'branches':
        return { label: tr('分支'), value: list(value), mono: true };
      case 'ref':
        return { label: tr('引用'), value: plain(value), mono: true };
      case 'environment':
        return { label: tr('环境'), value: plain(value), mono: true };
      case 'agent':
        return { label: tr('通过 Agent'), value: plain(value) };
      case 'client_id':
        return { label: tr('客户端标识'), value: plain(value), mono: true };
      case 'write':
        return { label: tr('可写入'), value: value ? tr('是') : tr('否') };
      case 'manage':
        return { label: tr('可管理组织'), value: value ? tr('是') : tr('否') };
      case 'operation':
        return {
          label: tr('操作'),
          value: operationLabels[value as keyof typeof operationLabels] ?? plain(value),
        };
      case 'projects':
        return { label: tr('项目'), value: list(value), mono: true };
      case 'all_projects':
        return { label: tr('项目'), value: tr('全部项目') };
      case 'keys':
        return { label: tr('密钥||one'), value: list(value), mono: true };
      case 'enabled':
        return { label: tr('启用'), value: value ? tr('是') : tr('否') };
      case 'user_code':
        return { label: tr('短码'), value: plain(value), mono: true };
      case 'host':
        return { label: tr('SMTP 服务器'), value: plain(value), mono: true };
      case 'cleared':
        return { label: tr('停用'), value: value ? tr('是') : tr('否') };
      case 'retention':
        return { label: tr('保留份数'), value: tr('{plain} 份', { plain: plain(value) }) };
      case 'previous_retention':
        return { label: tr('原保留份数'), value: tr('{plain} 份', { plain: plain(value) }) };
      case 'idp':
        return { label: tr('身份提供方||one'), value: plain(value) };
      case 'password':
        return { label: tr('密码'), value: value ? tr('是') : tr('否') };
      case 'sso':
        return { label: tr('单点登录'), value: value ? tr('是') : tr('否') };
      case 'passkey':
        return { label: 'Passkey', value: value ? tr('是') : tr('否') };
      case 'email_link':
        return { label: tr('邮件链接'), value: value ? tr('是') : tr('否') };
      case 'allowed_domains':
        return {
          label: tr('自动创建账号的邮箱域名'),
          value: Array.isArray(value) && value.length ? value.join(tr('、')) : tr('无'),
        };
      case 'invited_email':
        return { label: tr('受邀邮箱'), value: plain(value), mono: true };
      case 'email':
        return { label: tr('邮箱'), value: plain(value), mono: true };
      case 'open':
        return { label: tr('开放注册'), value: value ? tr('是') : tr('否') };
      case 'from_email':
        return { label: tr('原邮箱'), value: plain(value), mono: true };
      case 'to_email':
        return { label: tr('新邮箱'), value: plain(value), mono: true };
      case 'reauth':
        return { label: tr('发生于'), value: value ? tr('重新验证身份') : tr('登录') };
      case 'locked':
        return { label: tr('失败次数达到上限'), value: value ? tr('是，当前登录已退出') : tr('否') };
      default:
        return { label: key, value: plain(value), mono: true };
    }
  });
}
