import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { KeyRound, LockKeyhole, Mail } from 'lucide-react';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  getMetaOptions,
  listLoginProvidersOptions,
  loginMutation,
  sendLoginLinkMutation,
  startSsoLoginMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { loginPasskeyOnly, startPasskeyOnlyLogin } from '@/api/gen/sdk.gen';
import { IdpIcon } from '@/features/session/IdpIcon';
import { tr } from '@/i18n';
import { EMAIL_MAX, isEmail } from '@/lib/email';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { answerWithPasskey } from '@/lib/passkey';
import { Button, Field, Input } from '@/ui';
import { browser, useEnter } from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

/** The form in view; the other ways are buttons below it. */
type Form = 'password' | 'email';

export function LoginPage({
  redirect,
  locked,
}: {
  redirect?: string;
  /** The previous login ended because 重新验证身份 failed too often. */
  locked?: boolean;
}) {
  const navigate = useNavigate();
  const enter = useEnter();
  const { data: ways } = useQuery(listLoginProvidersOptions());
  const { data: meta } = useQuery(getMetaOptions());
  const [chosen, setChosen] = useState<Form>();
  const [mailedTo, setMailedTo] = useState<string>();
  const [tried, setTried] = useState(false);

  // The provider's page takes over; the console comes back at /auth/oidc/callback.
  const sso = useMutation({
    ...startSsoLoginMutation(),
    onSuccess: (res) => browser.assign(res.authorization_url),
  });
  const passkey = useMutation({
    mutationFn: async () => {
      const { data } = await startPasskeyOnlyLogin({ throwOnError: true });
      const credential = await answerWithPasskey(data.options);
      await loginPasskeyOnly({ body: { credential }, throwOnError: true });
    },
    onSuccess: () => enter(null, redirect),
  });
  const leaving = sso.isPending || sso.isSuccess;
  const busy = leaving || passkey.isPending;

  if (mailedTo !== undefined)
    return (
      <EntryPage>
        <div className={styles.heading}>
          <h1 className={styles.title}>{tr('查看邮箱')}</h1>
          <span className={styles.subtitle}>
            {tr('如果 {email} 属于某个账号，登录链接已发送到该邮箱，15 分钟内有效', { email: mailedTo })}
          </span>
        </div>
        <div className={styles.links}>
          <Button size="sm" onClick={() => setMailedTo(undefined)}>
            {tr('返回登录')}
          </Button>
        </div>
      </EntryPage>
    );

  const password = ways?.password !== false;
  const mail = Boolean(ways?.email_link);
  const form = chosen ?? (password ? 'password' : mail ? 'email' : undefined);
  const others = {
    passkey: Boolean(ways?.passkey_login),
    idps: ways?.providers ?? [],
    email: mail && form !== 'email',
    password: password && form !== 'password',
  };
  const anyOther = others.passkey || others.idps.length > 0 || others.email || others.password;
  const choose = (next: Form) => {
    sso.reset();
    passkey.reset();
    setChosen(next);
  };
  const failure = sso.error ?? passkey.error;
  // One banner at a time: that of the latest attempt.
  const formProps = {
    redirect,
    quiet: Boolean(failure),
    onTry: () => {
      sso.reset();
      passkey.reset();
      setTried(true);
    },
  };

  return (
    <EntryPage language>
      <h1 className={styles.title}>{tr('登录')}</h1>
      {failure ? (
        <ErrorBanner>{errorMessage(failure)}</ErrorBanner>
      ) : (
        locked && !tried && <ErrorBanner>{messageFor('account_locked')}</ErrorBanner>
      )}
      {form === 'password' && <PasswordLogin {...formProps} />}
      {form === 'email' && <EmailLogin {...formProps} onSent={setMailedTo} />}
      {anyOther && (
        <>
          {form && <div className={styles.divider}>{tr('或')}</div>}
          <div className={styles.stack}>
            {others.passkey && (
              <Button
                variant="secondary"
                size="lg"
                icon={<KeyRound size={15} strokeWidth={2.2} aria-hidden />}
                pending={passkey.isPending}
                disabled={busy}
                onClick={() => {
                  sso.reset();
                  passkey.mutate();
                }}
              >
                {tr('使用 {name} 登录', { name: 'Passkey' })}
              </Button>
            )}
            {others.idps.map((p) => (
              <Button
                key={p.id}
                variant="secondary"
                size="lg"
                icon={<IdpIcon name={p.name} />}
                pending={leaving && sso.variables?.path.provider === p.id}
                disabled={busy}
                onClick={() => {
                  passkey.reset();
                  sso.mutate({ path: { provider: p.id }, body: { redirect } });
                }}
              >
                {tr('使用 {name} 登录', { name: p.name })}
              </Button>
            ))}
            {others.email && (
              <Button
                variant="secondary"
                size="lg"
                icon={<Mail size={15} strokeWidth={2.2} aria-hidden />}
                disabled={busy}
                onClick={() => choose('email')}
              >
                {tr('使用邮件链接登录')}
              </Button>
            )}
            {others.password && (
              <Button
                variant="secondary"
                size="lg"
                icon={<LockKeyhole size={15} strokeWidth={2.2} aria-hidden />}
                disabled={busy}
                onClick={() => choose('password')}
              >
                {tr('使用密码登录')}
              </Button>
            )}
          </div>
        </>
      )}
      {(meta?.registration || !password) && (
        <div className={styles.links}>
          {meta?.registration && (
            <Button size="sm" onClick={() => void navigate({ to: '/register' })}>
              {tr('注册账号')}
            </Button>
          )}
          {/* Passwords are off for everyone else; without this an administrator could be locked out. */}
          {!password && form !== 'password' && (
            <Button size="sm" onClick={() => choose('password')}>
              {tr('实例管理员登录')}
            </Button>
          )}
        </div>
      )}
    </EntryPage>
  );
}

