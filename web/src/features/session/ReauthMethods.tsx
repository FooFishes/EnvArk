import { useMutation, useQuery } from '@tanstack/react-query';
import { useLocation } from '@tanstack/react-router';
import { KeyRound } from 'lucide-react';
import { ApiError } from '@/api/client';
import { getMeOptions, startSsoReauthMutation } from '@/api/gen/@tanstack/react-query.gen';
import { reauth, startPasskeyReauth } from '@/api/gen/sdk.gen';
import { browser } from '@/features/entry/auth';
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

/** Whether the user can confirm their identity in a way other than a password or code. */
export function useOtherReauthMethods() {
  const { data: me } = useQuery(getMeOptions());
  return { passkey: Boolean(me?.user.passkey_enabled), idp: me?.user.idp };
}

/**
 * The other ways to pass 重新验证身份: a bound Passkey, or the identity
 * provider an SSO user logs in through. The provider round trip leaves the
 * page and comes back to it; the waiting action is then started again.
 */
export function OtherReauthMethods({
  divider,
  onVerified,
}: {
  /** Show 或 above the buttons, under a password or code field. */
  divider: boolean;
  onVerified: () => Promise<void> | void;
}) {
  const { passkey, idp } = useOtherReauthMethods();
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

  if (!passkey && !idp) return null;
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
      {idp && (
        <Button
          variant="secondary"
          size="lg"
          icon={<IdpIcon name={idp.name} />}
          pending={withIdp.isPending || withIdp.isSuccess}
          onClick={() => {
            withPasskey.reset();
            withIdp.mutate({ body: { redirect: href } });
          }}
        >
          {tr('通过 {name} 验证', { name: idp.name })}
        </Button>
      )}
    </>
  );
}
