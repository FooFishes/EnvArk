import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  createInvitationMutation,
  createMemberMutation,
  listGroupsOptions,
  listLoginProvidersOptions,
  listRolesOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import {
  BlurText,
  Button,
  CancelButton,
  Dialog,
  Field,
  FilterChip,
  fieldStyles,
  Input,
  identityProduct,
  layout,
  Menu,
  MenuItem,
  ProductName,
  useToast,
} from '@/ui';
import { invalidateMembers, useMembersAccess } from './access';
import { memberError, memberFieldError } from './errors';
import { type InviteLink, InviteLinkDialog } from './InviteLinkDialog';
import { builtinRoleNames, grantableBuiltins } from './labels';
import styles from './Members.module.css';
import { Chip } from './ui';

const USERNAME_RULE = tr('仅限字母、数字与 . _ -');

/** The login method: 本地账号, or the id of an identity provider. */
const LOCAL = 'local';

/** Invitations take the place of a login method: by email, or of an account by its username. */
const MAIL = 'mail';
const INVITE = 'invite';

const schema = z
  .object({
    username: z.string().trim(),
    email: z
      .string()
      .trim()
      .max(254, tr('邮箱最多 254 个字符'))
      .refine((v) => v === '' || (v.includes('@') && !/\s/.test(v)), tr('邮箱格式不正确')),
    method: z.string(),
    password: z.string().max(256, tr('密码最多 256 位')),
  })
  .superRefine((v, ctx) => {
    const problem = (path: string, message: string) =>
      ctx.addIssue({ code: 'custom', path: [path], message });
    if (v.method === MAIL) {
      if (!v.email) problem('email', tr('邮箱不能为空'));
      return;
    }
    if (!v.username) problem('username', tr('用户名不能为空'));
    else if (v.username.length > 64) problem('username', tr('用户名最多 64 个字符'));
    else if (!/^[A-Za-z0-9._-]+$/.test(v.username)) problem('username', USERNAME_RULE);
    if (v.method === INVITE) return;
    if (v.method === LOCAL && v.password.length < 10) problem('password', tr('密码至少 10 位'));
    if (v.method !== LOCAL && !v.email.trim()) problem('email', tr('单点登录用户需填写邮箱'));
  });

type FormValues = z.input<typeof schema>;

interface Choice {
  id: string;
  name: string;
}

/**
 * 添加用户: an invitation by email, an invitation of an account the instance
 * already has, or an account made here, with an initial password or for an
 * identity provider; then roles and groups.
 */