const passwordSchema = z.object({
  username: z.string().trim().min(1, tr('用户名或邮箱不能为空')),
  password: z.string().min(1, tr('密码不能为空')),
});

const FIELDS = ['body.username', 'body.password'];

/** Whether a failed request is about the whole form rather than one field. */
function isFormError(err: unknown): boolean {
  return !(err instanceof ApiError && err.fields.some((f) => FIELDS.includes(f.location)));
}

interface FormProps {
  redirect?: string;
  /** Another way to log in has just failed; its banner shows instead of the form's. */
  quiet: boolean;
  /** The form is being sent. */
  onTry: () => void;
}

function PasswordLogin({ redirect, quiet, onTry }: FormProps) {
  const enter = useEnter();
  const {
    register,
    handleSubmit,
    setFocus,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(passwordSchema),
    defaultValues: { username: '', password: '' },
  });
  const login = useMutation({
    ...loginMutation(),
    onSuccess: (res, { body }) => enter({ ...res, username: body.username }, redirect),
    // Ready to type over: the password is what is wrong most often.
    onError: () => setFocus('password', { shouldSelect: true }),
  });

  return (
    <form
      className={styles.form}
      onSubmit={handleSubmit((v) => {
        onTry();
        login.mutate({ body: v });
      })}
      noValidate
    >
      {!quiet && login.isError && isFormError(login.error) && (
        <ErrorBanner>{errorMessage(login.error)}</ErrorBanner>
      )}
      <Field
        label={tr('用户名或邮箱')}
        error={errors.username?.message ?? fieldMessage(login.error, 'body.username')}
      >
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
      <Field
        label={tr('密码')}
        error={errors.password?.message ?? fieldMessage(login.error, 'body.password')}
      >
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
  );
}

const emailSchema = z.object({
  email: z
    .string()
    .trim()
    .min(1, tr('邮箱不能为空'))
    .max(EMAIL_MAX, tr('邮箱最多 {max} 个字符', { max: EMAIL_MAX }))
    .refine(isEmail, tr('邮箱格式不正确')),
});

/** Asks for an email and mails the link that logs in. */
function EmailLogin({ redirect, quiet, onTry, onSent }: FormProps & { onSent: (email: string) => void }) {
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm({ resolver: zodResolver(emailSchema), defaultValues: { email: '' } });
  const send = useMutation({ ...sendLoginLinkMutation(), onSuccess: (_, { body }) => onSent(body.email) });
  const emailError = fieldMessage(send.error, 'body.email');

  return (
    <form
      className={styles.form}
      onSubmit={handleSubmit((v) => {
        onTry();
        send.mutate({ body: { email: v.email, redirect } });
      })}
      noValidate
    >
      {!quiet && send.isError && !emailError && <ErrorBanner>{errorMessage(send.error)}</ErrorBanner>}
      <Field label={tr('邮箱')} error={errors.email?.message ?? emailError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            type="email"
            autoComplete="email"
            spellCheck={false}
            autoFocus
            aria-describedby={describedBy}
            invalid={invalid}
            {...register('email')}
          />
        )}
      </Field>
      <Button type="submit" variant="primary" size="lg" className={styles.submit} pending={send.isPending}>
        {tr('发送登录链接')}
      </Button>
    </form>
  );
}
