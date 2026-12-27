import { useMutation, useQuery } from '@tanstack/react-query';
import { type FormEvent, useState } from 'react';
import { ApiError } from '@/api/client';
import { getMeOptions, reauthMutation } from '@/api/gen/@tanstack/react-query.gen';
import { useLockedOut } from '@/features/session/lockout';
import { OtherReauthMethods } from '@/features/session/ReauthMethods';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { Button, CancelButton, Dialog, Field, Input } from '@/ui';
import styles from './Profile.module.css';

/**
 * 重新验证身份: asks for the password (or an authenticator code when the
 * account has no password), or a Passkey, before an action the server guards.
 */
export function ReauthDialog({
  open,
  onOpenChange,
  description,
  onVerified,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Which action waits for the verification. */
  description: string;
  onVerified: () => void;
}) {
  const { data: me } = useQuery(getMeOptions());
  const user = me?.user;
  const usePassword = user?.has_password !== false;
  // Users of an identity provider without TOTP confirm through Passkey or the provider only.
  const useSecret = usePassword || Boolean(user?.totp_enabled);
  const [secret, setSecret] = useState('');
  const lockedOut = useLockedOut();
  const reauth = useMutation({
    ...reauthMutation(),
    onSuccess: () => {
      setSecret('');
      onVerified();
    },
    // Too many failures end this login; the login page says why.
    onError: lockedOut,
  });

  const close = () => {
    setSecret('');
    reauth.reset();
    onOpenChange(false);
  };

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    if (!secret) return;
    reauth.mutate({ body: usePassword ? { password: secret } : { code: secret } });
  };

  const err = reauth.error;
  const wrong =
    err instanceof ApiError && (err.code === 'invalid_credentials' || err.code === 'invalid_mfa_code');
  const fieldError = wrong ? (usePassword ? tr('密码不正确') : messageFor('invalid_mfa_code')) : undefined;
  const formError = err && !wrong ? errorMessage(err) : undefined;
  const name = user?.display_name || user?.username || '';

  return (
    <Dialog
      dirty={false}
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={tr('重新验证身份')}
      width={420}
      onSubmit={submit}
      actions={<CancelButton onClick={close} />}
    >
      <div className={styles.reauth}>
        <p className={styles.reauthText}>{description}</p>
        <div className={styles.reauthUser}>
          <span className={styles.avatarSm} aria-hidden>
            {(name || '?').slice(0, 1).toUpperCase()}
          </span>
          <span>{user?.username}</span>
        </div>
        {formError && (
          <p role="alert" className={styles.formError}>
            {formError}
          </p>
        )}
        {useSecret && (
          <Field label={usePassword ? tr('密码') : tr('验证码')} error={fieldError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                type={usePassword ? 'password' : 'text'}
                mono={!usePassword}
                inputMode={usePassword ? undefined : 'numeric'}
                autoComplete={usePassword ? 'current-password' : 'one-time-code'}
                autoFocus
                aria-describedby={describedBy}
                invalid={invalid}
                value={secret}
                onChange={(e) => {
                  setSecret(e.target.value);
                  reauth.reset();
                }}
              />
            )}
          </Field>
        )}
        {useSecret && (
          <Button type="submit" variant="primary" size="lg" pending={reauth.isPending} disabled={!secret}>
            {tr('验证')}
          </Button>
        )}
        {open && <OtherReauthMethods divider={useSecret} onVerified={onVerified} />}
      </div>
    </Dialog>
  );
}
