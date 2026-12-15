import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { type FormEvent, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  getMetaQueryKey,
  getUnsealStatusOptions,
  getUnsealStatusQueryKey,
  resetUnsealMutation,
  unsealMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { UnsealStatus } from '@/api/gen/types.gen';
import { errorMessage, messageFor } from '@/lib/errors';
import { Button, Field, Input } from '@/ui';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

type Mode = 'key' | 'share';

/** Codes shown under the field rather than above the form. */
const FIELD_CODES = ['invalid_root_key', 'invalid_share', 'share_duplicate', 'shares_off'];

function fieldCode(err: unknown): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  return err.fields.map((f) => f.code).find((c) => FIELD_CODES.includes(c));
}

/** 解封: the root key, or the shares of it, while the server is sealed. Needs no login. */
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
      // Wrong shares are dropped by the server.
      void qc.invalidateQueries({ queryKey: getUnsealStatusQueryKey() });
    },
  });
  const reset = useMutation({ ...resetUnsealMutation(), onSuccess: update });

  const threshold = status?.threshold ?? 0;
  const provided = status?.provided ?? 0;
  const shares = mode === 'share' && threshold > 0;
  const code = fieldCode(unseal.error);
  const fieldError = empty
    ? shares
      ? '分片不能为空'
      : '根密钥不能为空'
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

  return (
    <EntryPage>
      <div className={styles.heading}>
        <h1 className={styles.title}>解封</h1>
        <span className={styles.subtitle}>
          {shares
            ? '服务端处于封存状态。每名实例管理员输入自己保管的分片。'
            : '服务端处于封存状态。输入根密钥后服务端开始提供服务。'}
        </span>
      </div>
      <form className={styles.form} onSubmit={onSubmit} noValidate>
        {formError && <ErrorBanner>{formError}</ErrorBanner>}
        {shares && (
          <p className={styles.progress} aria-live="polite">
            已输入 {provided} / {threshold} 个分片
          </p>
        )}
        <Field label={shares ? '分片' : '根密钥'} error={fieldError}>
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
          {shares ? '输入分片' : '解封'}
        </Button>
        {threshold > 0 && (
          <div className={styles.links}>
            <Button variant="link" size="sm" onClick={() => switchMode(shares ? 'key' : 'share')}>
              {shares ? '改为输入完整根密钥' : '改为输入根密钥分片'}
            </Button>
            {shares && provided > 0 && (
              <Button variant="link" size="sm" pending={reset.isPending} onClick={() => reset.mutate({})}>
                清除已输入的分片
              </Button>
            )}
          </div>
        )}
      </form>
    </EntryPage>
  );
}
