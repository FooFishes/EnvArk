import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { PencilLine } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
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
import { freshUser } from '@/features/session/recent';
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

/** How long the server waits before it mails another code to the same address. */
const RESEND_AFTER = 60_000;

/** The whole seconds left until a time, counting down while there are any. */
function useSecondsLeft(until: number): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    setNow(Date.now());
    if (until <= Date.now()) return;
    const timer = setInterval(() => {
      setNow(Date.now());
      if (until <= Date.now()) clearInterval(timer);
    }, 1000);
    return () => clearInterval(timer);
  }, [until]);
  return Math.max(0, Math.ceil((until - now) / 1000));
}

/**
 * 邮箱 in 个人设置: the address and a pencil that edits it. The new address is
 * saved with the code mailed to it, asked for and typed in the same dialog.
 * The identity is confirmed before the dialog opens, or once more when that is
 * no longer recent by the time the request is sent.
 */
export function EmailSetting() {
  const qc = useQueryClient();
  const toast = useToast();
  const { data: me } = useQuery(getMeOptions());
  const current = me?.user.email ?? '';
  const unverified = current !== '' && me?.user.email_verified === false;
  const [editing, setEditing] = useState(false);
  /** What waits for a verification: the dialog, or the request it sent. */
  const [reauthing, setReauthing] = useState<'dialog' | 'request'>();
  /** The last code mailed: it is for this address only, and outlives the dialog. */
  const [mailed, setMailed] = useState<{ email: string; at: number }>();
  const [code, setCode] = useState('');
  const [codeProblem, setCodeProblem] = useState<string>();
  const codeInput = useRef<HTMLInputElement>(null);
  const form = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { email: '' } });
  const email = form.watch('email').trim();
  const removing = current !== '' && email === '';
  /** There is nothing to verify: the address stays as it is, or none is given. */
  const idle = email === '' || (email === current && !unverified);
  const sent = !idle && mailed?.email === email;
  const wait = useSecondsLeft((mailed?.at ?? 0) + RESEND_AFTER);

  // The server wants a fresh verification first; ask for it, then try again.
  // Other failures show in the form, also after a verification.
  const onError = (err: unknown) => setReauthing(isReauth(err) ? 'request' : undefined);
  const start = useMutation({
    ...startEmailChangeMutation(),
    onSuccess: (_, { body }) => {
      setReauthing(undefined);
      setCode('');
      setMailed({ email: body.email, at: Date.now() });
    },
    onError,
  });
  const confirm = useMutation({
    ...confirmEmailChangeMutation(),
    onSuccess: () => {
      setMailed(undefined);
      saved(unverified && email === current ? tr('已验证邮箱') : tr('已修改邮箱'));
    },
  });
  const remove = useMutation({
    ...removeEmailMutation(),
    onSuccess: () => {
      setMailed(undefined);
      saved(tr('已移除邮箱'));
    },
    onError,
  });

  // The code is what comes next.
  useEffect(() => {
    if (mailed) codeInput.current?.focus();
  }, [mailed]);

  function saved(message: string) {
    close();
    void qc.invalidateQueries({ queryKey: getMeQueryKey() });
    toast(message);
  }

  function reset() {
    start.reset();
    confirm.reset();
    remove.reset();
    setCodeProblem(undefined);
  }

  // Nobody fills in a form to be asked who they are only then.
  async function open() {
    const now = await freshUser(qc);
    form.reset({ email: current });
    setCode('');
    reset();
    setReauthing(now?.reauth_required ? 'dialog' : undefined);
    setEditing(true);
  }

  function close() {
    setEditing(false);
    setReauthing(undefined);
    reset();
  }

  const send = form.handleSubmit((v) => {
    reset();
    start.mutate({ body: { email: v.email } });
  });

  const submit = () => {
    if (removing) return remove.mutate({});
    if (!sent) return idle ? undefined : void send();
    if (!/^\d{6}$/.test(code)) return setCodeProblem(tr('仅限 6 位数字'));
    confirm.mutate({ body: { code } });
  };

  const err = start.error ?? remove.error;
  // Only who reads the mail of an address is told that another account has it.
  const taken = confirm.error instanceof ApiError && confirm.error.code === 'email_in_use';
  const emailError =
    form.formState.errors.email?.message ??
    fieldMessage(err, 'body.email') ??
    (taken ? errorMessage(confirm.error) : undefined);
  const codeError =
    codeProblem ??
    (confirm.error && !taken
      ? (fieldMessage(confirm.error, 'body.code') ?? errorMessage(confirm.error))
      : undefined);
  const formError = err && !emailError && !isReauth(err) ? errorMessage(err) : undefined;
  const title = unverified ? tr('验证邮箱') : current ? tr('修改邮箱') : tr('填写邮箱');

  return (
    <dd className={styles.withAction}>
      <span className={current ? undefined : layout.muted}>{current || EMPTY}</span>
      {unverified && <Tag variant="outline">{tr('未验证')}</Tag>}
      {me && (
        <Button
          size="sm"
          className={styles.edit}
          icon={unverified ? undefined : <PencilLine size={14} strokeWidth={2} aria-hidden />}
          aria-label={title}
          onClick={() => void open()}
        >
          {unverified ? tr('验证') : current ? tr('修改') : tr('填写')}
        </Button>
      )}
      <Dialog
        open={editing && !reauthing}
        onOpenChange={(o) => !o && close()}
        title={title}
        width={420}
        onSubmit={submit}
        actions={
          <>
            <CancelButton onClick={close} />
            <Button
              type="submit"
              variant="primary"
              size="lg"
              pending={confirm.isPending || remove.isPending}
              disabled={!removing && !sent}
            >
              {removing ? tr('移除') : unverified && email === current ? tr('验证') : tr('保存')}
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
                autoFocus={!sent}
                aria-describedby={describedBy}
                invalid={invalid}
                onKeyDown={(e) => {
                  // 保存 waits for the code; until then Enter asks for one.
                  if (e.key !== 'Enter' || e.nativeEvent.isComposing || idle || sent) return;
                  e.preventDefault();
                  if (!start.isPending) void send();
                }}
                {...form.register('email', { onChange: reset })}
              />
            )}
          </Field>
          <Field
            label={tr('验证码')}
            hint={sent ? tr('已发送到 {email}', { email }) : undefined}
            error={codeError}
          >
            {({ id, describedBy, invalid }) => (
              <div className={styles.sendRow}>
                <Input
                  ref={codeInput}
                  id={id}
                  size="lg"
                  mono
                  autoFocus={sent}
                  disabled={!sent}
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                  placeholder={tr('输入邮件中的 6 位验证码')}
                  className={styles.code}
                  aria-describedby={describedBy}
                  invalid={invalid}
                  value={code}
                  onChange={(e) => {
                    setCode(e.target.value.replace(/\s/g, ''));
                    setCodeProblem(undefined);
                    confirm.reset();
                  }}
                />
                <Button
                  variant="secondary"
                  size="lg"
                  className={styles.send}
                  pending={start.isPending}
                  disabled={idle || (sent && wait > 0)}
                  onClick={() => void send()}
                >
                  {!sent
                    ? tr('发送验证码')
                    : wait > 0
                      ? tr('{seconds} 秒后重发', { seconds: wait })
                      : tr('重新发送')}
                </Button>
              </div>
            )}
          </Field>
        </div>
      </Dialog>
      <ReauthDialog
        open={reauthing !== undefined}
        onOpenChange={(o) => {
          if (!o) close();
        }}
        description={tr('距上次验证已超过 10 分钟，修改邮箱前需重新验证')}
        onVerified={() => {
          if (reauthing === 'dialog') setReauthing(undefined);
          else if (removing) remove.mutate({});
          else void send();
        }}
      />
    </dd>
  );
}
