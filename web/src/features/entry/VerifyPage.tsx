import { OTPField } from '@base-ui/react/otp-field';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { type FormEvent, useEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { loginTotpMutation } from '@/api/gen/@tanstack/react-query.gen';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { Button, Field } from '@/ui';
import { clearPendingLogin, pendingLogin, redirectSearch, resetSessionCache } from './auth';
import { EntryPage, entryStyles as styles } from './EntryLayout';

const LENGTH = 6;
/** Slot numbers, counted from 1. */
const SLOTS = Array.from({ length: LENGTH }, (_, i) => i + 1);

/** The second login step: the code from the user's authenticator app. */
export function VerifyPage({ redirect }: { redirect?: string }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [username] = useState(pendingLogin);
  const [code, setCode] = useState('');
  const first = useRef<HTMLInputElement>(null);

  useEffect(() => first.current?.focus(), []);

  const backToLogin = () => navigate({ to: '/login', search: redirectSearch(redirect) });

  const verify = useMutation({
    ...loginTotpMutation(),
    onSuccess: async () => {
      clearPendingLogin();
      resetSessionCache(qc);
      await navigate({ href: redirect ?? '/' });
    },
    onError: (err) => {
      // The password step expired or never happened.
      if (err instanceof ApiError && err.status === 401) {
        void backToLogin();
        return;
      }
      setCode('');
      requestAnimationFrame(() => first.current?.focus());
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

  return (
    <EntryPage>
      <div className={styles.heading}>
        <h1 className={styles.title}>两步验证</h1>
        {username && (
          <span className={styles.subtitle}>
            账号 <span className={styles.mono}>{username}</span>
          </span>
        )}
      </div>
      <form className={styles.form} onSubmit={onSubmit} noValidate>
        <Field label={`${LENGTH} 位验证码`} error={error}>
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
                  aria-label={n === 1 ? undefined : `第 ${n} 位`}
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
          验证
        </Button>
      </form>
      <Button className={styles.center} onClick={() => void backToLogin()}>
        返回登录
      </Button>
    </EntryPage>
  );
}
