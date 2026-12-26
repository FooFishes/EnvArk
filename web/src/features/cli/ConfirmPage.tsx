import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { type FormEvent, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  allowCliLoginMutation,
  denyCliLoginMutation,
  getCliLoginRequestOptions,
  getMeOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { CliLoginRequest } from '@/api/gen/types.gen';
import { EntryPage, ErrorBanner, entryStyles } from '@/features/entry/EntryLayout';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, Field, Input } from '@/ui';
import styles from './cli.module.css';
import { normalizeCode } from './code';

/**
 * The page `envark login` opens: the device and its short code, to allow or
 * deny. Without a code, as after `envark login` on a machine with no browser,
 * it first asks for the code the terminal shows.
 */
export function ConfirmPage({ code }: { code?: string }) {
  return <EntryPage>{code ? <Request key={code} code={code} /> : <CodeForm />}</EntryPage>;
}

function Heading({ title, subtitle }: { title: string; subtitle?: string }) {
  return (
    <div className={entryStyles.heading}>
      <h1 className={entryStyles.title}>{title}</h1>
      {subtitle && <p className={entryStyles.subtitle}>{subtitle}</p>}
    </div>
  );
}

/** Asks for the short code the terminal shows. */
function CodeForm({ failure }: { failure?: string }) {
  const navigate = useNavigate();
  const [value, setValue] = useState('');
  const [error, setError] = useState<string>();

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const code = normalizeCode(value);
    if (!code) {
      setError(tr('短码为 8 位字母'));
      return;
    }
    void navigate({ to: '/cli/confirm', search: { code } });
  };

  return (
    <>
      <Heading title={tr('命令行登录')} subtitle={tr('输入终端显示的短码')} />
      {failure && <ErrorBanner>{failure}</ErrorBanner>}
      <form className={entryStyles.form} onSubmit={submit} noValidate>
        <Field label={tr('短码')} hint={tr('8 位字母，例如 WDJB-MJHT')} error={error}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoFocus
              autoComplete="off"
              autoCapitalize="characters"
              spellCheck={false}
              maxLength={20}
              className={styles.codeInput}
              aria-describedby={describedBy}
              invalid={invalid}
              value={value}
              onChange={(e) => {
                setValue(e.target.value);
                setError(undefined);
              }}
            />
          )}
        </Field>
        <Button type="submit" variant="primary" size="lg" className={entryStyles.submit}>
          {tr('继续')}
        </Button>
      </form>
    </>
  );
}

/** Codes that mean the request was answered or ran out meanwhile; reloading shows which. */
const settled = (err: unknown) =>
  err instanceof ApiError && (err.code === 'cli_code_expired' || err.code === 'cli_code_used');

function Request({ code }: { code: string }) {
  const qc = useQueryClient();
  const { data: me } = useQuery(getMeOptions());
  const options = getCliLoginRequestOptions({ path: { code } });
  const request = useQuery({ ...options, retry: false });

  const answered = (view: CliLoginRequest) => qc.setQueryData(options.queryKey, view);
  const reload = (err: unknown) => {
    if (settled(err)) void qc.invalidateQueries({ queryKey: options.queryKey });
  };
  const allow = useMutation({ ...allowCliLoginMutation(), onSuccess: answered, onError: reload });
  const deny = useMutation({ ...denyCliLoginMutation(), onSuccess: answered, onError: reload });

  if (request.isPending) {
    return (
      <>
        <Heading title={tr('命令行登录')} />
        <p className={entryStyles.subtitle} role="status">
          {tr('正在读取登录请求')}
        </p>
      </>
    );
  }
  if (request.isError) return <CodeForm failure={errorMessage(request.error)} />;

  const r = request.data;
  const device = r.device_name;
  switch (r.status) {
    case 'allowed':
      return (
        <Heading
          title={tr('已允许')}
          subtitle={tr('设备 {device} 已登录，回到终端继续操作，此页面可以关闭', { device })}
        />
      );
    case 'denied':
      return (
        <Heading
          title={tr('已拒绝')}
          subtitle={tr('设备 {device} 未登录，终端显示「登录已被拒绝」', { device })}
        />
      );
    case 'expired':
      return <Heading title={tr('短码已过期')} subtitle={tr('在终端重新执行 envark login')} />;
  }

  const failed = [allow.error, deny.error].find((e) => e && !settled(e));
  const username = me?.user.username;
  return (
    <>
      <Heading
        title={tr('允许此设备登录？')}
        subtitle={
          username
            ? tr('允许后，该设备上的 envark 以 {username} 的身份读取密钥', { username })
            : tr('允许后，该设备上的 envark 以当前账号的身份读取密钥')
        }
      />
      {failed && <ErrorBanner>{errorMessage(failed)}</ErrorBanner>}
      <dl className={entryStyles.props}>
        <dt>{tr('设备')}</dt>
        <dd className={entryStyles.mono}>{device}</dd>
        <dt>{tr('短码')}</dt>
        <dd className={styles.code}>{r.user_code}</dd>
        {username && (
          <>
            <dt>{tr('账号')}</dt>
            <dd className={entryStyles.mono}>{username}</dd>
          </>
        )}
      </dl>
      <p className={styles.hint}>{tr('核对终端显示的短码与此处一致后再允许')}</p>
      <div className={styles.actions}>
        <Button
          variant="secondary"
          size="lg"
          pending={deny.isPending}
          disabled={allow.isPending}
          onClick={() => deny.mutate({ path: { code } })}
        >
          {tr('拒绝')}
        </Button>
        <Button
          variant="primary"
          size="lg"
          pending={allow.isPending}
          disabled={deny.isPending}
          onClick={() => allow.mutate({ path: { code } })}
        >
          {tr('允许')}
        </Button>
      </div>
    </>
  );
}
