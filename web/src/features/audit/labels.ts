import type { EventView } from '@/api/gen/types.gen';
import { kindLabels, type TargetKind } from '@/features/instance/backup/labels';
import { dateTimeSeconds } from '@/lib/format';

/** Chinese name of each action code the server records. */
const actions: Record<string, string> = {
  'secret.read': '读取密钥',
  'secret.create': '新建密钥',
  'secret.update': '修改密钥',
  'secret.delete': '删除密钥',
  'secret.rollback': '回滚密钥',
  'secret.share': '分享密钥',
  'secret.share_open': '打开分享链接',
  'environment.rollback': '回滚环境',
  'project.create': '新建项目',
  'project.update': '修改项目',
  'project.delete': '删除项目',
  'environment.create': '新建环境',
  'environment.delete': '删除环境',
  'folder.create': '新建文件夹',
  'folder.delete': '删除文件夹',
  'settings.update': '修改组织设置',
  'auth.login': '登录',
  'auth.login_failed': '登录失败',
  'auth.logout': '退出登录',
  'instance.init': '初始化实例',
  'member.create': '添加用户',
  'member.disable': '停用用户',
  'member.enable': '启用用户',
  'member.login_method_change': '更换登录方式',
  'group.create': '新建用户组',
  'group.update': '修改用户组',
  'group.delete': '删除用户组',
  'group.member_add': '加入用户组',
  'group.member_remove': '移出用户组',
  'role.create': '新建身份',
  'role.update': '修改身份',
  'role.delete': '删除身份',
  'role.grant': '授予身份',
  'role.revoke': '收回身份',
  'policy.create': '新建路径策略',
  'policy.delete': '收回路径策略',
  'policy.expire': '临时授权到期收回',
  'policy.used_up': '单次有效授权用完收回',
  'backup.target_create': '添加存储目标',
  'backup.target_update': '修改存储目标',
  'backup.target_delete': '移除存储目标',
  'backup.key_set': '设置备份公钥',
  'backup.key_clear': '清除备份公钥',
  'backup.snapshot': '生成快照',
  'backup.retention_update': '修改快照保留份数',
  'instance.restore': '从快照恢复实例',
  'machine.create': '新建机器身份',
  'machine.update': '修改机器身份',
  'machine.delete': '删除机器身份',
  'machine.secret_regenerate': '重新生成 Secret',
  'machine.login': '机器身份认证',
  'machine.login_failed': '机器身份认证失败',
  'machine.renew': '续期访问令牌',
  'cert.create': '上传证书',
  'cert.version': '上传证书新版本',
  'cert.delete': '删除证书',
  'cert.export': '下载证书',
  'cert.expiry_reminder': '发送证书到期提醒',
  'mail.update': '修改邮件发信设置',
  'instance.unseal': '解封服务端',
  'instance.custody': '切换根密钥的保管方式',
  'instance.root_key_rotate': '轮换根密钥',
  'instance.limits_update': '修改全局上限与默认值',
  'instance.admin_grant': '添加实例管理员',
  'instance.admin_revoke': '移除实例管理员',
  'idp.create': '新增身份提供方',
  'idp.update': '修改身份提供方',
  'idp.delete': '移除身份提供方',
  'passkey.create': '添加 Passkey',
  'passkey.delete': '解绑 Passkey',
  'cli.login': '命令行登录',
  'cli.login_denied': '拒绝命令行登录',
  'cli.logout': '命令行退出登录',
  'cli.revoke': '吊销命令行登录',
  'member.email_change': '修改邮箱',
  'sync.target_create': '添加同步目标',
  'sync.target_update': '修改同步目标',
  'sync.target_delete': '删除同步目标',
  'sync.run': '立即同步',
  'sync.push': '推送到同步目标',
  'kms.key_create': '新建 KMS 密钥',
  'kms.key_delete': '删除 KMS 密钥',
  'kms.sign': '签名',
  'kms.verify': '验签',
  'kms.encrypt': '加密',
  'kms.decrypt': '解密',
  'ca.create': '新建 CA',
  'ca.delete': '删除 CA',
  'ca.revoke': '吊销 CA',
  'ca.template_create': '新建签发模板',
  'ca.template_update': '修改签发模板',
  'ca.template_delete': '删除签发模板',
  'ca.issue': '签发证书',
  'ca.certificate_revoke': '吊销已签发证书',
  'database.create': '添加数据库连接',
  'database.update': '修改数据库连接',
  'database.delete': '删除数据库连接',
  'database.rotation_create': '开启自动轮换',
  'database.rotation_update': '修改轮换周期',
  'database.rotation_delete': '关闭自动轮换',
  'database.rotate': '轮换数据库密码',
  'database.credential_create': '申请动态凭据',
  'database.credential_revoke': '提前收回临时账号',
  'database.credential_drop': '删除临时账号',
  'gateway.token_create': '生成内网网关注册命令',
  'gateway.register': '注册内网网关',
  'gateway.delete': '删除内网网关',
};

