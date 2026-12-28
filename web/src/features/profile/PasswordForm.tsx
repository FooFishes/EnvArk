import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { changePasswordMutation, getMeQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { User } from '@/api/gen/types.gen';
import { freshUser } from '@/features/session/recent';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { Button, CancelButton, Dialog, Field, Input, layout, useToast } from '@/ui';
import styles from './Profile.module.css';
import { ReauthDialog } from './ReauthDialog';

const MIN_LENGTH = 10;

const schema = (needsCurrent: boolean) =>
  z
    .object({
      current: z.string().min(needsCurrent ? 1 : 0, tr('当前密码不能为空')),
      next: z.string().min(MIN_LENGTH, messageFor('password_too_short')).max(256, tr('密码最多 256 位')),
      confirm: z.string(),
    })
    .refine((v) => v.confirm === v.next, { path: ['confirm'], message: tr('两次输入的密码不一致') });

type Values = z.input<ReturnType<typeof schema>>;

const isReauth = (err: unknown) => err instanceof ApiError && err.code === 'reauth_required';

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

/**
 * The button that sets or changes the password, and its dialog: current, new
 * (at least 10 characters) and a confirmation. Without a password, and right
 * after a login through a mailed link, there is no current one to ask for.
 */
export function PasswordSetting({ user }: { user: User }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  /** What waits for a verification: the dialog, or the change it sent. */
  const [reauthing, setReauthing] = useState<'dialog' | 'change'>();
  const first = !user.has_password;
  const needsCurrent = user.current_password_required;
  const title = first ? tr('设置密码') : tr('修改密码');
  const form = useForm<Values>({
    resolver: zodResolver(schema(needsCurrent)),
    defaultValues: { current: '', next: '', confirm: '' },
  });
  const change = useMutation({
    ...changePasswordMutation(),
    onSuccess: () => {
      close();
      void qc.invalidateQueries({ queryKey: getMeQueryKey() });
      toast(first ? tr('已设置密码') : tr('已修改密码'));
    },
    onError: (err) => setReauthing(isReauth(err) ? 'change' : undefined),
  });

  // Nobody fills in a form to be asked who they are only then. Whoever types
  // the current password proves it with that.
  async function start() {
    const now = await freshUser(qc);
    setReauthing(now?.reauth_required && !now.current_password_required ? 'dialog' : undefined);
    setOpen(true);
  }

  function close() {
    setOpen(false);
    setReauthing(undefined);
    form.reset();
    change.reset();
  }

  const err = change.error;
  const errors = form.formState.errors;
  const currentError = errors.current?.message ?? serverFieldError(err, 'body.current');
  const nextError = errors.next?.message ?? serverFieldError(err, 'body.new');
  const formError = err && !isReauth(err) && !currentError && !nextError ? errorMessage(err) : undefined;

  const submit = form.handleSubmit((v) =>
    change.mutate({ body: { current: needsCurrent ? v.current : undefined, new: v.next } }),
  );

  return (
    <>
      <Button
        size="sm"
        className={first ? styles.bind : undefined}
        aria-label={title}
        onClick={() => void start()}
      >
        {first ? tr('设置') : tr('修改')}
      </Button>
      <Dialog
        open={open && !reauthing}
        onOpenChange={(o) => (o ? setOpen(true) : close())}
        title={title}
        width={420}
        onSubmit={() => void submit()}
        actions={
          <>
            <CancelButton onClick={close} />
            <Button type="submit" variant="primary" size="lg" pending={change.isPending}>
              {tr('保存')}
            </Button>
          </>
        }
      >
        <div className={styles.form}>
          {formError && (
            <p role="alert" className={layout.errorText}>
              {formError}
            </p>
          )}
          {needsCurrent && (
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
          )}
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
        </div>
      </Dialog>
      <ReauthDialog
        open={reauthing !== undefined}
        onOpenChange={(o) => {
          if (!o) close();
        }}
        description={tr('距上次验证已超过 10 分钟，修改登录方式前需重新验证')}
        onVerified={() => (reauthing === 'change' ? void submit() : setReauthing(undefined))}
      />
    </>
  );
}
