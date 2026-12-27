import { OTPField } from '@base-ui/react/otp-field';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { KeyRound } from 'lucide-react';
import { type FormEvent, useEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { loginTotpMutation } from '@/api/gen/@tanstack/react-query.gen';
import { loginPasskey, startPasskeyLogin } from '@/api/gen/sdk.gen';
import { isLockedOut } from '@/features/session/lockout';
import { tr, trNode } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { answerWithPasskey } from '@/lib/passkey';
import { Button, Field, FilterChip } from '@/ui';
import {
  clearPendingLogin,
  type MfaMethod,
  pendingLogin,
  pendingMethods,
  redirectSearch,
  resetSessionCache,
} from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

const LENGTH = 6;
/** Slot numbers, counted from 1. */
const SLOTS = Array.from({ length: LENGTH }, (_, i) => i + 1);

const METHOD_LABELS: Record<MfaMethod, string> = { totp: tr('TOTP 验证码'), passkey: 'Passkey' };

/** The second login step: a code from the authenticator app, or a Passkey. */
export function VerifyPage({ redirect }: { redirect?: string }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [username] = useState(pendingLogin);
  const [methods] = useState(pendingMethods);
  const [method, setMethod] = useState<MfaMethod>(methods[0] ?? 'totp');
  const [code, setCode] = useState('');
  const first = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (method === 'totp') first.current?.focus();
  }, [method]);

  const backToLogin = () => navigate({ to: '/login', search: redirectSearch(redirect) });

  const done = async () => {
    clearPendingLogin();
    resetSessionCache(qc);
    await navigate({ href: redirect ?? '/' });
  };

  /** The first step expired or never happened. */
  const expired = (err: unknown) => err instanceof ApiError && err.status === 401;
  /** The wrong answer that reached the limit ended the login: the login page says why. */
  const lockedOut = (err: unknown) => {
    if (!isLockedOut(err)) return false;
    clearPendingLogin();
    void navigate({ to: '/login', search: { ...redirectSearch(redirect), locked: true } });
    return true;
  };

  const verify = useMutation({
    ...loginTotpMutation(),
    onSuccess: done,
    onError: (err) => {
      if (lockedOut(err)) return;
      if (expired(err)) {
        void backToLogin();
        return;
      }
      setCode('');
      requestAnimationFrame(() => first.current?.focus());
    },
  });

  const passkey = useMutation({
    mutationFn: async () => {
      const { data } = await startPasskeyLogin({ throwOnError: true });
      const credential = await answerWithPasskey(data.options);
      await loginPasskey({ body: { credential }, throwOnError: true });
    },
    onSuccess: done,
    onError: (err) => {
      if (lockedOut(err)) return;
      if (expired(err)) void backToLogin();
    },
  });

  const submit = (value: string) => {
    if (value.length === LENGTH && !verify.isPending) verify.mutate({ body: { code: value } });
  };

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    submit(code);
  };

  const error = verify.isError
    ? (fieldMessage(verify.error, 'body.code') ?? errorMessage(verify.error))
    : undefined;

  const choose = (m: MfaMethod) => {
    setMethod(m);
    verify.reset();
    passkey.reset();
  };

  return (
    <EntryPage>
      <div className={styles.heading}>
        <h1 className={styles.title}>{tr('两步验证')}</h1>
        {username && (
          <span className={styles.subtitle}>
            {trNode('账号 {username}', { username: <span className={styles.mono}>{username}</span> })}
          </span>
        )}
      </div>
      {methods.length > 1 && (
        <fieldset className={styles.methods}>
          <legend className="sr-only">{tr('验证方式')}</legend>
          {methods.map((m) => (
            <FilterChip key={m} pressed={method === m} onClick={() => choose(m)}>
              {METHOD_LABELS[m]}
            </FilterChip>
          ))}
        </fieldset>
      )}
      {method === 'totp' ? (
        <form className={styles.form} onSubmit={onSubmit} noValidate>
          <Field label={tr('{length} 位验证码', { length: LENGTH })} error={error}>
            {({ id, describedBy, invalid }) => (
              <OTPField.Root
                id={id}
                length={LENGTH}
                value={code}
                onValueChange={setCode}
                onValueComplete={submit}
                disabled={verify.isPending}
                aria-describedby={describedBy}
                className={styles.otp}
              >
                {SLOTS.map((n) => (
                  <OTPField.Input
                    key={n}
                    ref={n === 1 ? first : undefined}
                    className={styles.slot}
                    aria-label={n === 1 ? undefined : tr('第 {n} 位', { n })}
                    aria-invalid={invalid || undefined}
                  />
                ))}
              </OTPField.Root>
            )}
          </Field>
          <Button
            type="submit"
            variant="primary"
            size="lg"
            className={styles.submit}
            pending={verify.isPending}
            disabled={code.length < LENGTH}
          >
            {tr('验证')}
          </Button>
        </form>
      ) : (
        <div className={styles.form}>
          {passkey.isError && (
            <ErrorBanner>
              {fieldMessage(passkey.error, 'body.credential') ?? errorMessage(passkey.error)}
            </ErrorBanner>
          )}
          <p className={styles.subtitle}>{tr('使用已绑定的 Passkey 完成验证。')}</p>
          <Button
            variant="primary"
            size="lg"
            className={styles.submit}
            icon={<KeyRound size={15} strokeWidth={2.2} aria-hidden />}
            pending={passkey.isPending || passkey.isSuccess}
            onClick={() => passkey.mutate()}
          >
            {tr('使用 Passkey 验证')}
          </Button>
        </div>
      )}
      <Button className={styles.center} onClick={() => void backToLogin()}>
        {tr('返回登录')}
      </Button>
    </EntryPage>
  );
}