/** The name of an action; unknown codes are shown as sent. */
export function actionLabel(code: string): string {
  return actions[code] ?? code;
}

const resourceTypes: Record<string, string> = {
  secret: '密钥',
  environment: '环境',
  project: '项目',
  folder: '文件夹',
  user: '用户',
  auth: '用户',
  org: '组织',
  instance: '实例',
  group: '用户组',
  role: '身份',
  backup: '快照',
  backup_target: '存储目标',
  backup_key: '备份公钥',
  backup_retention: '快照保留份数',
  machine: '机器身份',
  certificate: '证书',
  idp: '身份提供方',
  cli: '命令行设备',
  sync_target: '同步目标',
  kms_key: 'KMS 密钥',
  ca: 'CA',
  cert_template: '签发模板',
  database: '数据库连接',
  gateway: '内网网关',
};

export function resourceTypeLabel(type: string): string | undefined {
  return resourceTypes[type];
}

export const actorTypeLabels: Record<EventView['actor_type'], string> = {
  user: '用户',
  machine: '机器身份',
  system: '系统',
};

export const resultLabels: Record<EventView['result'], string> = {
  success: '成功',
  failure: '失败',
  denied: '被拒绝',
};

const settingNames: Record<string, string> = {
  file_size_limit: '单个文件的大小上限',
  expiry_reminders: '证书到期提醒的时间点',
  expiry_webhooks: '接收证书到期提醒的 Webhook',
};

const certCategories: Record<string, string> = {
  web: 'Web 服务器',
  mobile: '移动与推送',
  payment: '支付',
  client: '客户端身份',
};

const certFormats: Record<string, string> = {
  pem: 'PEM',
  der: 'DER',
  pkcs12: 'PKCS#12',
  jks: 'JKS',
  pkcs8: 'PKCS#8 私钥',
  base64: 'Base64 字符串',
};

const purposes: Record<string, string> = { show: '显示', copy: '复制', download: '下载', export: '批量读取' };

const machineKinds: Record<string, string> = { approle: 'AppRole', oidc: 'OIDC 联邦认证' };

const loginMethods: Record<string, string> = { local: '本地账号', sso: '单点登录', none: '无' };

const machineFields: Record<string, string> = {
  name: '名称',
  ip_allowlist: 'IP 白名单',
  expires_at: '有效期',
  max_renewals: '最大续期次数',
};

const machineReasons: Record<string, string> = {
  invalid_credentials: 'Client ID 或 Secret 不正确',
  ip_not_allowed: '来源不在 IP 白名单内',
  approle_expired: 'AppRole 已过期',
  renewal_limit_reached: '已达到最大续期次数',
  oidc_claims_mismatch: '令牌的仓库、分支或环境不符合信任规则',
};

const list = (value: unknown, names: Record<string, string> = {}) =>
  Array.isArray(value) ? value.map((v) => names[String(v)] ?? String(v)).join('、') : plain(value);

const subjectTypes: Record<string, string> = { user: '用户', group: '用户组', machine: '机器身份' };

