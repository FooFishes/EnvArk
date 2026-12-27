import { isCancelledError, type QueryClient } from '@tanstack/react-query';
import { redirect } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import {
  getMeOptions,
  getMetaOptions,
  getOrgAccessOptions,
  listProjectsOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import { setLanguage } from '@/api/gen/sdk.gen';
import type {
  ListProjectsResponse,
  MeOutputBody,
  MetaOutputBody,
  OrgAccessOutputBody,
} from '@/api/gen/types.gen';
import { settleLanguage } from '@/i18n';

const LAST_ORG = 'envark.lastOrg';

export function rememberOrg(slug: string) {
  localStorage.setItem(LAST_ORG, slug);
}

/** The organization to open after login: the last one used, else the first. */
export function pickOrg(me: MeOutputBody): string | undefined {
  const last = localStorage.getItem(LAST_ORG);
  return me.orgs.find((o) => o.slug === last)?.slug ?? me.orgs[0]?.slug;
}

export async function loadMeta(qc: QueryClient): Promise<MetaOutputBody> {
  return qc.ensureQueryData(getMetaOptions());
}

/**
 * Makes sure the instance is initialized, unsealed and the user is logged in,
 * else redirects to setup, unseal or login. Returns the user.
 */
export async function requireSession(qc: QueryClient, returnTo: string): Promise<MeOutputBody> {
  const meta = await loadMeta(qc);
  if (!meta.initialized) throw redirect({ to: '/setup' });
  if (meta.sealed) throw redirect({ to: '/unseal' });
  try {
    const me = await qc.ensureQueryData(getMeOptions());
    await settleOnce(qc, me);
    return me;
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      throw redirect({ to: '/login', search: returnTo && returnTo !== '/' ? { redirect: returnTo } : {} });
    }
    throw err;
  }
}

/** The user whose language is settled; once per page load is enough. */
let settledFor: string | undefined;

async function settleOnce(qc: QueryClient, me: MeOutputBody) {
  if (settledFor === me.user.id) return;
  settledFor = me.user.id;
  await settleLanguage(me.user.language, async (language) => {
    await setLanguage({ body: { language } });
    qc.setQueryData(getMeOptions().queryKey, { ...me, user: { ...me.user, language } });
  });
}

/** Loads the caller's view of an organization. */
export async function requireOrg(qc: QueryClient, slug: string): Promise<OrgAccessOutputBody> {
  return qc.ensureQueryData(getOrgAccessOptions({ path: { org: slug } }));
}

/**
 * Loads the projects the caller sees, for route guards. A guard can join a
 * fetch started by the page being left; that fetch is cancelled when the page
 * unmounts, so the guard then fetches again instead of failing.
 */
export async function loadProjects(qc: QueryClient, org: string): Promise<ListProjectsResponse> {
  const options = listProjectsOptions({ path: { org } });
  try {
    return await qc.ensureQueryData(options);
  } catch (err) {
    if (!isCancelledError(err)) throw err;
    return qc.fetchQuery(options);
  }
}

/** Whether the server delivers a capability; menus and pages of missing ones stay hidden. */
export function hasCapability(meta: MetaOutputBody | undefined, cap: string): boolean {
  return Boolean(meta?.capabilities.includes(cap));
}

/** The level the caller holds on a settings item, e.g. "audit.logs". */
export function permission(org: OrgAccessOutputBody | undefined, item: string): 'none' | 'view' | 'edit' {
  const v = org?.permissions[item];
  return v === 'edit' || v === 'view' ? v : 'none';
}

/** The highest level the caller holds on any item of a group. */
export function groupPermission(
  org: OrgAccessOutputBody | undefined,
  group: string,
): 'none' | 'view' | 'edit' {
  let best: 'none' | 'view' | 'edit' = 'none';
  for (const [k, v] of Object.entries(org?.permissions ?? {})) {
    if (!k.startsWith(`${group}.`)) continue;
    if (v === 'edit') return 'edit';
    if (v === 'view') best = 'view';
  }
  return best;
}
