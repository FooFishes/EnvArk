import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useEffect, useRef } from 'react';
import { ApiError } from '@/api/client';
import { finishSsoLoginMutation, getMeQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, useToast } from '@/ui';
import { safeRedirect, useEnter } from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

const BINDING_ERRORS = ['identity_in_use', 'identity_bound'];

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
 * to the server, which finishes the login, the re-verification or the binding
 * of a login method once.
 */
export function SsoCallbackPage({ search }: { search: SsoCallbackSearch }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enter = useEnter();
  const toast = useToast();
  const sent = useRef(false);

  const finish = useMutation({
    ...finishSsoLoginMutation(),
    onSuccess: async (res) => {
      const redirect = safeRedirect(res.redirect);
      if (!res.reauth && !res.bound) return enter(res, redirect);
      if (res.bound) {
        await qc.invalidateQueries({ queryKey: getMeQueryKey() });
        toast(tr('已绑定登录方式'));
      }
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

  // Only a binding fails for these: the user is still logged in.
  const binding = finish.error instanceof ApiError && BINDING_ERRORS.includes(finish.error.code);

  return (
    <EntryPage>
      <h1 className={styles.title}>{tr('单点登录')}</h1>
      {failure ? (
        <>
          <ErrorBanner>{failure}</ErrorBanner>
          <Button
            variant="primary"
            size="lg"
            onClick={() => void navigate({ to: binding ? '/profile' : '/login', replace: true })}
          >
            {binding ? tr('返回个人设置') : tr('返回登录')}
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
