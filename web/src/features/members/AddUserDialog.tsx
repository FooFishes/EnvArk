import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  createMemberMutation,
  listGroupsOptions,
  listRolesOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import {
  Button,
  CancelButton,
  Dialog,
  Field,
  fieldStyles,
  Input,
  layout,
  Menu,
  MenuItem,
  useToast,
} from '@/ui';
import { invalidateMembers, useMembersAccess } from './access';
import { memberError, memberFieldError } from './errors';
import { builtinRoleNames, grantableBuiltins } from './labels';
import styles from './Members.module.css';
import { Chip } from './ui';

const USERNAME_RULE = '仅限字母、数字与 . _ -';

const schema = z.object({
  username: z
    .string()
    .trim()
    .min(1, '用户名不能为空')
    .max(64, '用户名最多 64 个字符')
    .regex(/^[A-Za-z0-9._-]+$/, USERNAME_RULE),
  email: z
    .string()
    .trim()
    .max(254, '邮箱最多 254 个字符')
    .refine((v) => v === '' || (v.includes('@') && !/\s/.test(v)), '邮箱格式不正确'),
  password: z.string().min(10, '密码至少 10 位').max(256, '密码最多 256 位'),
});

type FormValues = z.input<typeof schema>;

interface Choice {
  id: string;
  name: string;
}

/** 添加用户: a local account with an initial password, its roles and groups. */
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
  const form = useForm<FormValues>({
    resolver: zodResolver(schema),
    defaultValues: { username: '', email: '', password: '' },
  });
  const [chosenRoles, setChosenRoles] = useState<Choice[]>([]);
  const [chosenGroups, setChosenGroups] = useState<Choice[]>([]);

  const create = useMutation({
    ...createMemberMutation(),
    onSuccess: (m) => {
      void invalidateMembers(qc);
      close();
      toast(`已添加用户 ${m.username}`);
    },
  });

  function close() {
    onOpenChange(false);
    form.reset();
    setChosenRoles([]);
    setChosenGroups([]);
    create.reset();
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

  const submit = form.handleSubmit((v) => {
    create.mutate({
      path: { org },
      body: {
        username: v.username.trim(),
        email: v.email?.trim() || undefined,
        password: v.password,
        roles: chosenRoles.length ? chosenRoles.map((r) => r.id) : undefined,
        groups: chosenGroups.length ? chosenGroups.map((g) => g.id) : undefined,
      },
    });
  });

  const err = create.error;
  const usernameError =
    form.formState.errors.username?.message ??
    (err instanceof ApiError && err.code === 'name_taken'
      ? '用户名已被占用'
      : memberFieldError(err, 'body.username'));
  const emailError = form.formState.errors.email?.message ?? memberFieldError(err, 'body.email');
  const passwordError = form.formState.errors.password?.message ?? memberFieldError(err, 'body.password');
  const rolesError = memberFieldError(err, 'body.roles');
  const groupsError = memberFieldError(err, 'body.groups');
  const shownUnderFields = usernameError || emailError || passwordError || rolesError || groupsError;
  const formError = err && !shownUnderFields ? memberError(err) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title="添加用户"
      width={560}
      onSubmit={() => void submit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            添加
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
        <div className={styles.pair}>
          <Field label="用户名" hint={USERNAME_RULE} error={usernameError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                autoFocus
                autoComplete="off"
                aria-describedby={describedBy}
                invalid={invalid}
                {...form.register('username', { onChange: () => create.reset() })}
              />
            )}
          </Field>
          <Field label="邮箱" error={emailError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                type="email"
                autoComplete="off"
                aria-describedby={describedBy}
                invalid={invalid}
                {...form.register('email', { onChange: () => create.reset() })}
              />
            )}
          </Field>
        </div>
        <Field label="初始密码" hint="至少 10 位" error={passwordError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              type="password"
              autoComplete="new-password"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('password', { onChange: () => create.reset() })}
            />
          )}
        </Field>
        {canRoles && (
          <ChoiceField
            label="身份"
            chosen={chosenRoles}
            fixed={impliedMember ? builtinRoleNames.member : undefined}
            choices={roleChoices}
            addLabel="添加身份"
            error={rolesError}
            onChange={(next) => {
              create.reset();
              setChosenRoles(next);
            }}
          />
        )}
        {canGroups && (
          <ChoiceField
            label="用户组"
            chosen={chosenGroups}
            choices={groupChoices}
            addLabel="加入用户组"
            error={groupsError}
            onChange={(next) => {
              create.reset();
              setChosenGroups(next);
            }}
          />
        )}
      </div>
    </Dialog>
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
            removeLabel={`移除 ${c.name}`}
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
