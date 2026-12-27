import type { QueryClient } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import type { ListProjectsResponse, MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { canViewCerts } from '@/features/certs/access';
import { visibleInstanceTabs } from '@/features/instance/access';
import { canViewKMS } from '@/features/kms/access';
import {
  groupPermission,
  hasCapability,
  loadMeta,
  loadProjects,
  permission,
  requireOrg,
} from '@/features/session/session';
import { canViewSync } from '@/features/sync/access';
import { tr } from '@/i18n';
import { canViewOrgSettings } from './access';

/** The sidebar menus, top to bottom: the path under /o/$org and the label. */
export const MENUS = [
  { path: 'projects', label: tr('密钥') },
  { path: 'certs', label: tr('证书') },
  { path: 'kms', label: 'KMS' },
  { path: 'sync', label: tr('同步与轮换') },
  { path: 'approvals', label: tr('审批') },
  { path: 'audit', label: tr('审计日志') },
  { path: 'members', label: tr('成员与权限') },
  { path: 'settings', label: tr('组织设置') },
  { path: 'instance', label: tr('实例设置') },
] as const;

export type MenuPath = (typeof MENUS)[number]['path'];

/**
 * Whether 密钥 shows: the user was given some project, or may create one.
 * Unknown while the projects load, then it shows.
 */
export function canViewSecrets(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
  projects: ListProjectsResponse | undefined,
): boolean {
  if (!hasCapability(meta, 'secrets')) return false;
  if (permission(access, 'secrets.projects') !== 'none') return true;
  return projects === undefined || projects.projects.length > 0;
}

/** For the 密钥 routes: missing unless delivered, forbidden without any project to see or create. */
export async function requireSecrets(qc: QueryClient, org: string): Promise<OrgAccessOutputBody> {
  const [meta, access, projects] = await Promise.all([
    loadMeta(qc),
    requireOrg(qc, org),
    loadProjects(qc, org),
  ]);
  if (!hasCapability(meta, 'secrets')) throw notFound();
  if (!canViewSecrets(meta, access, projects)) throw new ApiError(403, 'forbidden', '');
  return access;
}

/** The menus the user sees, in sidebar order. */
export function visibleMenus(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
  projects: ListProjectsResponse | undefined,
): Set<MenuPath> {
  const secrets = canViewSecrets(meta, access, projects);
  const kms = canViewKMS(meta, access, projects);
  const shown: Record<MenuPath, boolean> = {
    projects: secrets,
    certs: canViewCerts(meta, access, projects),
    kms,
    sync: canViewSync(meta, access, projects),
    // Requests are about environments and KMS signing keys; holders of the 审批 group see it too.
    approvals:
      hasCapability(meta, 'approvals') && (secrets || kms || groupPermission(access, 'approvals') !== 'none'),
    audit: hasCapability(meta, 'audit') && permission(access, 'audit.logs') !== 'none',
    members: hasCapability(meta, 'members') && groupPermission(access, 'members') !== 'none',
    settings: hasCapability(meta, 'org_settings') && canViewOrgSettings(meta, access),
    instance: visibleInstanceTabs(meta, access).length > 0,
  };
  return new Set(MENUS.map((m) => m.path).filter((p) => shown[p]));
}

/** The first menu of the sidebar, for links that point to no page. */
export async function firstMenu(qc: QueryClient, org: string): Promise<MenuPath> {
  const [meta, access, projects] = await Promise.all([
    loadMeta(qc),
    requireOrg(qc, org),
    loadProjects(qc, org),
  ]);
  const [first] = visibleMenus(meta, access, projects);
  return first ?? 'projects';
}
