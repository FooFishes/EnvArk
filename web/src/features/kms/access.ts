import type { QueryClient } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { ListProjectsResponse, MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';

/** The settings item that shows and manages the KMS keys of every project. */
export const SIGNING_KEYS = 'kms.signing_keys';

/**
 * Whether KMS shows: delivered by the server, and the caller holds 签名密钥
 * or sees, or may create, KMS keys in at least one project.
 */
export function canViewKMS(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
  projects: ListProjectsResponse | undefined,
) {
  if (!hasCapability(meta, 'kms')) return false;
  return permission(access, SIGNING_KEYS) !== 'none' || Boolean(projects?.projects.some((p) => p.kms));
}

/** For route guards: missing unless delivered, forbidden without any key to see. */
export async function requireKMS(qc: QueryClient, org: string): Promise<OrgAccessOutputBody> {
  const [meta, access, projects] = await Promise.all([
    loadMeta(qc),
    requireOrg(qc, org),
    qc.ensureQueryData(listProjectsOptions({ path: { org } })),
  ]);
  if (!hasCapability(meta, 'kms')) throw notFound();
  if (!canViewKMS(meta, access, projects)) throw new ApiError(403, 'forbidden', '');
  return access;
}
