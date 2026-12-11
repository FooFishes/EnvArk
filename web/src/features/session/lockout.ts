import { useQueryClient } from '@tanstack/react-query';
import { useLocation, useNavigate } from '@tanstack/react-router';
import { useCallback } from 'react';
import { ApiError } from '@/api/client';
import { resetSessionCache } from '@/features/entry/auth';

/**
 * Whether a failed 重新验证身份 reached the limit of failed attempts: the
 * account is locked like after failed logins, and this browser's login has
 * ended.
 */
export function isLockedOut(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'account_locked';
}

/**
 * Returns a handler for errors of 重新验证身份. When the account got locked,
 * it opens the login page, which says why, and returns true; for other
 * errors it does nothing and returns false.
 */
export function useLockedOut(): (err: unknown) => boolean {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const href = useLocation({ select: (l) => l.href });
  return useCallback(
    (err: unknown) => {
      if (!isLockedOut(err)) return false;
      void navigate({ to: '/login', search: { redirect: href, locked: true } }).then(() =>
        resetSessionCache(qc),
      );
      return true;
    },
    [navigate, href, qc],
  );
}
