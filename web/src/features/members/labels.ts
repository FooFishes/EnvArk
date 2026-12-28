import type { Ref, RoleRef } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { resourceKind } from './scope';

/** Chinese names of the built-in roles. */
export const builtinRoleNames: Record<string, string> = {
  instance_admin: tr('实例管理员'),
  org_admin: tr('组织管理员'),
  member: tr('成员||one'),
  auditor: tr('审计员'),
};

/** What each built-in role may view and change, as written in the access-control rules. */
export const builtinRoleScope: Record<string, string> = {
  instance_admin: tr('实例设置组'),
  org_admin: tr('本组织的全部设置组'),
  member: tr('无设置权限；只看到被授权的项目、环境、文件夹与证书，可以提交审批请求'),
  auditor: tr('本组织的全部设置组与审计日志，只能查看，不能修改'),
};

/** Built-in roles that can be granted inside an organization. */
export const grantableBuiltins = ['org_admin', 'auditor'] as const;

export const isBuiltinId = (id: string) => id in builtinRoleNames;

/** The display name of a role reference. */
export function roleName(r: Pick<RoleRef, 'id' | 'name' | 'builtin'>): string {
  return r.builtin ? (builtinRoleNames[r.id] ?? r.id) : r.name;
}

/** What an invitation gives: 审计员、后端组. Without a role that says more, the user is a 成员. */
export function grantText(roles: RoleRef[], groups: Ref[]): string {
  const names = roles.map(roleName);
  if (!roles.some((r) => r.builtin)) names.unshift(builtinRoleNames.member ?? '');
  return [...names, ...groups.map((g) => g.name)].join(tr('、'));
}

/** Settings groups, in display order. */
export const groupLabels: Record<string, string> = {
  instance: tr('实例'),
  members: tr('成员与权限'),
  secrets: tr('密钥'),
  certificates: tr('证书'),
  kms: 'KMS',
  approvals: tr('审批'),
  sync: tr('同步与轮换'),
  audit: tr('审计'),
};

export const itemLabels: Record<string, string> = {
  'instance.root_key': tr('根密钥解封'),
  'instance.backup': tr('备份与恢复'),
  'instance.idp': tr('身份提供方'),
  'instance.registration': tr('登录与注册'),
  'instance.admins': tr('实例管理员||many'),
  'instance.limits': tr('全局上限与默认值'),
  'members.users': tr('用户'),
  'members.groups': tr('用户组'),
  'members.roles': tr('身份'),
  'members.machine': tr('机器身份'),
  'members.policies': tr('路径策略'),
  'members.jit': tr('临时授权'),
  'secrets.projects': tr('项目与环境'),
  'secrets.file_size_limit': tr('单文件大小上限'),
  'certificates.hosted': tr('证书托管'),
  'certificates.expiry_reminders': tr('到期提醒时间点'),
  'certificates.private_ca': tr('私有 CA 与签发模板'),
  'kms.signing_keys': tr('签名密钥'),
  'approvals.protection': tr('审批保护配置'),
  'approvals.requests': tr('待审批列表处理'),
  'sync.targets': tr('同步目标'),
  'sync.databases': tr('数据库'),
  'sync.gateways': tr('内网网关'),
  'audit.logs': tr('审计日志检索'),
};

export const levelLabels: Record<string, string> = { view: tr('查看'), edit: tr('修改') };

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
  { id: 'list', label: tr('列出键名'), hint: tr('不显示值') },
  { id: 'read', label: tr('读取值'), hint: tr('显示与复制密钥值') },
  { id: 'write', label: tr('写入'), hint: tr('新增与修改密钥') },
  { id: 'delete', label: tr('删除'), hint: tr('删除密钥') },
  { id: 'rollback', label: tr('回滚'), hint: tr('回滚到历史版本') },
] as const;

/** Actions of a policy on KMS keys (kms:* or kms:<key name>). */
export const kmsActionInfo = [
  { id: 'sign', label: tr('签名'), hint: tr('签名与验签') },
  { id: 'crypt', label: tr('加解密'), hint: tr('加密与解密') },
  { id: 'manage', label: tr('管理密钥'), hint: tr('新建与删除 KMS 密钥') },
] as const;

/** Actions of a policy on hosted certificates (cert:* or cert:<certificate name>). */
export const certActionInfo = [
  { id: 'view', label: tr('查看证书'), hint: tr('查看与下载证书，不含私钥') },
  { id: 'private_key', label: tr('下载私钥'), hint: tr('下载时带上私钥') },
  { id: 'manage', label: tr('管理证书'), hint: tr('上传、上传新版本与删除证书') },
] as const;

/** Actions of a policy on issuing templates of the private CAs (tpl:* or tpl:<template name>). */
export const tplActionInfo = [
  { id: 'issue', label: tr('申请证书'), hint: tr('按签发模板申请私有 CA 签发的证书') },
] as const;

/** Actions of a policy on database connections (db:* or db:<connection name>). */
export const dbActionInfo = [
  { id: 'creds', label: tr('申请动态凭据'), hint: tr('申请与提前收回临时账号') },
  { id: 'manage', label: tr('管理数据库'), hint: tr('添加、修改与删除连接，开启与关闭自动轮换') },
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
  user: tr('用户||one'),
  group: tr('用户组||one'),
  machine: tr('机器身份||one'),
};

export const mfaLabels: Record<string, string> = { totp: 'TOTP', passkey: 'Passkey' };

/** Bound second factors, or undefined when none is bound. */
export function mfaText(mfa: string[]): string | undefined {
  return mfa.length ? mfa.map((m) => mfaLabels[m] ?? m).join(tr('、')) : undefined;
}
