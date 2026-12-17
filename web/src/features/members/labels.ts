import type { RoleRef } from '@/api/gen/types.gen';
import { resourceKind } from './scope';

/** Chinese names of the built-in roles. */
export const builtinRoleNames: Record<string, string> = {
  instance_admin: '实例管理员',
  org_admin: '组织管理员',
  member: '成员',
  auditor: '审计员',
};

/** What each built-in role may view and change, as written in the access-control rules. */
export const builtinRoleScope: Record<string, string> = {
  instance_admin: '实例设置组',
  org_admin: '本组织的全部设置组',
  member: '无设置权限；只看到被授权的项目、环境、文件夹与证书，可以提交审批请求',
  auditor: '本组织的全部设置组与审计日志，只能查看，不能修改',
};

/** Built-in roles that can be granted inside an organization. */
export const grantableBuiltins = ['org_admin', 'auditor'] as const;

export const isBuiltinId = (id: string) => id in builtinRoleNames;

/** The display name of a role reference. */
export function roleName(r: Pick<RoleRef, 'id' | 'name' | 'builtin'>): string {
  return r.builtin ? (builtinRoleNames[r.id] ?? r.id) : r.name;
}

/** Settings groups, in display order. */
export const groupLabels: Record<string, string> = {
  instance: '实例',
  members: '成员与权限',
  secrets: '密钥',
  certificates: '证书',
  kms: 'KMS',
  approvals: '审批',
  sync: '同步与轮换',
  audit: '审计',
};

export const itemLabels: Record<string, string> = {
  'instance.root_key': '根密钥解封',
  'instance.backup': '备份与恢复',
  'instance.idp': '身份提供方',
  'instance.admins': '实例管理员',
  'instance.limits': '全局上限与默认值',
  'members.users': '用户',
  'members.groups': '用户组',
  'members.roles': '身份',
  'members.machine': '机器身份',
  'members.policies': '路径策略',
  'members.jit': '临时授权',
  'secrets.projects': '项目与环境',
  'secrets.file_size_limit': '单文件大小上限',
  'certificates.hosted': '证书托管',
  'certificates.expiry_reminders': '到期提醒时间点',
  'certificates.private_ca': '私有 CA 与签发模板',
  'kms.signing_keys': '签名密钥',
  'approvals.protection': '审批保护配置',
  'approvals.requests': '待审批列表处理',
  'sync.targets': '同步目标',
  'sync.databases': '数据库',
  'sync.gateways': '内网网关',
  'audit.logs': '审计日志检索',
};

export const levelLabels: Record<string, string> = { view: '查看', edit: '修改' };

const groupCapabilities: Record<string, string> = {
  members: 'members',
  secrets: 'secrets',
  certificates: 'certificates',
  kms: 'kms',
  approvals: 'approvals',
  sync: 'sync',
  audit: 'audit',
  instance: 'instance_settings',
};

const itemCapabilities: Record<string, string> = {
  'members.machine': 'machine_identities',
  'members.jit': 'jit',
  'certificates.private_ca': 'private_ca',
  'sync.databases': 'databases',
  'sync.gateways': 'gateways',
};

/** The server capability a settings item belongs to; items of missing capabilities stay hidden. */
export function itemCapability(item: string): string {
  const group = item.split('.')[0] ?? '';
  return itemCapabilities[item] ?? groupCapabilities[group] ?? group;
}

/** The capability a whole settings group stands for. */
export function groupCapability(group: string): string {
  return groupCapabilities[group] ?? group;
}

/** Path policy actions in display order, with what each allows. */
export const actionInfo = [
  { id: 'list', label: '列出键名', hint: '不显示值' },
  { id: 'read', label: '读取值', hint: '显示与复制密钥值' },
  { id: 'write', label: '写入', hint: '新增与修改密钥' },
  { id: 'delete', label: '删除', hint: '删除密钥' },
  { id: 'rollback', label: '回滚', hint: '回滚到历史版本' },
] as const;

/** Actions of a policy on KMS keys (kms:* or kms:<key name>). */
export const kmsActionInfo = [
  { id: 'sign', label: '签名', hint: '签名与验签' },
  { id: 'crypt', label: '加解密', hint: '加密与解密' },
  { id: 'manage', label: '管理密钥', hint: '新建与删除 KMS 密钥' },
] as const;

/** Actions of a policy on hosted certificates (cert:* or cert:<certificate name>). */
export const certActionInfo = [
  { id: 'view', label: '查看证书', hint: '查看与下载证书，不含私钥' },
  { id: 'private_key', label: '下载私钥', hint: '下载时带上私钥' },
  { id: 'manage', label: '管理证书', hint: '上传、上传新版本与删除证书' },
] as const;

/** Actions of a policy on issuing templates of the private CAs (tpl:* or tpl:<template name>). */
export const tplActionInfo = [
  { id: 'issue', label: '申请证书', hint: '按签发模板申请私有 CA 签发的证书' },
] as const;

/** Actions of a policy on database connections (db:* or db:<connection name>). */
export const dbActionInfo = [
  { id: 'creds', label: '申请动态凭据', hint: '申请与提前收回临时账号' },
  { id: 'manage', label: '管理数据库', hint: '添加、修改与删除连接，开启与关闭自动轮换' },
] as const;

/** The actions a policy with this scope may hold, in display order. */
export function actionsFor(scope: string): readonly { id: string; label: string; hint: string }[] {
  const kind = resourceKind(scope);
  if (kind === 'kms') return kmsActionInfo;
  if (kind === 'cert') return certActionInfo;
  if (kind === 'tpl') return tplActionInfo;
  if (kind === 'db') return dbActionInfo;
  return actionInfo;
}

/** The actions of a policy as words, in display order: 签名、加解密. */
export function actionLabels(scope: string, actions: string[]): string[] {
  const info = actionsFor(scope);
  const at = (id: string) => {
    const i = info.findIndex((a) => a.id === id);
    return i < 0 ? info.length : i;
  };
  return [...actions].sort((a, b) => at(a) - at(b)).map((id) => info.find((a) => a.id === id)?.label ?? id);
}

/** Actions sorted into display order. */
export const subjectTypeLabels: Record<string, string> = {
  user: '用户',
  group: '用户组',
  machine: '机器身份',
};

export const mfaLabels: Record<string, string> = { totp: 'TOTP', passkey: 'Passkey' };

/** Bound second factors, or undefined when none is bound. */
export function mfaText(mfa: string[]): string | undefined {
  return mfa.length ? mfa.map((m) => mfaLabels[m] ?? m).join('、') : undefined;
}

const cjk = /[㐀-鿿]/;
const latin = /[A-Za-z0-9_./*:@-]/;

/**
 * Joins pieces of a sentence, putting a half-width space wherever a Chinese
 * character meets a Latin letter, a digit or a path.
 */
export function sentence(...parts: (string | number)[]): string {
  let out = '';
  for (const raw of parts) {
    const part = String(raw);
    if (!part) continue;
    const prev = out.at(-1) ?? '';
    const next = part[0] ?? '';
    const needsSpace = (cjk.test(prev) && latin.test(next)) || (latin.test(prev) && cjk.test(next));
    out += needsSpace ? ` ${part}` : part;
  }
  return out;
}
