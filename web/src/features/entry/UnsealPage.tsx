import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { type FormEvent, useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  getMetaQueryKey,
  getUnsealStatusOptions,
  getUnsealStatusQueryKey,
  resetUnsealMutation,
  unsealLoginMutation,
  unsealMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { UnsealStatus } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { Button, Field, Input } from '@/ui';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

type Mode = 'key' | 'share';

/** Codes shown under the field rather than above the form. */
const FIELD_CODES = ['invalid_root_key', 'invalid_share', 'share_duplicate', 'share_other_set'];

function fieldCode(err: unknown): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  return err.fields.map((f) => f.code).find((c) => FIELD_CODES.includes(c));
}

const loginSchema = z.object({
  username: z.string().trim().min(1, tr('账号不能为空')),
  password: z.string().min(1, tr('密码不能为空')),
});

/**
 * The instance administrator signs in with the password alone: second
 * factors cannot be checked while the server is sealed.
 */
function UnsealLogin({ onDone }: { onDone: (s: UnsealStatus) => void }) {
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm({ resolver: zodResolver(loginSchema), defaultValues: { username: '', password: '' } });
  const login = useMutation({ ...unsealLoginMutation(), onSuccess: onDone });
  const failed =
    login.error instanceof ApiError && login.error.code === 'invalid_credentials'
      ? tr('账号或密码不正确，或账号不是实例管理员')
      : login.isError
        ? errorMessage(login.error)
        : undefined;

  return (
    <EntryPage language>
      <div className={styles.heading}>
        <h1 className={styles.title}>{tr('解封')}</h1>
        <span className={styles.subtitle}>
          {tr('服务端处于封存状态。实例管理员登录后输入根密钥或分片。')}
        </span>
      </div>
      <form className={styles.form} onSubmit={handleSubmit((v) => login.mutate({ body: v }))} noValidate>
        {failed && <ErrorBanner>{failed}</ErrorBanner>}
        <Field label={tr('账号||login')} error={errors.username?.message}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoComplete="username"
              autoCapitalize="off"
              spellCheck={false}
              aria-describedby={describedBy}
              invalid={invalid}
              {...register('username')}
            />
          )}
        </Field>
        <Field label={tr('密码')} error={errors.password?.message}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              type="password"
              autoComplete="current-password"
              aria-describedby={describedBy}
              invalid={invalid}
              {...register('password')}
            />
          )}
        </Field>
        <Button type="submit" variant="primary" size="lg" className={styles.submit} pending={login.isPending}>
          {tr('登录')}
        </Button>
      </form>
    </EntryPage>
  );
}

/**
 * 解封: the root key, or the shares of it, while the server is sealed. An
 * instance administrator signs in with the password first.
 */
export function UnsealPage() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const { data: status } = useQuery(getUnsealStatusOptions());
  const [mode, setMode] = useState<Mode>('key');
  const [value, setValue] = useState('');
  const [empty, setEmpty] = useState(false);

  const done = async () => {
    qc.removeQueries({ queryKey: getMetaQueryKey() });
    await navigate({ to: '/login' });
  };
  const update = (s: UnsealStatus) => {
    qc.setQueryData(getUnsealStatusQueryKey(), s);
    if (!s.sealed) void done();
  };
  const unseal = useMutation({
    ...unsealMutation(),
    onSuccess: (s) => {
      setValue('');
      update(s);
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code === 'not_sealed') void done();
      // Wrong shares are dropped by the server; an ended sign-in shows the login again.
      void qc.invalidateQueries({ queryKey: getUnsealStatusQueryKey() });
    },
  });
  const reset = useMutation({
    ...resetUnsealMutation(),
    onSuccess: update,
    onError: () => void qc.invalidateQueries({ queryKey: getUnsealStatusQueryKey() }),
  });

  const threshold = status?.threshold ?? 0;
  const provided = status?.provided ?? 0;
  // Shares handed out before a custody switch still unseal, so shares can be
  // entered even while the root key is kept whole.
  const shares = mode === 'share';
  const code = fieldCode(unseal.error);
  const fieldError = empty
    ? shares
      ? tr('分片不能为空')
      : tr('根密钥不能为空')
    : code
      ? messageFor(code)
      : undefined;
  // A wrong key or wrong shares come as a field error; the form says so above.
  const wrong =
    unseal.error instanceof ApiError && unseal.error.fields.some((f) => f.code === 'wrong_root_key');
  const formError = wrong
    ? messageFor('wrong_root_key')
    : unseal.isError && !code
      ? errorMessage(unseal.error)
      : undefined;

  const switchMode = (m: Mode) => {
    unseal.reset();
    setEmpty(false);
    setValue('');
    setMode(m);
  };
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!value.trim()) {
      setEmpty(true);
      return;
    }
    setEmpty(false);
    unseal.mutate({ body: shares ? { share: value.trim() } : { key: value.trim() } });
  };

  if (status?.sealed && !status.admin) return <UnsealLogin onDone={update} />;

  return (
    <EntryPage>
      <div className={styles.heading}>
        <h1 className={styles.title}>{tr('解封')}</h1>
        <span className={styles.subtitle}>
          {shares
            ? tr('服务端处于封存状态。每名实例管理员输入自己保管的分片。')
            : tr('服务端处于封存状态。输入根密钥后服务端开始提供服务。')}
        </span>
      </div>
      <form className={styles.form} onSubmit={onSubmit} noValidate>
        {formError && <ErrorBanner>{formError}</ErrorBanner>}
        {shares && threshold > 0 && (
          <p className={styles.progress} aria-live="polite">
            {tr('已输入 {provided} / {threshold} 个分片', { provided, threshold })}
          </p>
        )}
        <Field label={shares ? tr('分片') : tr('根密钥')} error={fieldError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              type="password"
              autoComplete="off"
              spellCheck={false}
              aria-describedby={describedBy}
              invalid={invalid}
              value={value}
              onChange={(e) => {
                setValue(e.target.value);
                if (empty) setEmpty(false);
              }}
            />
          )}
        </Field>
        <Button
          type="submit"
          variant="primary"
          size="lg"
          className={styles.submit}
          pending={unseal.isPending}
        >
          {shares ? tr('输入分片') : tr('解封')}
        </Button>
        <div className={styles.links}>
          <Button variant="link" size="sm" onClick={() => switchMode(shares ? 'key' : 'share')}>
            {shares ? tr('改为输入完整根密钥') : tr('改为输入根密钥分片')}
          </Button>
          {shares && provided > 0 && (
            <Button variant="link" size="sm" pending={reset.isPending} onClick={() => reset.mutate({})}>
              {tr('清除已输入的分片')}
            </Button>
          )}
        </div>
      </form>
    </EntryPage>
  );
}
