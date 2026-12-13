import { type QueryClient, useQuery } from '@tanstack/react-query';
import { notFound, redirect } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import {
  getMetaOptions,
  getOrgAccessOptions,
  listProjectsOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { ListProjectsResponse, MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';

/** The settings item of sync targets. */
export const TARGETS = 'sync.targets';
/** The settings item of database connections, rotations and dynamic credentials. */
export const DATABASES = 'sync.databases';
/** The settings item of gateways in private networks. */
export const GATEWAYS = 'sync.gateways';

export type Level = 'none' | 'view' | 'edit';

/** Whether 同步目标 shows: delivered by the server and granted at least view. */
export function canViewTargets(meta: MetaOutputBody | undefined, access: OrgAccessOutputBody | undefined) {
  return hasCapability(meta, 'sync') && permission(access, TARGETS) !== 'none';
}

/**
 * Whether 数据库, 自动轮换 and 动态凭据 show: delivered by the server, and the
 * caller sees the connections of every project or of some through path policies.
 */
export function canViewDatabases(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
  projects: ListProjectsResponse | undefined,
) {
  if (!hasCapability(meta, 'databases')) return false;
  return permission(access, DATABASES) !== 'none' || Boolean(projects?.projects.some((p) => p.databases));
}

/** Whether 内网网关 shows: delivered by the server and granted at least view. */
export function canViewGateways(meta: MetaOutputBody | undefined, access: OrgAccessOutputBody | undefined) {
  return hasCapability(meta, 'gateways') && permission(access, GATEWAYS) !== 'none';
}

/** Whether 同步与轮换 shows: any of its tabs does. */
export function canViewSync(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
  projects: ListProjectsResponse | undefined,
) {
  return (
    canViewTargets(meta, access) || canViewDatabases(meta, access, projects) || canViewGateways(meta, access)
  );
}

/** The caller's level on sync targets. */
export function useSyncLevel(org: string): Level {
  const { data } = useQuery(getOrgAccessOptions({ path: { org } }));
  return permission(data, TARGETS);
}

/** The caller's level on gateways. */
export function useGatewayLevel(org: string): Level {
  const { data } = useQuery(getOrgAccessOptions({ path: { org } }));
  return permission(data, GATEWAYS);
}

/** Which tabs of 同步与轮换 the caller can open. */
export function useSyncTabs(org: string): { targets: boolean; databases: boolean; gateways: boolean } {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const { data: projects } = useQuery(listProjectsOptions({ path: { org } }));
  return {
    targets: canViewTargets(meta, access),
    databases: canViewDatabases(meta, access, projects),
    gateways: canViewGateways(meta, access),
  };
}

/** The projects whose connections the caller sees, and those they may add one to. */
export function useDatabaseProjects(org: string): { visible: string[]; add: string[] } {
  const { data } = useQuery(listProjectsOptions({ path: { org } }));
  const list = data?.projects ?? [];
  return {
    visible: list.filter((p) => p.databases).map((p) => p.name),
    add: list.filter((p) => p.add_database).map((p) => p.name),
  };
}

async function load(qc: QueryClient, org: string) {
  const [meta, access, projects] = await Promise.all([
    loadMeta(qc),
    requireOrg(qc, org),
    qc.ensureQueryData(listProjectsOptions({ path: { org } })),
  ]);
  return { meta, access, projects };
}

/** For the route guard of 同步与轮换: missing unless delivered, forbidden without any tab. */
export async function requireSync(qc: QueryClient, org: string): Promise<OrgAccessOutputBody> {
  const { meta, access, projects } = await load(qc, org);
  if (!['sync', 'databases', 'gateways'].some((c) => hasCapability(meta, c))) throw notFound();
  if (!canViewSync(meta, access, projects)) throw new ApiError(403, 'forbidden', '');
  return access;
}

/** For 同步目标: callers who cannot see it land on the first tab they can. */
export async function requireTargets(qc: QueryClient, org: string) {
  const { meta, access, projects } = await load(qc, org);
  if (canViewTargets(meta, access)) return;
  if (canViewDatabases(meta, access, projects))
    throw redirect({ to: '/o/$org/sync/databases', params: { org } });
  if (canViewGateways(meta, access)) throw redirect({ to: '/o/$org/sync/gateways', params: { org } });
  throw new ApiError(403, 'forbidden', '');
}

/** For 内网网关. */
export async function requireGateways(qc: QueryClient, org: string) {
  const { meta, access } = await load(qc, org);
  if (!hasCapability(meta, 'gateways')) throw notFound();
  if (!canViewGateways(meta, access)) throw new ApiError(403, 'forbidden', '');
}

/** For 数据库, 自动轮换 and 动态凭据. */
export async function requireDatabases(qc: QueryClient, org: string) {
  const { meta, access, projects } = await load(qc, org);
  if (!hasCapability(meta, 'databases')) throw notFound();
  if (!canViewDatabases(meta, access, projects)) throw new ApiError(403, 'forbidden', '');
}
