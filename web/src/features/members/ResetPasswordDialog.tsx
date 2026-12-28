import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import {
  getMemberOptions,
  getMeOptions,
  resetMemberPasswordMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { MemberSummary } from '@/api/gen/types.gen';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { messageFor } from '@/lib/errors';
import { Button, CancelButton, Dialog, Field, Input, layout, useToast } from '@/ui';
import { invalidateMembers } from './access';
import { memberError, memberFieldError } from './errors';
import styles from './Members.module.css';

const MIN_PASSWORD = 10;

const schema = z.object({
  password: z.string().min(MIN_PASSWORD, messageFor('password_too_short')).max(256, tr('密码最多 256 位')),
});

/** Whether a user holds 组织管理员, granted to them or through one of their user groups. */
function holdsOrgAdmin(m: MemberSummary): boolean {
  return m.roles.some((g) => g.role.builtin && g.role.id === 'org_admin');
}

/**
 * Whether the caller's roles let them reset this user's password: only an organization
 * administrator resets another one's, since whoever does it knows the password.
 * The caller's roles come from their own user detail, read only when the user is an
 * administrator; a custom role can hold the same settings as 组织管理员, so the caller's
 * permissions cannot tell.
 */
export function useMayResetPassword(org: string, member: MemberSummary, enabled: boolean): boolean {
  const { data: me } = useQuery(getMeOptions());
  const admin = holdsOrgAdmin(member);
  const self = me?.user.username;
  const { data } = useQuery({
    ...getMemberOptions({ path: { org, user: self ?? '' } }),
    enabled: enabled && admin && Boolean(self),
  });
  if (!admin) return true;
  return data ? holdsOrgAdmin(data.member) : false;
}

/** 重设密码: a new password for a user who cannot get in, handed to them by the administrator. */
export function ResetPasswordDialog({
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
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { password: '' } });
  const change = useMutation(resetMemberPasswordMutation());
  const { guard, dialog } = useReauth();
  const user = member.username;
  const title = member.has_password ? tr('重设密码') : tr('设置密码');

  function close() {
    onOpenChange(false);
    form.reset();
    change.reset();
  }

  const submit = form.handleSubmit(async ({ password }) => {
    try {
      const done = await guard(tr('重设{user}的密码', { user }), async () => {
        await change.mutateAsync({ path: { org, user }, body: { password } });
        void invalidateMembers(qc);
        toast(tr('已重设{user}的密码', { user }));
        close();
      });
      // While the identity is being confirmed, the dialog steps aside.
      if (!done) close();
    } catch {
      // The dialog shows why the change failed.
    }
  });

  const err = change.error;
  const passwordError = form.formState.errors.password?.message ?? memberFieldError(err, 'body.password');
  const formError = err && !passwordError ? memberError(err) : undefined;

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(o) => (o ? onOpenChange(true) : close())}
        title={title}
        meta={user}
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
        <div className={styles.dialogBody}>
          {formError && (
            <p role="alert" className={layout.errorText}>
              {formError}
            </p>
          )}
          <Field label={tr('新密码')} hint={tr('该用户已登录的浏览器与命令行都将退出')} error={passwordError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                type="password"
                autoComplete="new-password"
                autoFocus
                aria-describedby={describedBy}
                invalid={invalid}
                {...form.register('password', { onChange: () => change.reset() })}
              />
            )}
          </Field>
        </div>
      </Dialog>
      {dialog}
    </>
  );
}
