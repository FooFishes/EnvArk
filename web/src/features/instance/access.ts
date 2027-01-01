import type { QueryClient } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import type { MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';
import { tr } from '@/i18n';

/**
 * The pages of 实例设置, with the capability that delivers each one and the
 * settings item it needs. A page shows once its capability is delivered.
 */
export const instanceTabs = [
  {
    key: 'root-key',
    label: tr('根密钥'),
    capability: 'root_key',
    item: 'instance.root_key',
    to: '/o/$org/instance/root-key',
  },
  {
    key: 'backup',
    label: tr('备份与恢复'),
    capability: 'backup',
    item: 'instance.backup',
    to: '/o/$org/instance/backup',
  },
  {
    key: 'idp',
    label: tr('身份提供方'),
    capability: 'sso',
    item: 'instance.idp',
    to: '/o/$org/instance/idp',
  },
  {
    key: 'login',
    label: tr('登录与注册'),
    capability: 'registration',
    item: 'instance.registration',
    to: '/o/$org/instance/login',
  },
  {
    key: 'admins',
    label: tr('实例管理员||many'),
    capability: 'instance_admins',
    item: 'instance.admins',
    to: '/o/$org/instance/admins',
  },
  {
    key: 'limits',
    label: tr('全局上限与默认值'),
    capability: 'instance_limits',
    item: 'instance.limits',
    to: '/o/$org/instance/limits',
  },
  {
    key: 'mail',
    label: tr('邮件发信'),
    capability: 'mail',
    item: 'instance.mail',
    to: '/o/$org/instance/mail',
  },
  {
    key: 'mcp',
    label: tr('Agent 接入'),
    capability: 'mcp',
    item: 'instance.mcp',
    to: '/o/$org/instance/mcp',
  },
  {
    key: 'github',
    label: tr('GitHub 授权'),
    capability: 'github_app',
    item: 'instance.github',
    to: '/o/$org/instance/github',
  },
  {
    key: 'audit',
    label: tr('实例审计'),
    capability: 'instance_audit',
    item: 'instance.audit',
    to: '/o/$org/instance/audit',
  },
] as const;

export type InstanceTab = (typeof instanceTabs)[number];
export type InstanceTabKey = InstanceTab['key'];

/** The pages of 实例设置 the server delivers and the caller may open. */
export function visibleInstanceTabs(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
): InstanceTab[] {
  return instanceTabs.filter(
    (t) => hasCapability(meta, t.capability) && permission(access, t.item) !== 'none',
  );
}

/**
 * For route guards: the page (or, without one, any page of 实例设置) must be
 * delivered, else it is missing; the caller must hold view on it, else it is forbidden.
 */
export async function requireInstanceTab(
  qc: QueryClient,
  org: string,
  key?: InstanceTabKey,
): Promise<InstanceTab> {
  const [meta, access] = await Promise.all([loadMeta(qc), requireOrg(qc, org)]);
  const candidates = instanceTabs.filter((t) => (key ? t.key === key : true));
  const delivered = candidates.filter((t) => hasCapability(meta, t.capability));
  if (delivered.length === 0) throw notFound();
  const allowed = delivered.find((t) => permission(access, t.item) !== 'none');
  if (!allowed) throw new ApiError(403, 'forbidden', '');
  return allowed;
}
