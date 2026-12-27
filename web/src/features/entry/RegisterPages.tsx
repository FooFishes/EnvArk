import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { completeRegistrationMutation, startRegistrationMutation } from '@/api/gen/@tanstack/react-query.gen';
import { checkRegistration } from '@/api/gen/sdk.gen';
import { tr } from '@/i18n';
import { EMAIL_MAX, isEmail } from '@/lib/email';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { Button, Field, Input } from '@/ui';
import { AccountForm } from './AccountForm';
import { resetSessionCache } from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

const schema = z.object({
  email: z
    .string()
    .trim()
    .min(1, tr('邮箱不能为空'))
    .max(EMAIL_MAX, tr('邮箱最多 {max} 个字符', { max: EMAIL_MAX }))
    .refine(isEmail, tr('邮箱格式不正确')),
});

/** 注册: asks for an email and mails the link that goes on; only while registration is open. */
export function RegisterPage({ open }: { open: boolean }) {
  const navigate = useNavigate();
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm({ resolver: zodResolver(schema), defaultValues: { email: '' } });
  const start = useMutation(startRegistrationMutation());
  const emailError = fieldMessage(start.error, 'body.email');
  const toLogin = (
    <div className={styles.links}>
      <Button size="sm" onClick={() => void navigate({ to: '/login' })}>
        {tr('返回登录')}
      </Button>
    </div>
  );

  if (!open)
    return (
      <EntryPage language>
        <div className={styles.heading}>
          <h1 className={styles.title}>{tr('未开放注册')}</h1>
          <span className={styles.subtitle}>{tr('只能通过组织的邀请邮件创建账号')}</span>
        </div>
        {toLogin}
      </EntryPage>
    );
  if (start.isSuccess)
    return (
      <EntryPage>
        <div className={styles.heading}>
          <h1 className={styles.title}>{tr('查看邮箱')}</h1>
          <span className={styles.subtitle}>
            {tr('注册链接已发送到 {email}，24 小时内有效', { email: start.variables.body.email })}
          </span>
        </div>
        {toLogin}
      </EntryPage>
    );
  return (
    <EntryPage language>
      <h1 className={styles.title}>{tr('注册')}</h1>
      <form
        className={styles.form}
        onSubmit={handleSubmit((v) => start.mutate({ body: { email: v.email } }))}
        noValidate
      >
        {start.isError && !emailError && <ErrorBanner>{errorMessage(start.error)}</ErrorBanner>}
        <Field label={tr('邮箱')} error={errors.email?.message ?? emailError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              type="email"
              autoComplete="email"
              spellCheck={false}
              aria-describedby={describedBy}
              invalid={invalid}
              {...register('email')}
            />
          )}
        </Field>
        <Button type="submit" variant="primary" size="lg" className={styles.submit} pending={start.isPending}>
          {tr('发送注册链接')}
        </Button>
      </form>
      {toLogin}
    </EntryPage>
  );
}

/** The page a registration link opens: username and password, then straight in. */
export function RegisterLinkPage({ token }: { token: string }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { data, error, isPending } = useQuery({
    queryKey: ['register', token],
    queryFn: async () => (await checkRegistration({ body: { token }, throwOnError: true })).data,
    retry: false,
    staleTime: Number.POSITIVE_INFINITY,
  });
  const complete = useMutation({
    ...completeRegistrationMutation(),
    onSuccess: async () => {
      resetSessionCache(qc);
      await navigate({ to: '/' });
    },
  });
  if (isPending || error) {
    const gone = error instanceof ApiError && error.status === 404;
    return (
      <EntryPage>
        <div className={styles.heading}>
          <h1 className={styles.title}>
            {isPending ? tr('注册') : gone ? tr('链接已失效') : tr('无法打开链接')}
          </h1>
          <span className={styles.subtitle}>
            {isPending ? tr('正在打开') : gone ? tr('重新注册可以收到新的链接') : errorMessage(error)}
          </span>
        </div>
      </EntryPage>
    );
  }
  return (
    <EntryPage language>
      <h1 className={styles.title}>{tr('创建账号')}</h1>
      <AccountForm
        email={data.email}
        submitLabel={tr('创建账号')}
        pending={complete.isPending}
        error={complete.error}
        onSubmit={(v) => complete.mutate({ body: { token, ...v } })}
      />
    </EntryPage>
  );
}
