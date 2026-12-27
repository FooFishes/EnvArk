import { type QueryClient, type QueryKey, useQuery } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { getMetaOptions, getOrgAccessOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';
import { tr } from '@/i18n';

/** The tabs of 成员与权限, with the settings item each one needs. */
export const memberTabs = [
  { key: 'users', label: tr('用户'), item: 'members.users', to: '/o/$org/members/users' },
  { key: 'groups', label: tr('用户组'), item: 'members.groups', to: '/o/$org/members/groups' },
  { key: 'roles', label: tr('身份'), item: 'members.roles', to: '/o/$org/members/roles' },
  { key: 'machines', label: tr('机器身份'), item: 'members.machine', to: '/o/$org/members/machines' },
  { key: 'policies', label: tr('路径策略'), item: 'members.policies', to: '/o/$org/members/policies' },
  { key: 'jit', label: tr('临时授权'), item: 'members.jit', to: '/o/$org/members/jit' },
] as const;

export type MemberTab = (typeof memberTabs)[number]['key'];

export type Level = 'none' | 'view' | 'edit';

export interface MembersAccess {
  users: Level;
  groups: Level;
  roles: Level;
  machines: Level;
  policies: Level;
  jit: Level;
}

/** The caller's levels; 机器身份 counts only once the server delivers machine identities. */
export function membersAccess(
  access: OrgAccessOutputBody | undefined,
  meta: MetaOutputBody | undefined,
): MembersAccess {
  return {
    users: permission(access, 'members.users'),
    groups: permission(access, 'members.groups'),
    roles: permission(access, 'members.roles'),
    machines: hasCapability(meta, 'machine_identities') ? permission(access, 'members.machine') : 'none',
    policies: permission(access, 'members.policies'),
    jit: hasCapability(meta, 'jit') ? permission(access, 'members.jit') : 'none',
  };
}

/** The caller's levels on the items of 成员与权限. */
export function useMembersAccess(org: string): MembersAccess {
  const { data } = useQuery(getOrgAccessOptions({ path: { org } }));
  return membersAccess(data, useMeta());
}

export function useMeta() {
  return useQuery(getMetaOptions()).data;
}

/**
 * For route guards: 成员与权限 must be delivered by the server and the caller
 * must hold at least view on the item, else the page is missing or forbidden.
 */
export async function requireMembersItem(
  qc: QueryClient,
  org: string,
  item?: string,
): Promise<OrgAccessOutputBody> {
  const [meta, access] = await Promise.all([loadMeta(qc), requireOrg(qc, org)]);
  if (!hasCapability(meta, 'members')) throw notFound();
  if (item === 'members.machine' && !hasCapability(meta, 'machine_identities')) throw notFound();
  if (item === 'members.jit' && !hasCapability(meta, 'jit')) throw notFound();
  const levels = membersAccess(access, meta);
  const allowed = item
    ? permission(access, item) !== 'none'
    : Object.values(levels).some((l) => l !== 'none');
  if (!allowed) throw new ApiError(403, 'forbidden', '');
  return access;
}

const memberQueries = new Set([
  'listMembers',
  'listInvitations',
  'getMember',
  'listGroups',
  'getGroup',
  'listRoles',
  'getRole',
  'listPolicies',
  'listMachineIdentities',
  'getAppRole',
  'getTrustRule',
]);

/**
 * Refetches everything 成员与权限 shows after a change; one change can touch several views.
 * `except` skips one query, such as the detail of a group just deleted.
 */
export function invalidateMembers(qc: QueryClient, except?: QueryKey) {
  const skip = except ? JSON.stringify(except) : undefined;
  return qc.invalidateQueries({
    predicate: (q) => {
      const head = q.queryKey[0] as { _id?: string } | undefined;
      if (!head?._id || !memberQueries.has(head._id)) return false;
      return skip === undefined || JSON.stringify(q.queryKey) !== skip;
    },
  });
}
