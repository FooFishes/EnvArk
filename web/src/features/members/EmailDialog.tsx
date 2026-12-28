import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { changeMemberEmailMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { MemberSummary } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { optionalEmail } from '@/lib/email';
import { EMPTY } from '@/lib/format';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, layout, useToast } from '@/ui';
import { invalidateMembers } from './access';
import { memberError, memberFieldError } from './errors';
import styles from './Members.module.css';
import d from './UserDetail.module.css';

const schema = z.object({ email: optionalEmail() });

type Values = z.input<typeof schema>;

/** Where this dialog's errors need other words than the shared table. */
const messages: Record<string, string> = {
  self_not_allowed: tr('自己的邮箱在个人设置中修改'),
};

function emailError(err: unknown): string | undefined {
  if (err instanceof ApiError && messages[err.code]) return messages[err.code];
  return memberError(err);
}

/**
 * The 邮箱 row of a user's page: the address, with 修改 for whoever may
 * manage the user (as for 停用用户: not oneself, and an instance
 * administrator only by another one).
 */
export function EmailRow({ org, member, canEdit }: { org: string; member: MemberSummary; canEdit: boolean }) {
  const [open, setOpen] = useState(false);
  const email = member.email?.trim();
  return (
    <>
      <dt>{tr('邮箱')}</dt>
      <dd className={d.withAction}>
        <span className={email ? undefined : styles.none}>{email || EMPTY}</span>
        {canEdit && (
          <Button size="sm" variant="link" aria-label={tr('修改邮箱')} onClick={() => setOpen(true)}>
            {tr('修改')}
          </Button>
        )}
      </dd>
      {canEdit && <EmailDialog org={org} member={member} open={open} onOpenChange={setOpen} />}
    </>
  );
}

/**
 * 修改邮箱: a new address, or none. A user without any way to log in yet keeps
 * one: their first login finds the account by it.
 */
function EmailDialog({
  org,
  member,
  open,
  onOpenChange,
}: {
  org: string;
  member: MemberSummary;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const current = member.email ?? '';
  const needed = !member.has_password && member.identities.length === 0 && !member.mfa.includes('passkey');
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, { email: current, version: member.version });
  const version = loaded.version;
  const form = useForm<Values>({ resolver: zodResolver(schema), values: { email: loaded.email } });
  const change = useMutation({
    ...changeMemberEmailMutation(),
    onSuccess: (_, { body }) => {
      void invalidateMembers(qc);
      toast(
        body.email
          ? tr('已将{user}的邮箱改为{email}', { user: member.username, email: body.email })
          : tr('已移除邮箱'),
      );
      close();
    },
  });

  function close() {
    onOpenChange(false);
    form.reset();
    change.reset();
  }

  const submit = form.handleSubmit((v) => {
    if (needed && !v.email) {
      form.setError('email', { message: tr('邮箱不能为空') });
      return;
    }
    if (v.email === loaded.email) return close();
    change.mutate({ path: { org, user: member.username }, body: { email: v.email, version } });
  });

  const err = change.error;
  const fieldError = form.formState.errors.email?.message ?? memberFieldError(err, 'body.email');
  const formError = err && !fieldError ? emailError(err) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={tr('修改邮箱')}
      meta={member.username}
      width={460}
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
      <div className={styles.dialogBody}>
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Field label={tr('邮箱')} hint={needed ? undefined : tr('留空则移除邮箱')} error={fieldError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              inputMode="email"
              autoComplete="off"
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
  );
}
