import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { PencilLine } from 'lucide-react';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { changeEmailMutation, getMeOptions, getMeQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { optionalEmail } from '@/lib/email';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import { Button, CancelButton, Dialog, Field, Input, layout, useToast } from '@/ui';
import styles from './Profile.module.css';
import { ReauthDialog } from './ReauthDialog';

const schema = z.object({ email: optionalEmail() });

type Values = z.input<typeof schema>;

const isReauth = (err: unknown) => err instanceof ApiError && err.code === 'reauth_required';

/**
 * 邮箱 in 个人设置: the address and a pencil that edits it. The server wants the
 * identity confirmed first; the change then runs again. Users of an identity
 * provider see the address only.
 */
export function EmailSetting() {
  const qc = useQueryClient();
  const toast = useToast();
  const { data: me } = useQuery(getMeOptions());
  const current = me?.user.email ?? '';
  const canEdit = me !== undefined && !me.user.idp;
  const [editing, setEditing] = useState(false);
  const [reauthing, setReauthing] = useState(false);
  const form = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { email: '' } });

  const change = useMutation({
    ...changeEmailMutation(),
    onSuccess: (_, { body }) => {
      close();
      void qc.invalidateQueries({ queryKey: getMeQueryKey() });
      toast(body.email ? tr('已修改邮箱') : tr('已移除邮箱'));
    },
    // The server wants a fresh verification first; ask for it, then try again.
    // Other failures show in the form, also after a verification.
    onError: (err) => setReauthing(isReauth(err)),
  });

  function open() {
    form.reset({ email: current });
    change.reset();
    setEditing(true);
  }

  function close() {
    setEditing(false);
    setReauthing(false);
    change.reset();
  }

  const submit = form.handleSubmit((v) => {
    if (v.email === current) return close();
    change.mutate({ body: { email: v.email } });
  });

  const err = change.error;
  const emailError = form.formState.errors.email?.message ?? fieldMessage(err, 'body.email');
  const formError = err && !emailError && !isReauth(err) ? errorMessage(err) : undefined;
  const title = current ? tr('修改邮箱') : tr('填写邮箱');

  return (
    <dd className={styles.withAction}>
      <span className={current ? undefined : layout.muted}>{current || EMPTY}</span>
      {canEdit && (
        <Button
          size="sm"
          className={styles.edit}
          icon={<PencilLine size={14} strokeWidth={2} aria-hidden />}
          aria-label={title}
          onClick={open}
        >
          {current ? tr('修改') : tr('填写')}
        </Button>
      )}
      <Dialog
        open={editing && !reauthing}
        onOpenChange={(o) => (o ? setEditing(true) : close())}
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
          <Field label={tr('邮箱')} hint={current ? tr('留空则移除邮箱') : undefined} error={emailError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                inputMode="email"
                autoComplete="email"
                spellCheck={false}
                autoFocus
                aria-describedby={describedBy}
                invalid={invalid}
                {...form.register('email', { onChange: () => change.reset() })}
              />
            )}
          </Field>
        </div>
      </Dialog>
      <ReauthDialog
        open={reauthing}
        onOpenChange={(o) => {
          if (!o) close();
        }}
        description={tr('距上次验证已超过 10 分钟，修改邮箱前需重新验证')}
        onVerified={() => {
          if (change.variables) change.mutate(change.variables);
        }}
      />
    </dd>
  );
}