export function AddUserDialog({
  org,
  open,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const access = useMembersAccess(org);
  const canRoles = access.roles === 'edit';
  const canGroups = access.groups === 'edit';
  const { data: roles } = useQuery({ ...listRolesOptions({ path: { org } }), enabled: open && canRoles });
  const { data: groups } = useQuery({ ...listGroupsOptions({ path: { org } }), enabled: open && canGroups });
  const { data: login } = useQuery({ ...listLoginProvidersOptions(), enabled: open });
  const idps = login?.providers ?? [];
  const form = useForm<FormValues>({
    resolver: zodResolver(schema),
    defaultValues: { username: '', email: '', method: MAIL, password: '' },
  });
  const method = form.watch('method');
  const mailing = method === MAIL;
  const inviting = mailing || method === INVITE;
  const sso = method !== LOCAL && !inviting;
  const [link, setLink] = useState<InviteLink>();
  const [chosenRoles, setChosenRoles] = useState<Choice[]>([]);
  const [chosenGroups, setChosenGroups] = useState<Choice[]>([]);

  const create = useMutation({
    ...createMemberMutation(),
    onSuccess: (m) => {
      void invalidateMembers(qc);
      close();
      toast(tr('已添加用户 {username}', { username: m.username }));
    },
  });

  const invite = useMutation({
    ...createInvitationMutation(),
    onSuccess: (i) => {
      void invalidateMembers(qc);
      close();
      if (i.token) setLink({ email: i.email ?? '', token: i.token });
      else toast(tr('已邀请 {username}', { username: i.email ?? i.username ?? '' }));
    },
  });

  function reset() {
    create.reset();
    invite.reset();
  }

  function close() {
    onOpenChange(false);
    form.reset();
    setChosenRoles([]);
    setChosenGroups([]);
    reset();
  }

  const roleChoices: Choice[] = [
    ...grantableBuiltins.map((id) => ({ id, name: builtinRoleNames[id] ?? id })),
    ...(roles?.custom ?? []).map((r) => ({ id: r.id, name: r.name })),
  ].filter((r) => !chosenRoles.some((c) => c.id === r.id));
  const groupChoices: Choice[] = (groups?.groups ?? [])
    .map((g) => ({ id: g.id, name: g.name }))
    .filter((g) => !chosenGroups.some((c) => c.id === g.id));
  // Everyone who is neither organization administrator nor auditor is a member.
  const impliedMember = !chosenRoles.some((r) => r.id === 'org_admin' || r.id === 'auditor');

  function choose(next: string) {
    reset();
    form.setValue('method', next);
    form.clearErrors();
  }

  const submit = form.handleSubmit((v) => {
    const username = v.username.trim();
    const grants = {
      roles: chosenRoles.length ? chosenRoles.map((r) => r.id) : undefined,
      groups: chosenGroups.length ? chosenGroups.map((g) => g.id) : undefined,
    };
    if (v.method === MAIL)
      return invite.mutate({ path: { org }, body: { email: v.email.trim(), ...grants } });
    if (v.method === INVITE) return invite.mutate({ path: { org }, body: { username, ...grants } });
    create.mutate({
      path: { org },
      body: {
        username,
        email: v.email?.trim() || undefined,
        ...(v.method === LOCAL ? { password: v.password } : { login_method: 'sso' as const, idp: v.method }),
        ...grants,
      },
    });
  });

  const err = create.error ?? invite.error;
  const usernameError =
    form.formState.errors.username?.message ??
    (err instanceof ApiError && err.code === 'name_taken'
      ? tr('用户名已被占用；如果是同一人，改为邀请已有账号')
      : memberFieldError(err, 'body.username'));
  const emailError = form.formState.errors.email?.message ?? memberFieldError(err, 'body.email');
  const passwordError = form.formState.errors.password?.message ?? memberFieldError(err, 'body.password');
  const methodError = memberFieldError(err, 'body.idp');
  const rolesError = memberFieldError(err, 'body.roles');
  const groupsError = memberFieldError(err, 'body.groups');
  const shownUnderFields =
    usernameError || emailError || passwordError || methodError || rolesError || groupsError;
  const formError = err && !shownUnderFields ? memberError(err) : undefined;

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(o) => (o ? onOpenChange(true) : close())}
        title={tr('添加用户')}
        width={560}
        onSubmit={() => void submit()}
        actions={
          <>
            <CancelButton onClick={close} />
            <Button type="submit" variant="primary" size="lg" pending={create.isPending || invite.isPending}>
              <BlurText>{inviting ? tr('发送邀请') : tr('添加')}</BlurText>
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
          <fieldset className={styles.fieldset}>
            <legend className={fieldStyles.label}>{tr('添加方式')}</legend>
            <div className={styles.chips}>
              <FilterChip pressed={mailing} onClick={() => choose(MAIL)}>
                {tr('邮件邀请')}
              </FilterChip>
              <FilterChip pressed={method === INVITE} onClick={() => choose(INVITE)}>
                {tr('邀请已有账号')}
              </FilterChip>
              <FilterChip pressed={!inviting} onClick={() => inviting && choose(LOCAL)}>
                {tr('直接新建账号')}
              </FilterChip>
            </div>
          </fieldset>
          {idps.length > 0 && !inviting && (
            <fieldset className={styles.fieldset}>
              <legend className={fieldStyles.label}>{tr('登录方式')}</legend>
              <div className={styles.chips}>
                {[
                  { id: LOCAL, name: tr('本地账号'), idp: undefined },
                  ...idps.map((p) => ({
                    id: p.id,
                    name: tr('{name} 单点登录', { name: p.name }),
                    idp: p.name,
                  })),
                ].map((c) => (
                  <FilterChip key={c.id} pressed={method === c.id} onClick={() => choose(c.id)}>
                    <ProductName product={identityProduct(c.idp)}>{c.name}</ProductName>
                  </FilterChip>
                ))}
              </div>
              {methodError && <p className={fieldStyles.error}>{methodError}</p>}
            </fieldset>
          )}
          <div className={inviting ? undefined : styles.pair}>
            {!mailing && (
              <Field
                label={tr('用户名')}
                hint={inviting ? tr('对方在 {days} 天内接受后加入本组织', { days: 7 }) : USERNAME_RULE}
                error={usernameError}
              >
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    autoFocus
                    autoComplete="off"
                    aria-describedby={describedBy}
                    invalid={invalid}
                    {...form.register('username', { onChange: reset })}
                  />
                )}
              </Field>
            )}
            {method !== INVITE && (
              <Field
                label={tr('邮箱')}
                hint={
                  mailing
                    ? tr('对方打开邮件中的链接，创建账号或用已有账号加入，{days} 天内有效', { days: 7 })
                    : sso
                      ? tr('首次登录时用身份提供方核实过的邮箱对应此用户')
                      : undefined
                }
                error={emailError}
              >
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    type="email"
                    autoFocus={mailing}
                    autoComplete="off"
                    aria-describedby={describedBy}
                    invalid={invalid}
                    {...form.register('email', { onChange: reset })}
                  />
                )}
              </Field>
            )}
          </div>
          {method === LOCAL && (
            <Field label={tr('初始密码')} hint={tr('至少 10 位')} error={passwordError}>
              {({ id, describedBy, invalid }) => (
                <Input
                  id={id}
                  size="lg"
                  mono
                  type="password"
                  autoComplete="new-password"
                  aria-describedby={describedBy}
                  invalid={invalid}
                  {...form.register('password', { onChange: reset })}
                />
              )}
            </Field>
          )}
          {canRoles && (
            <ChoiceField
              label={tr('身份')}
              chosen={chosenRoles}
              fixed={impliedMember ? builtinRoleNames.member : undefined}
              choices={roleChoices}
              addLabel={tr('添加身份')}
              error={rolesError}
              onChange={(next) => {
                reset();
                setChosenRoles(next);
              }}
            />
          )}
          {canGroups && (
            <ChoiceField
              label={tr('用户组')}
              chosen={chosenGroups}
              choices={groupChoices}
              addLabel={tr('加入用户组')}
              error={groupsError}
              onChange={(next) => {
                reset();
                setChosenGroups(next);
              }}
            />
          )}
        </div>
      </Dialog>
      <InviteLinkDialog link={link} onClose={() => setLink(undefined)} />
    </>
  );
}

