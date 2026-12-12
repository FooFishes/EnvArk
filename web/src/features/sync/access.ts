import { type QueryClient, useQuery } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { getOrgAccessOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';

/** The settings item of sync targets. */
export const TARGETS = 'sync.targets';

export type Level = 'none' | 'view' | 'edit';

/** Whether 同步与轮换 shows: delivered by the server and granted at least view on 同步目标. */
export function canViewSync(meta: MetaOutputBody | undefined, access: OrgAccessOutputBody | undefined) {
  return hasCapability(meta, 'sync') && permission(access, TARGETS) !== 'none';
}

/** The caller's level on sync targets. */
export function useSyncLevel(org: string): Level {
  const { data } = useQuery(getOrgAccessOptions({ path: { org } }));
  return permission(data, TARGETS);
}

/** For route guards: missing unless delivered, forbidden without view. */
export async function requireSync(qc: QueryClient, org: string): Promise<OrgAccessOutputBody> {
  const [meta, access] = await Promise.all([loadMeta(qc), requireOrg(qc, org)]);
  if (!hasCapability(meta, 'sync')) throw notFound();
  if (permission(access, TARGETS) === 'none') throw new ApiError(403, 'forbidden', '');
  return access;
}
