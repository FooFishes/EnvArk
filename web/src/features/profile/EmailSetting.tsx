import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { PencilLine } from 'lucide-react';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  confirmEmailChangeMutation,
  getMeOptions,
  getMeQueryKey,
  removeEmailMutation,
  startEmailChangeMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { optionalEmail } from '@/lib/email';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import { Button, CancelButton, Dialog, Field, Input, layout, Tag, useToast } from '@/ui';
import styles from './Profile.module.css';
import { ReauthDialog } from './ReauthDialog';

const schema = z.object({ email: optionalEmail() });

type Values = z.input<typeof schema>;

const isReauth = (err: unknown) => err instanceof ApiError && err.code === 'reauth_required';

/**
 * 邮箱 in 个人设置: the address and a pencil that edits it. The new address is
 * saved with the code mailed to it. The server wants the identity confirmed
 * first; the request then runs again. Users of an identity provider see the
 * address only.
 */
export function EmailSetting() {
  const qc = useQueryClient();
  const toast = useToast();
  const { data: me } = useQuery(getMeOptions());
  const current = me?.user.email ?? '';
  const canEdit = me !== undefined && !me.user.idp;
  const unverified = canEdit && current !== '' && !me.user.email_verified;
  const [editing, setEditing] = useState(false);
  const [reauthing, setReauthing] = useState(false);
  /** The address a code was mailed to. */
  const [mailedTo, setMailedTo] = useState<string>();
  const form = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { email: '' } });
  const removing = current !== '' && form.watch('email').trim() === '';

  // The server wants a fresh verification first; ask for it, then try again.
  // Other failures show in the form, also after a verification.
  const onError = (err: unknown) => setReauthing(isReauth(err));
  const start = useMutation({
    ...startEmailChangeMutation(),
    onSuccess: (_, { body }) => {
      setReauthing(false);
      setMailedTo(body.email);
    },
    onError,
  });
  const remove = useMutation({
    ...removeEmailMutation(),
    onSuccess: () => saved(tr('已移除邮箱')),
    onError,
  });

  function saved(message: string) {
    close();
    void qc.invalidateQueries({ queryKey: getMeQueryKey() });
    toast(message);
  }

  function reset() {
    start.reset();
    remove.reset();
  }

  function open() {
    form.reset({ email: current });
    reset();
    setMailedTo(undefined);
    setEditing(true);
  }

  function close() {
    setEditing(false);
    setReauthing(false);
    reset();
  }

  function send(email: string) {
    if (email) start.mutate({ body: { email } });
    else remove.mutate({});
  }

  const submit = form.handleSubmit(({ email }) => {
    if (email === current && !unverified) return close();
    send(email);
  });

  const err = start.error ?? remove.error;
  const emailError = form.formState.errors.email?.message ?? fieldMessage(err, 'body.email');
  const formError = err && !emailError && !isReauth(err) ? errorMessage(err) : undefined;
  const title = unverified ? tr('验证邮箱') : current ? tr('修改邮箱') : tr('填写邮箱');

  return (
    <dd className={styles.withAction}>
      <span className={current ? undefined : layout.muted}>{current || EMPTY}</span>
      {unverified && <Tag variant="outline">{tr('未验证')}</Tag>}
      {canEdit && (
        <Button
          size="sm"
          className={styles.edit}
          icon={unverified ? undefined : <PencilLine size={14} strokeWidth={2} aria-hidden />}
          aria-label={title}
          onClick={open}
        >
          {unverified ? tr('验证') : current ? tr('修改') : tr('填写')}
        </Button>
      )}
      <Dialog
        open={editing && !reauthing && mailedTo === undefined}
        onOpenChange={(o) => !o && close()}
        title={title}
        width={420}
        onSubmit={() => void submit()}
        actions={
          <>
            <CancelButton onClick={close} />
            <Button type="submit" variant="primary" size="lg" pending={start.isPending || remove.isPending}>
              {removing ? tr('移除') : tr('发送验证码')}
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
                {...form.register('email', { onChange: reset })}
              />
            )}
          </Field>
        </div>
      </Dialog>
      {editing && mailedTo !== undefined && (
        <CodeDialog
          email={mailedTo}
          title={title}
          onBack={() => {
            reset();
            setMailedTo(undefined);
          }}
          onClose={close}
          onConfirmed={() => saved(mailedTo === current ? tr('已验证邮箱') : tr('已修改邮箱'))}
        />
      )}
      <ReauthDialog
        open={reauthing}
        onOpenChange={(o) => {
          if (!o) close();
        }}
        description={tr('距上次验证已超过 10 分钟，修改邮箱前需重新验证')}
        onVerified={() => send(form.getValues('email').trim())}
      />
    </dd>
  );
}

/** Asks for the code mailed to the address; going back sends another one. */
function CodeDialog({
  email,
  title,
  onBack,
  onClose,
  onConfirmed,
}: {
  email: string;
  title: string;
  onBack: () => void;
  onClose: () => void;
  onConfirmed: () => void;
}) {
  const [code, setCode] = useState('');
  const [submitted, setSubmitted] = useState(false);
  const confirm = useMutation({ ...confirmEmailChangeMutation(), onSuccess: onConfirmed });
  const valid = /^\d{6}$/.test(code);
  const codeError =
    submitted && !valid
      ? tr('仅限 6 位数字')
      : confirm.error
        ? (fieldMessage(confirm.error, 'body.code') ?? errorMessage(confirm.error))
        : undefined;

  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      title={title}
      width={420}
      onSubmit={() => {
        setSubmitted(true);
        if (valid) confirm.mutate({ body: { code } });
      }}
      actions={
        <>
          <Button size="lg" onClick={onBack}>
            {tr('上一步')}
          </Button>
          <Button type="submit" variant="primary" size="lg" pending={confirm.isPending}>
            {tr('验证')}
          </Button>
        </>
      }
    >
      <Field label={tr('验证码')} hint={tr('已发送到 {email}', { email })} error={codeError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoFocus
            inputMode="numeric"
            autoComplete="one-time-code"
            maxLength={6}
            placeholder={tr('6 位数字')}
            className={styles.code}
            aria-describedby={describedBy}
            invalid={invalid}
            value={code}
            onChange={(e) => {
              setCode(e.target.value.replace(/\s/g, ''));
              confirm.reset();
            }}
          />
        )}
      </Field>
    </Dialog>
  );
}
