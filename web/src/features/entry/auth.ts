import type { QueryClient } from '@tanstack/react-query';
import { useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useCallback } from 'react';
import { ApiError } from '@/api/client';
import {
  getMeQueryKey,
  getMetaQueryKey,
  listLoginProvidersQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import { getMe } from '@/api/gen/sdk.gen';

/** Search params of the login pages: where to go after login. */
export interface RedirectSearch {
  redirect?: string;
}

/**
 * Keeps only paths on this site, so a crafted link cannot send the user to
 * another site after login.
 */
export function safeRedirect(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined;
  if (!value.startsWith('/') || value.startsWith('//') || value.startsWith('/\\')) return undefined;
  return value;
}

export function validateRedirectSearch(search: Record<string, unknown>): RedirectSearch {
  // The router keeps raw keys the validator leaves out, so a rejected value is overwritten.
  return { redirect: safeRedirect(search.redirect) };
}

/** Search params of the login page: also why the previous login ended, when it was locked out. */
export interface LoginSearch extends RedirectSearch {
  locked?: boolean;
}

export function validateLoginSearch(search: Record<string, unknown>): LoginSearch {
  return { ...validateRedirectSearch(search), locked: search.locked === true ? true : undefined };
}

/** The search to carry `redirect` on to the next login page. */
export function redirectSearch(redirect: string | undefined): RedirectSearch {
  return redirect ? { redirect } : {};
}

/**
 * Whether a user is fully logged in. Asks the server rather than the cache,
 * and outside the query cache so a 401 does not raise "session expired".
 */
export async function hasSession(qc: QueryClient): Promise<boolean> {
  try {
    const { data } = await getMe({ throwOnError: true });
    qc.setQueryData(getMeQueryKey(), data);
    return true;
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) return false;
    throw err;
  }
}

/**
 * Drops everything cached for the previous session. What is the same for
 * everyone stays: the login page may already be loading it, and would wait
 * forever for a query dropped under it.
 */
export function resetSessionCache(qc: QueryClient) {
  const shared: string[] = [getMetaQueryKey()[0]._id, listLoginProvidersQueryKey()[0]._id];
  qc.removeQueries({
    predicate: (q) => !shared.includes((q.queryKey[0] as { _id?: string } | undefined)?._id ?? ''),
  });
}

const PENDING_LOGIN = 'envark.pendingLogin';
const PENDING_METHODS = 'envark.pendingMethods';

export type MfaMethod = 'totp' | 'passkey';

/** Remembers the account and its second factors between the first login step and the second. */
export function rememberPendingLogin(username: string, methods: MfaMethod[]) {
  sessionStorage.setItem(PENDING_LOGIN, username);
  sessionStorage.setItem(PENDING_METHODS, methods.join(','));
}

export function pendingLogin(): string | undefined {
  return sessionStorage.getItem(PENDING_LOGIN) ?? undefined;
}

/** The second factors of the pending login; TOTP when unknown. */
export function pendingMethods(): MfaMethod[] {
  const raw = sessionStorage.getItem(PENDING_METHODS) ?? '';
  const methods = raw.split(',').filter((m): m is MfaMethod => m === 'totp' || m === 'passkey');
  return methods.length ? methods : ['totp'];
}

/** The answer to a first login step. */
interface LoginStep {
  username: string;
  mfa_required: boolean;
  mfa_methods: MfaMethod[];
}

/** Goes on after a first login step: to the second factor when one is due, else into the console. */
export function useEnter() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  return useCallback(
    async (step: LoginStep | null, redirect?: string) => {
      if (step?.mfa_required) {
        rememberPendingLogin(step.username, step.mfa_methods);
        await navigate({ to: '/login/verify', search: redirectSearch(redirect), replace: true });
        return;
      }
      resetSessionCache(qc);
      await navigate({ href: redirect ?? '/', replace: true });
    },
    [qc, navigate],
  );
}

export function clearPendingLogin() {
  sessionStorage.removeItem(PENDING_LOGIN);
  sessionStorage.removeItem(PENDING_METHODS);
}

/** Leaves the console for another site (an identity provider); replaced in tests. */
export const browser = {
  assign(url: string) {
    window.location.assign(url);
  },
};
