import { type QueryClient, useQuery } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import {
  getCertificateQueryKey,
  getMetaOptions,
  getOrgAccessOptions,
  listCertificatesQueryKey,
  listProjectsOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { ListProjectsResponse, MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';

/** The settings item that grants the hosted certificates of every project. */
export const HOSTED = 'certificates.hosted';

/**
 * Whether 证书 shows: delivered by the server, and the caller holds 证书托管
 * or sees the certificates of at least one project through a path policy.
 */
export function canViewCerts(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
  projects: ListProjectsResponse | undefined,
) {
  if (!hasCapability(meta, 'certificates')) return false;
  return permission(access, HOSTED) !== 'none' || Boolean(projects?.projects.some((p) => p.certificates));
}

/** The projects whose certificates the caller sees, and those they may upload to. */
export function useCertProjects(org: string): { visible: string[]; upload: string[] } {
  const { data } = useQuery(listProjectsOptions({ path: { org } }));
  const list = data?.projects ?? [];
  return {
    visible: list.filter((p) => p.certificates).map((p) => p.name),
    upload: list.filter((p) => p.upload_certificate).map((p) => p.name),
  };
}

export function useCertsVisible(org: string): boolean {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const { data: projects } = useQuery(listProjectsOptions({ path: { org } }));
  return canViewCerts(meta, access, projects);
}

/** For route guards: missing unless delivered, forbidden without any certificate to see. */
export async function requireCerts(qc: QueryClient, org: string): Promise<OrgAccessOutputBody> {
  const [meta, access, projects] = await Promise.all([
    loadMeta(qc),
    requireOrg(qc, org),
    qc.ensureQueryData(listProjectsOptions({ path: { org } })),
  ]);
  if (!hasCapability(meta, 'certificates')) throw notFound();
  if (!canViewCerts(meta, access, projects)) throw new ApiError(403, 'forbidden', '');
  return access;
}

/** Refetches every list and, when given, one certificate after a change. */
export function invalidateCerts(qc: QueryClient, org: string, cert?: { project: string; name: string }) {
  const jobs = [qc.invalidateQueries({ queryKey: listCertificatesQueryKey({ path: { org } }).slice(0, 1) })];
  if (cert) {
    jobs.push(
      qc.invalidateQueries({
        queryKey: getCertificateQueryKey({ path: { org, project: cert.project, cert: cert.name } }),
      }),
    );
  }
  return Promise.all(jobs);
}