const actionNames: Record<string, string> = {
  list: '列出键名',
  read: '读取值',
  write: '写入',
  delete: '删除',
  rollback: '回滚',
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

const snapshotOrigins: Record<string, string> = { schedule: '定时快照', manual: '立即备份' };

const dateTime = (value: unknown) =>
  typeof value === 'string' && !Number.isNaN(Date.parse(value)) ? dateTimeSeconds(value) : plain(value);

/** Per-target counts such as { local: 2 }: local 2 份. */
const counts = (value: unknown) =>
  value && typeof value === 'object' && !Array.isArray(value)
    ? Object.entries(value as Record<string, unknown>)
        .map(([name, n]) => `${name} ${plain(n)} 份`)
        .join('、')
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
      return { label: '存储类型', value: kindLabels[String(value) as TargetKind] ?? plain(value) };
    switch (key) {
      case 'origin':
        return { label: '触发方式', value: snapshotOrigins[String(value)] ?? plain(value) };
      case 'pushed':
        return { label: '推送成功', value: list(value) || '—' };
      case 'failed':
        return { label: '推送失败', value: list(value) || '—' };
      case 'pruned':
        return { label: '清理旧快照', value: counts(value) };
      case 'prune_failed':
        return { label: '旧快照未清理', value: list(value) };
      case 'location':
        return { label: '位置', value: plain(value), mono: true };
      case 'secret_changed':
        return { label: '更换密钥', value: value ? '是' : '否' };
      case 'snapshot_created_at':
        return { label: '快照时间', value: dateTime(value), mono: true };
      case 'source_version':
        return { label: '快照来源版本', value: plain(value), mono: true };
      case 'schema_from':
        return { label: '快照的数据结构版本', value: plain(value), mono: true };
      case 'schema_to':
        return { label: '恢复后的数据结构版本', value: plain(value), mono: true };
      case 'rows':
        return { label: '恢复的行数', value: `${plain(value)} 行` };
      case 'purpose':
        return { label: '用途', value: purposes[String(value)] ?? plain(value) };
      case 'version':
        return { label: '版本', value: typeof value === 'number' ? `v${value}` : plain(value), mono: true };
      case 'renamed_from':
        return { label: '原键名', value: plain(value), mono: true };
      case 'deleted_keys':
        return { label: '删除的键', value: `${plain(value)} 个` };
      case 'changed':
        return { label: '改动', value: `${plain(value)} 项` };
      case 'at':
        return {
          label: '回滚到',
          value:
            typeof value === 'string' && !Number.isNaN(Date.parse(value))
              ? dateTimeSeconds(value)
              : plain(value),
          mono: true,
        };
      case 'settings':
        return {
          label: '设置项',
          value: Array.isArray(value)
            ? value.map((v) => settingNames[String(v)] ?? String(v)).join('、')
            : plain(value),
        };
      case 'user':
        return { label: '用户', value: plain(value), mono: true };
      case 'subject':
        return { label: '授权对象', value: plain(value), mono: true };
      case 'subject_type':
        return { label: '授权对象类型', value: subjectTypes[String(value)] ?? plain(value) };
      case 'scope':
        return { label: '授权范围', value: plain(value), mono: true };
      case 'actions':
        return {
          label: '动作权限',
          value: Array.isArray(value)
            ? value.map((a) => actionNames[String(a)] ?? String(a)).join('、')
            : plain(value),
        };
      case 'previous_name':
        return { label: '原名称', value: plain(value) };
      case 'kind':
      case 'method':
        return { label: '认证方式', value: machineKinds[String(value)] ?? plain(value) };
      case 'fields':
        return { label: '改动', value: list(value, machineFields) };
      case 'ip_allowlist':
        return { label: 'IP 白名单', value: list(value), mono: true };
      case 'category':
        return { label: '证书类别', value: certCategories[String(value)] ?? plain(value) };
      case 'format':
        return { label: '格式', value: certFormats[String(value)] ?? plain(value) };
      case 'private_key':
        return { label: '私钥', value: value ? '包含' : '不包含' };
      case 'versions':
        return { label: '版本数', value: plain(value) };
      case 'days':
        return { label: '提醒时间点', value: `距到期 ${plain(value)} 天` };
      case 'expires_at':
        return {
          label: '到期时间',
          value:
            typeof value === 'string' && !Number.isNaN(Date.parse(value))
              ? dateTimeSeconds(value)
              : plain(value),
          mono: true,
        };
      case 'max_renewals':
        return { label: '最大续期次数', value: `${plain(value)} 次` };
      case 'renewals':
        return { label: '已续期', value: `${plain(value)} 次` };
      case 'renewal':
        return { label: '发生于', value: value ? '续期' : '登录' };
      case 'policies':
        return { label: '一并删除的路径策略', value: `${plain(value)} 条` };
      case 'reason':
        return { label: '原因', value: machineReasons[String(value)] ?? plain(value) };
      case 'issuer':
        return { label: 'Issuer', value: plain(value), mono: true };
      case 'audience':
        return { label: '受众', value: plain(value), mono: true };
      case 'repository':
        return { label: '仓库', value: plain(value), mono: true };
      case 'branches':
        return { label: '分支', value: list(value), mono: true };
      case 'ref':
        return { label: '引用', value: plain(value), mono: true };
      case 'environment':
        return { label: '环境', value: plain(value), mono: true };
      case 'user_code':
        return { label: '短码', value: plain(value), mono: true };
      case 'host':
        return { label: 'SMTP 服务器', value: plain(value), mono: true };
      case 'cleared':
        return { label: '停用', value: value ? '是' : '否' };
      case 'retention':
        return { label: '保留份数', value: `${plain(value)} 份` };
      case 'previous_retention':
        return { label: '原保留份数', value: `${plain(value)} 份` };
      case 'login_method':
        return { label: '登录方式', value: loginMethods[String(value)] ?? plain(value) };
      case 'from_method':
        return { label: '原登录方式', value: loginMethods[String(value)] ?? plain(value) };
      case 'to_method':
        return { label: '新登录方式', value: loginMethods[String(value)] ?? plain(value) };
      case 'idp':
        return { label: '身份提供方', value: plain(value) };
      case 'from_idp':
        return { label: '原身份提供方', value: plain(value) };
      case 'to_idp':
        return { label: '新身份提供方', value: plain(value) };
      case 'from_email':
        return { label: '原邮箱', value: plain(value), mono: true };
      case 'to_email':
        return { label: '新邮箱', value: plain(value), mono: true };
      case 'reauth':
        return { label: '发生于', value: value ? '重新验证身份' : '登录' };
      case 'locked':
        return { label: '失败次数达到上限', value: value ? '是，当前登录已退出' : '否' };
      default:
        return { label: key, value: plain(value), mono: true };
    }
  });
}
