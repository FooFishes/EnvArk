import type { EventView } from '@/api/gen/types.gen';
import { dateTimeSeconds } from '@/lib/format';

/** Chinese name of each action code the server records. */
const actions: Record<string, string> = {
  'secret.read': '读取密钥',
  'secret.create': '新建密钥',
  'secret.update': '修改密钥',
  'secret.delete': '删除密钥',
  'secret.rollback': '回滚密钥',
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
  'backup.target_create': '添加存储目标',
  'backup.target_update': '修改存储目标',
  'backup.target_delete': '移除存储目标',
  'backup.key_set': '设置备份公钥',
  'backup.key_clear': '清除备份公钥',
  'backup.snapshot': '生成快照',
  'instance.restore': '从快照恢复实例',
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
};

const purposes: Record<string, string> = { show: '显示', copy: '复制', download: '下载' };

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

/** The detail object of an event as labelled rows. Unknown fields keep their names. */
export function detailRows(detail: unknown): DetailRow[] {
  if (!detail || typeof detail !== 'object' || Array.isArray(detail)) return [];
  return Object.entries(detail as Record<string, unknown>).map(([key, value]): DetailRow => {
    switch (key) {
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
      default:
        return { label: key, value: plain(value), mono: true };
    }
  });
}
