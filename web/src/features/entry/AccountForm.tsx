import { zodResolver } from '@hookform/resolvers/zod';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { Button, Field, Input } from '@/ui';
import { ErrorBanner, entryStyles as styles } from './EntryLayout';

const MIN_PASSWORD = 10;

const schema = z.object({
  username: z
    .string()
    .trim()
    .min(1, tr('账号不能为空'))
    .max(64, tr('用户名最多 64 个字符'))
    .regex(/^[A-Za-z0-9._-]+$/, messageFor('invalid_username')),
  password: z.string().min(MIN_PASSWORD, messageFor('password_too_short')).max(256, tr('密码最多 256 位')),
});

export type AccountValues = z.output<typeof schema>;

/** The start of an email, when it makes a valid username. */
function usernameFrom(email: string): string {
  const name = email.split('@')[0] ?? '';
  return /^[A-Za-z0-9._-]{1,64}$/.test(name) ? name : '';
}

/** Username and password of the account a person creates from a mailed link. */
export function AccountForm({
  email,
  submitLabel,
  pending,
  error,
  onSubmit,
}: {
  /** The address the link was mailed to; it becomes the account's email. */
  email: string;
  submitLabel: string;
  pending: boolean;
  error: unknown;
  onSubmit: (v: AccountValues) => void;
}) {
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(schema),
    defaultValues: { username: usernameFrom(email), password: '' },
  });
  const taken = error instanceof ApiError && error.code === 'name_taken';
  const usernameError = taken ? tr('用户名已被占用') : fieldMessage(error, 'body.username');
  const passwordError = fieldMessage(error, 'body.password');
  return (
    <form className={styles.form} onSubmit={handleSubmit(onSubmit)} noValidate>
      {Boolean(error) && !usernameError && !passwordError && <ErrorBanner>{errorMessage(error)}</ErrorBanner>}
      <Field label={tr('邮箱')}>
        {({ id }) => <Input id={id} size="lg" type="email" autoComplete="email" value={email} readOnly />}
      </Field>
      <Field
        label={tr('账号||login')}
        hint={messageFor('invalid_username')}
        error={errors.username?.message ?? usernameError}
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
        hint={tr('至少 {min} 位', { min: MIN_PASSWORD })}
        error={errors.password?.message ?? passwordError}
      >
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            type="password"
            autoComplete="new-password"
            aria-describedby={describedBy}
            invalid={invalid}
            {...register('password')}
          />
        )}
      </Field>
      <Button type="submit" variant="primary" size="lg" className={styles.submit} pending={pending}>
        {submitLabel}
      </Button>
    </form>
  );
}
