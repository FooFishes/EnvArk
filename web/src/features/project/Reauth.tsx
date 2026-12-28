import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type ReactNode, useCallback, useState } from 'react';
import { ApiError } from '@/api/client';
import { getMeOptions, reauthMutation } from '@/api/gen/@tanstack/react-query.gen';
import { useLockedOut } from '@/features/session/lockout';
import { OtherReauthMethods } from '@/features/session/ReauthMethods';
import { freshUser } from '@/features/session/recent';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { BlurText, Button, CancelButton, Dialog, Field, Input, layout } from '@/ui';
import styles from './dialogs.module.css';

interface ReauthDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The action waiting for the check: 删除项目 payment-api. */
  reason: string;
  /** Runs the waiting action again once the identity is confirmed. */
  onVerified: () => Promise<void>;
}

/** Asks for the password, an authenticator code or a Passkey again before a large deletion. */
export function ReauthDialog({ open, onOpenChange, reason, onVerified }: ReauthDialogProps) {
  const { data: me } = useQuery(getMeOptions());
  const user = me?.user;
  const canPassword = user?.has_password ?? true;
  const canCode = user?.totp_enabled ?? false;
  const [mode, setMode] = useState<'password' | 'code' | null>(
    canPassword ? 'password' : canCode ? 'code' : null,
  );
  const [secret, setSecret] = useState('');
  const [error, setError] = useState<string>();
  const [retrying, setRetrying] = useState(false);
  const verify = useMutation(reauthMutation());
  const lockedOut = useLockedOut();

  const close = (o: boolean) => {
    if (!o) {
      setSecret('');
      setError(undefined);
    }
    onOpenChange(o);
  };

  /** Runs the waiting action once the identity is confirmed. */
  const retry = async () => {
    setRetrying(true);
    try {
      await onVerified();
      setSecret('');
    } finally {
      setRetrying(false);
    }
  };

  const submit = async () => {
    if (!secret || !mode) return;
    setError(undefined);
    try {
      await verify.mutateAsync({ body: mode === 'password' ? { password: secret } : { code: secret } });
    } catch (err) {
      // Too many failures end this login; the login page says why.
      if (lockedOut(err)) return;
      if (err instanceof ApiError && (err.code === 'invalid_credentials' || err.code === 'invalid_mfa_code'))
        setError(mode === 'password' ? tr('密码不正确') : tr('验证码错误'));
      else setError(errorMessage(err));
      return;
    }
    try {
      await retry();
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const name = user?.username ?? '';
  return (
    <Dialog
      dirty={false}
      open={open}
      onOpenChange={close}
      title={tr('重新验证身份')}
      width={420}
      onSubmit={() => void submit()}
      actions={<CancelButton onClick={() => close(false)} />}
    >
      <p className={styles.lead}>{tr('距上次验证已超过 10 分钟，{reason}前需重新验证。', { reason })}</p>
      <div className={styles.who}>
        <span className={styles.avatar} aria-hidden>
          {(user?.display_name || name || '?').slice(0, 1).toUpperCase()}
        </span>
        <span className={styles.whoName}>{name}</span>
      </div>
      {mode === 'password' && (
        <Field label={tr('密码')} error={error}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              type="password"
              size="lg"
              autoComplete="current-password"
              autoFocus
              value={secret}
              invalid={invalid}
              aria-describedby={describedBy}
              onChange={(e) => setSecret(e.target.value)}
            />
          )}
        </Field>
      )}
      {mode === 'code' && (
        <Field label={tr('验证码')} error={error}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              placeholder={tr('输入验证器应用中的 6 位验证码')}
              className={styles.code}
              autoFocus
              value={secret}
              invalid={invalid}
              aria-describedby={describedBy}
              onChange={(e) => setSecret(e.target.value.replace(/\D/g, ''))}
            />
          )}
        </Field>
      )}
      {mode && (
        <Button type="submit" variant="primary" size="lg" pending={verify.isPending || retrying}>
          {tr('验证')}
        </Button>
      )}
      {canPassword && canCode && (
        <>
          <div className={styles.or}>
            <span className={layout.muted}>{tr('或')}</span>
          </div>
          <Button
            variant="secondary"
            size="lg"
            onClick={() => {
              setMode(mode === 'password' ? 'code' : 'password');
              setSecret('');
              setError(undefined);
            }}
          >
            <BlurText>{mode === 'password' ? tr('使用验证码验证') : tr('使用密码验证')}</BlurText>
          </Button>
        </>
      )}
      {open && <OtherReauthMethods divider={mode !== null && !(canPassword && canCode)} onVerified={retry} />}
    </Dialog>
  );
}

/**
 * Runs an action that may need a recent login. When the server answers
 * reauth_required, the returned dialog asks for the password and then runs
 * the action again.
 *
 * A dialog with fields opens through verifyFirst instead, which asks before
 * anything is filled in; its action still goes through guard, since the login
 * can stop being recent while the dialog is open.
 */
export function useReauth(): {
  guard: (reason: string, action: () => Promise<void>) => Promise<boolean>;
  verifyFirst: (reason: string, open: () => void) => Promise<void>;
  dialog: ReactNode;
} {
  const [pending, setPending] = useState<{ reason: string; retry: () => Promise<void> } | null>(null);
  const guard = useCallback(async (reason: string, action: () => Promise<void>) => {
    try {
      await action();
      return true;
    } catch (err) {
      if (err instanceof ApiError && err.code === 'reauth_required') {
        setPending({ reason, retry: action });
        return false;
      }
      throw err;
    }
  }, []);
  const qc = useQueryClient();
  const verifyFirst = useCallback(
    async (reason: string, open: () => void) => {
      if ((await freshUser(qc))?.reauth_required) setPending({ reason, retry: async () => open() });
      else open();
    },
    [qc],
  );
  const dialog = (
    <ReauthDialog
      open={pending !== null}
      reason={pending?.reason ?? ''}
      onOpenChange={(o) => {
        if (!o) setPending(null);
      }}
      onVerified={async () => {
        await pending?.retry();
        setPending(null);
      }}
    />
  );
  return { guard, verifyFirst, dialog };
}
