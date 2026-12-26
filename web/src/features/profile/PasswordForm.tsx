import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation } from '@tanstack/react-query';
import { useId } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { changePasswordMutation } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { Button, Field, Input, layout, useToast } from '@/ui';
import styles from './Profile.module.css';

const MIN_LENGTH = 10;

const schema = z
  .object({
    current: z.string().min(1, tr('当前密码不能为空')),
    next: z.string().min(MIN_LENGTH, messageFor('password_too_short')).max(256, tr('密码最多 256 位')),
    confirm: z.string(),
  })
  .refine((v) => v.confirm === v.next, { path: ['confirm'], message: tr('两次输入的密码不一致') });

type Values = z.input<typeof schema>;

/** The server's answer for one field, with a clearer text for a wrong current password. */
function serverFieldError(err: unknown, location: string): string | undefined {
  if (
    location === 'body.current' &&
    err instanceof ApiError &&
    err.field(location)?.code === 'invalid_credentials'
  )
    return tr('当前密码不正确');
  return fieldMessage(err, location);
}

/** 修改密码: current, new (at least 10 characters) and a confirmation. */
export function PasswordForm() {
  const headingId = useId();
  const toast = useToast();
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { current: '', next: '', confirm: '' },
  });
  const change = useMutation({
    ...changePasswordMutation(),
    onSuccess: () => {
      form.reset();
      toast(tr('已修改密码'));
    },
  });

  const err = change.error;
  const errors = form.formState.errors;
  const currentError = errors.current?.message ?? serverFieldError(err, 'body.current');
  const nextError = errors.next?.message ?? serverFieldError(err, 'body.new');
  const formError = err && !currentError && !nextError ? errorMessage(err) : undefined;

  const submit = form.handleSubmit((v) => change.mutate({ body: { current: v.current, new: v.next } }));

  return (
    <section className={styles.password} aria-labelledby={headingId}>
      <h2 id={headingId} className={styles.sectionTitle}>
        {tr('修改密码')}
      </h2>
      <form className={styles.form} onSubmit={(e) => void submit(e)} noValidate>
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Field label={tr('当前密码')} error={currentError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              type="password"
              size="lg"
              autoComplete="current-password"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('current', { onChange: () => change.reset() })}
            />
          )}
        </Field>
        <Field label={tr('新密码')} hint={tr('至少 {min} 位', { min: MIN_LENGTH })} error={nextError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              type="password"
              size="lg"
              autoComplete="new-password"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('next', { onChange: () => change.reset() })}
            />
          )}
        </Field>
        <Field label={tr('确认新密码')} error={errors.confirm?.message}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              type="password"
              size="lg"
              autoComplete="new-password"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('confirm')}
            />
          )}
        </Field>
        <div>
          <Button type="submit" variant="primary" size="lg" pending={change.isPending}>
            {tr('保存')}
          </Button>
        </div>
      </form>
    </section>
  );
}
