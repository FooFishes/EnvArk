import { type QueryClient, useQuery } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import {
  getCertificateQueryKey,
  getMetaOptions,
  getOrgAccessOptions,
  listCertificatesQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';

/** The settings item of hosted certificates. */
export const HOSTED = 'certificates.hosted';

export type Level = 'none' | 'view' | 'edit';

/** Whether 证书 shows: delivered by the server and granted at least view. */
export function canViewCerts(meta: MetaOutputBody | undefined, access: OrgAccessOutputBody | undefined) {
  return hasCapability(meta, 'certificates') && permission(access, HOSTED) !== 'none';
}

/** The caller's level on hosted certificates. */
export function useCertsLevel(org: string): Level {
  const { data } = useQuery(getOrgAccessOptions({ path: { org } }));
  return permission(data, HOSTED);
}

export function useCertsVisible(org: string): boolean {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  return canViewCerts(meta, access);
}

/** For route guards: missing unless delivered, forbidden without view. */
export async function requireCerts(qc: QueryClient, org: string): Promise<OrgAccessOutputBody> {
  const [meta, access] = await Promise.all([loadMeta(qc), requireOrg(qc, org)]);
  if (!hasCapability(meta, 'certificates')) throw notFound();
  if (permission(access, HOSTED) === 'none') throw new ApiError(403, 'forbidden', '');
  return access;
}

/** Refetches the list and, when given, one certificate after a change. */
export function invalidateCerts(qc: QueryClient, org: string, cert?: string) {
  const jobs = [qc.invalidateQueries({ queryKey: listCertificatesQueryKey({ path: { org } }) })];
  if (cert) jobs.push(qc.invalidateQueries({ queryKey: getCertificateQueryKey({ path: { org, cert } }) }));
  return Promise.all(jobs);
}
