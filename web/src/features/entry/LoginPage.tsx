import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  getMetaOptions,
  listLoginProvidersOptions,
  loginMutation,
  startSsoLoginMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { IdpIcon } from '@/features/session/IdpIcon';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { Button, Field, Input } from '@/ui';
import { browser, redirectSearch, rememberPendingLogin, resetSessionCache } from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

const schema = z.object({
  username: z.string().trim().min(1, tr('账号不能为空')),
  password: z.string().min(1, tr('密码不能为空')),
});

const FIELDS = ['body.username', 'body.password'];

/** Whether a failed request is about the whole form rather than one field. */
function isFormError(err: unknown): boolean {
  return !(err instanceof ApiError && err.fields.some((f) => FIELDS.includes(f.location)));
}

export function LoginPage({
  redirect,
  locked,
}: {
  redirect?: string;
  /** The previous login ended because 重新验证身份 failed too often. */
  locked?: boolean;
}) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { data: providers } = useQuery(listLoginProvidersOptions());
  const {
    register,
    handleSubmit,
    setFocus,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(schema),
    defaultValues: { username: '', password: '' },
  });

  const login = useMutation({
    ...loginMutation(),
    onSuccess: async (res, { body }) => {
      if (res.mfa_required) {
        rememberPendingLogin(body.username, res.mfa_methods);
        await navigate({ to: '/login/verify', search: redirectSearch(redirect) });
        return;
      }
      resetSessionCache(qc);
      await navigate({ href: redirect ?? '/' });
    },
    // Ready to type over: the password is what is wrong most often.
    onError: () => setFocus('password', { shouldSelect: true }),
  });

  const onSubmit = handleSubmit((v) => login.mutate({ body: v }));

  // The provider's page takes over; the console comes back at /auth/oidc/callback.
  const sso = useMutation({
    ...startSsoLoginMutation(),
    onSuccess: (res) => browser.assign(res.authorization_url),
  });
  const ssoBusy = sso.isPending || sso.isSuccess;

  const { data: meta } = useQuery(getMetaOptions());
  const showPassword = providers?.password !== false;
  const idps = providers?.providers ?? [];

  return (
    <EntryPage language>
      <h1 className={styles.title}>{tr('登录')}</h1>
      {locked && !login.isError && !sso.isError && <ErrorBanner>{messageFor('account_locked')}</ErrorBanner>}
      {showPassword && (
        <form className={styles.form} onSubmit={onSubmit} noValidate>
          {login.isError && isFormError(login.error) && (
            <ErrorBanner>{errorMessage(login.error)}</ErrorBanner>
          )}
          {sso.isError && <ErrorBanner>{errorMessage(sso.error)}</ErrorBanner>}
          <Field
            label={tr('账号||login')}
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
          <Button
            type="submit"
            variant="primary"
            size="lg"
            className={styles.submit}
            pending={login.isPending}
          >
            {tr('登录')}
          </Button>
        </form>
      )}
      {idps.length > 0 && (
        <>
          {showPassword ? (
            <div className={styles.divider}>{tr('或')}</div>
          ) : (
            sso.isError && <ErrorBanner>{errorMessage(sso.error)}</ErrorBanner>
          )}
          <div className={styles.stack}>
            {idps.map((p) => (
              <Button
                key={p.id}
                variant="secondary"
                size="lg"
                icon={<IdpIcon name={p.name} />}
                pending={ssoBusy && sso.variables?.path.provider === p.id}
                disabled={ssoBusy}
                onClick={() => sso.mutate({ path: { provider: p.id }, body: { redirect } })}
              >
                {tr('使用 {name} 登录', { name: p.name })}
              </Button>
            ))}
          </div>
        </>
      )}
      {meta?.registration && (
        <div className={styles.links}>
          <Button size="sm" onClick={() => void navigate({ to: '/register' })}>
            {tr('注册账号')}
          </Button>
        </div>
      )}
    </EntryPage>
  );
}
