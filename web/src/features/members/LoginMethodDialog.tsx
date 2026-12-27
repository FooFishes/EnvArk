import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useId, useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  changeMemberLoginMethodMutation,
  getMemberOptions,
  getMeOptions,
  listIdentityProvidersQueryKey,
  listLoginProvidersOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { MemberSummary } from '@/api/gen/types.gen';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { useAtOpen } from '@/lib/version';
import {
  Button,
  CancelButton,
  Dialog,
  Field,
  fieldStyles,
  Input,
  identityProduct,
  layout,
  ProductName,
  useToast,
} from '@/ui';
import { invalidateMembers } from './access';
import { memberError, memberFieldError } from './errors';
import l from './LoginMethodDialog.module.css';
import styles from './Members.module.css';

/** The option of a local account; the other options are identity provider ids. */
const LOCAL = 'local';

const MIN_PASSWORD = 10;

const schema = z.object({ password: z.string().max(256, tr('密码最多 256 位')) });

type FormValues = z.input<typeof schema>;

/** Where this dialog's errors need other words than the shared table. */
const messages: Record<string, string> = {
  self_not_allowed: tr('不能更换自己的登录方式'),
  login_method_unchanged: tr('用户已在使用该登录方式'),
  email_required: tr('用户没有邮箱，身份提供方无法按邮箱关联'),
};

function loginError(err: unknown): string | undefined {
  if (err instanceof ApiError && messages[err.code]) return messages[err.code];
  return memberError(err);
}

/** The option a user logs in with now; none once their provider was removed. */
function currentOption(m: MemberSummary): string | undefined {
  if (m.login_method === 'local') return LOCAL;
  if (m.login_method === 'sso') return m.idp?.id;
  return undefined;
}

/** The ways a user can be switched to: 本地账号, then one per identity provider. */
export function useLoginOptions(enabled: boolean) {
  const { data } = useQuery({ ...listLoginProvidersOptions(), enabled });
  return [
    { id: LOCAL, name: tr('本地账号'), idp: undefined as string | undefined },
    ...(data?.providers ?? []).map((p) => ({
      id: p.id,
      name: tr('{name} 单点登录', { name: p.name }),
      idp: p.name,
    })),
  ];
}

/** Whether a user has a login method other than their current one to switch to. */
export function hasOtherLogin(m: MemberSummary, options: { id: string }[]): boolean {
  const current = currentOption(m);
  return options.some((o) => o.id !== current);
}

/** Whether a user holds 组织管理员, granted to them or through one of their user groups. */
export function holdsOrgAdmin(m: MemberSummary): boolean {
  return m.roles.some((g) => g.role.builtin && g.role.id === 'org_admin');
}

/**
 * Whether the caller's roles let them change this user's login method: only an organization
 * administrator changes another one's, since whoever changes it can set a password they know.
 * The caller's roles come from their own user detail, read only when the user is an
 * administrator; a custom role can hold the same settings as 组织管理员, so the caller's
 * permissions cannot tell.
 */
export function useMayChangeLogin(org: string, member: MemberSummary, enabled: boolean): boolean {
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

/**
 * 更换登录方式: a local account with a new initial password, or an identity
 * provider that links the user by email on their next login.
 */
export function LoginMethodDialog({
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
  const groupId = useId();
  const options = useLoginOptions(open);
  const current = currentOption(member);
  const [chosen, setChosen] = useState<string>();
  const method = chosen ?? options.find((o) => o.id !== current)?.id;
  const option = options.find((o) => o.id === method);
  const form = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: { password: '' } });
  const change = useMutation(changeMemberLoginMethodMutation());
  const version = useAtOpen(open, member.version);
  const { guard, dialog } = useReauth();

  function close() {
    onOpenChange(false);
    setChosen(undefined);
    form.reset();
    change.reset();
  }

  const local = method === LOCAL;
  const email = member.email?.trim();
  const noEmail = Boolean(option?.idp) && !email;

  const submit = form.handleSubmit(async (v) => {
    if (!method || noEmail) return;
    if (local && [...v.password].length < MIN_PASSWORD) {
      form.setError('password', { message: tr('密码至少 {min} 位', { min: MIN_PASSWORD }) });
      return;
    }
    const user = member.username;
    const name = option?.name ?? '';
    const body = local
      ? { login_method: 'local' as const, password: v.password }
      : { login_method: 'sso' as const, idp: method };
    try {
      const done = await guard(tr('更换{user}的登录方式', { user }), async () => {
        await change.mutateAsync({ path: { org, user }, body: { ...body, version } });
        void invalidateMembers(qc);
        void qc.invalidateQueries({ queryKey: listIdentityProvidersQueryKey() });
        toast(tr('已将{user}的登录方式改为{name}', { user, name }));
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
  const methodError = noEmail
    ? tr('用户没有邮箱，身份提供方无法按邮箱关联')
    : memberFieldError(err, 'body.idp');
  const formError = err && !passwordError && !methodError ? loginError(err) : undefined;

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(o) => (o ? onOpenChange(true) : close())}
        title={tr('更换登录方式')}
        meta={member.username}
        width={520}
        onSubmit={() => void submit()}
        actions={
          <>
            <CancelButton onClick={close} />
            <Button
              type="submit"
              variant="primary"
              size="lg"
              disabled={!method || noEmail}
              pending={change.isPending}
            >
              {tr('更换')}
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
          <fieldset className={l.methods}>
            <legend className={fieldStyles.label}>{tr('登录方式')}</legend>
            <div className={l.options}>
              {options.map((o) => (
                <label key={o.id} className={l.option}>
                  <input
                    type="radio"
                    name={groupId}
                    value={o.id}
                    checked={o.id === method}
                    disabled={o.id === current}
                    onChange={() => {
                      setChosen(o.id);
                      change.reset();
                      form.clearErrors();
                    }}
                  />
                  <ProductName product={identityProduct(o.idp)}>{o.name}</ProductName>
                  {o.id === current && <span className={l.current}>{tr('当前')}</span>}
                </label>
              ))}
            </div>
            {methodError ? (
              <p className={fieldStyles.error}>{methodError}</p>
            ) : (
              option?.idp &&
              email && (
                <p className={fieldStyles.hint}>
                  {tr('下次通过{idp}登录时按邮箱{email}关联', { idp: option.idp, email })}
                </p>
              )
            )}
          </fieldset>
          {local && (
            <Field
              label={tr('初始密码')}
              hint={tr('至少 {min} 位', { min: MIN_PASSWORD })}
              error={passwordError}
            >
              {({ id, describedBy, invalid }) => (
                <Input
                  id={id}
                  size="lg"
                  mono
                  type="password"
                  autoComplete="new-password"
                  aria-describedby={describedBy}
                  invalid={invalid}
                  {...form.register('password', { onChange: () => change.reset() })}
                />
              )}
            </Field>
          )}
          <p className={l.effect}>
            {tr('{user}已登录的浏览器与命令行都将退出，身份、用户组与路径策略保留。', {
              user: member.username,
            })}
          </p>
        </div>
      </Dialog>
      {dialog}
    </>
  );
}
