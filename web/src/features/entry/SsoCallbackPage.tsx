import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useEffect, useRef } from 'react';
import { finishSsoLoginMutation } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button } from '@/ui';
import { redirectSearch, rememberPendingLogin, resetSessionCache, safeRedirect } from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

export interface SsoCallbackSearch {
  state?: string;
  code?: string;
  /** Set by the provider when it did not log the user in, e.g. access_denied. */
  error?: string;
}

export function validateSsoCallbackSearch(search: Record<string, unknown>): SsoCallbackSearch {
  const str = (v: unknown) => (typeof v === 'string' && v ? v : undefined);
  return { state: str(search.state), code: str(search.code), error: str(search.error) };
}

/**
 * Where the identity provider sends the browser back. Hands state and code
 * to the server, which finishes the login (or the re-verification) once.
 */
export function SsoCallbackPage({ search }: { search: SsoCallbackSearch }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const sent = useRef(false);

  const finish = useMutation({
    ...finishSsoLoginMutation(),
    onSuccess: async (res) => {
      const redirect = safeRedirect(res.redirect);
      if (res.reauth) {
        await navigate({ href: redirect ?? '/', replace: true });
        return;
      }
      if (res.mfa_required) {
        rememberPendingLogin(res.username, res.mfa_methods);
        await navigate({ to: '/login/verify', search: redirectSearch(redirect), replace: true });
        return;
      }
      resetSessionCache(qc);
      await navigate({ href: redirect ?? '/', replace: true });
    },
  });

  const { state, code, error } = search;
  const usable = Boolean(state && code && !error);
  const { mutate } = finish;

  useEffect(() => {
    // The state is single-use: send it once even when effects run twice.
    if (error || sent.current || !state || !code) return;
    sent.current = true;
    mutate({ body: { state, code } });
  }, [error, state, code, mutate]);

  const failure = error
    ? error === 'access_denied'
      ? tr('身份提供方拒绝了登录')
      : tr('身份提供方未完成登录')
    : !usable
      ? tr('登录请求不完整')
      : finish.isError
        ? errorMessage(finish.error)
        : undefined;

  return (
    <EntryPage>
      <h1 className={styles.title}>{tr('单点登录')}</h1>
      {failure ? (
        <>
          <ErrorBanner>{failure}</ErrorBanner>
          <Button variant="primary" size="lg" onClick={() => void navigate({ to: '/login', replace: true })}>
            {tr('返回登录')}
          </Button>
        </>
      ) : (
        <p className={styles.subtitle} role="status">
          {tr('正在完成登录')}
        </p>
      )}
    </EntryPage>
  );
}