/** Chosen items as removable chips, followed by a menu that adds one more. */
function ChoiceField({
  label,
  chosen,
  fixed,
  choices,
  addLabel,
  error,
  onChange,
}: {
  label: string;
  chosen: Choice[];
  /** A chip that cannot be removed, e.g. the implied 成员. */
  fixed?: string;
  choices: Choice[];
  addLabel: string;
  error?: string;
  onChange: (next: Choice[]) => void;
}) {
  return (
    <fieldset className={styles.fieldset}>
      <legend className={fieldStyles.label}>{label}</legend>
      <div className={styles.chips}>
        {fixed && <Chip>{fixed}</Chip>}
        {chosen.map((c) => (
          <Chip
            key={c.id}
            removeLabel={tr('移除 {username}', { username: c.name })}
            onRemove={() => onChange(chosen.filter((x) => x.id !== c.id))}
          >
            {c.name}
          </Chip>
        ))}
        {choices.length > 0 && (
          <Menu
            trigger={
              <Button size="sm" variant="secondary">
                {addLabel}
              </Button>
            }
          >
            {choices.map((c) => (
              <MenuItem key={c.id} onClick={() => onChange([...chosen, c])}>
                {c.name}
              </MenuItem>
            ))}
          </Menu>
        )}
      </div>
      {error && <p className={fieldStyles.error}>{error}</p>}
    </fieldset>
  );
}
