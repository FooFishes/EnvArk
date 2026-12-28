import { useMutation } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { loginEmailLinkMutation } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button } from '@/ui';
import { safeRedirect, useEnter } from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

/**
 * The page a mailed login link opens. The link works once, so it waits for a
 * click: mail scanners open links, but press no buttons.
 */
export function EmailLoginPage({ token }: { token: string }) {
  const navigate = useNavigate();
  const enter = useEnter();
  const login = useMutation({
    ...loginEmailLinkMutation(),
    onSuccess: (res) => enter(res, safeRedirect(res.redirect)),
  });
  const gone = login.error instanceof ApiError && login.error.code === 'login_link_invalid';

  return (
    <EntryPage language>
      <h1 className={styles.title}>{tr('登录')}</h1>
      {login.isError && <ErrorBanner>{errorMessage(login.error)}</ErrorBanner>}
      {gone ? (
        <Button variant="primary" size="lg" onClick={() => void navigate({ to: '/login', replace: true })}>
          {tr('返回登录')}
        </Button>
      ) : (
        <Button
          variant="primary"
          size="lg"
          pending={login.isPending}
          onClick={() => login.mutate({ body: { token } })}
        >
          {tr('登录')}
        </Button>
      )}
    </EntryPage>
  );
}
