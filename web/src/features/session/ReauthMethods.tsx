import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useLocation, useNavigate } from '@tanstack/react-router';
import { KeyRound } from 'lucide-react';
import { ApiError } from '@/api/client';
import { getMeOptions, logoutMutation, startSsoReauthMutation } from '@/api/gen/@tanstack/react-query.gen';
import { reauth, startPasskeyReauth } from '@/api/gen/sdk.gen';
import { browser, resetSessionCache } from '@/features/entry/auth';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { answerWithPasskey } from '@/lib/passkey';
import { Button } from '@/ui';
import { IdpIcon } from './IdpIcon';
import { useLockedOut } from './lockout';
import styles from './ReauthMethods.module.css';

/** Confirms the identity with a bound Passkey: the server's challenge, the browser's answer. */
async function reauthWithPasskey() {
  const { data } = await startPasskeyReauth({ throwOnError: true });
  const passkey = await answerWithPasskey(data.options);
  await reauth({ body: { passkey }, throwOnError: true });
}

/**
 * The other ways to pass 重新验证身份: a bound Passkey, or an identity provider
 * the user has bound. The provider round trip leaves the page and comes back
 * to it; the waiting action is then started again. Whoever has no way at all,
 * as after a login through a mailed link, logs in again.
 */
export function OtherReauthMethods({
  divider,
  onVerified,
}: {
  /** Show 或 above the buttons, under a password or code field. */
  divider: boolean;
  onVerified: () => Promise<void> | void;
}) {
  const { data: me } = useQuery(getMeOptions());
  const qc = useQueryClient();
  const navigate = useNavigate();
  const href = useLocation({ select: (l) => l.href });
  const lockedOut = useLockedOut();
  const withPasskey = useMutation({
    mutationFn: async () => {
      await reauthWithPasskey();
      await onVerified();
    },
    // Too many failures end this login; the login page says why.
    onError: lockedOut,
  });
  const withIdp = useMutation({
    ...startSsoReauthMutation(),
    onSuccess: (res) => browser.assign(res.authorization_url),
  });

  const logout = useMutation({
    ...logoutMutation(),
    onSettled: async () => {
      await navigate({ to: '/login', search: { redirect: href } });
      resetSessionCache(qc);
    },
  });

  if (!me) return null;
  const { passkey_enabled: passkey, identities, has_password, totp_enabled } = me.user;
  if (!passkey && identities.length === 0) {
    if (has_password || totp_enabled) return null;
    return (
      <Button variant="primary" size="lg" pending={logout.isPending} onClick={() => logout.mutate({})}>
        {tr('重新登录')}
      </Button>
    );
  }
  const err = withPasskey.error ?? withIdp.error;
  // A refused Passkey comes back as wrong credentials, like a wrong password.
  const message =
    err instanceof ApiError && err.code === 'invalid_credentials'
      ? messageFor('invalid_passkey')
      : errorMessage(err);
  return (
    <>
      {divider && <div className={styles.or}>{tr('或')}</div>}
      {err && (
        <p role="alert" className={styles.error}>
          {message}
        </p>
      )}
      {passkey && (
        <Button
          variant="secondary"
          size="lg"
          icon={<KeyRound size={15} strokeWidth={2.2} aria-hidden />}
          pending={withPasskey.isPending}
          onClick={() => {
            withIdp.reset();
            withPasskey.mutate();
          }}
        >
          {tr('使用 Passkey 验证')}
        </Button>
      )}
      {identities.map((idp) => (
        <Button
          key={idp.id}
          variant="secondary"
          size="lg"
          icon={<IdpIcon name={idp.name} />}
          pending={(withIdp.isPending || withIdp.isSuccess) && withIdp.variables.body.provider === idp.id}
          disabled={withIdp.isPending || withIdp.isSuccess}
          onClick={() => {
            withPasskey.reset();
            withIdp.mutate({ body: { provider: idp.id, redirect: href } });
          }}
        >
          {tr('通过 {name} 验证', { name: idp.name })}
        </Button>
      ))}
    </>
  );
}
