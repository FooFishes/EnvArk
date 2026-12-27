import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useBlocker, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { useState } from 'react';
import { ApiError } from '@/api/client';
import {
  createRoleMutation,
  deleteRoleMutation,
  getRoleOptions,
  grantRoleMutation,
  listGroupsOptions,
  listMembersOptions,
  revokeRoleMutation,
  updateRoleMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type {
  BuiltinRole,
  CatalogGroup,
  CustomRole,
  RolePermissions,
  SubjectGrant,
} from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import {
  Button,
  Checkbox,
  ConfirmDialog,
  Field,
  Input,
  layout,
  Menu,
  MenuItem,
  MenuSeparator,
  Tag,
  useToast,
} from '@/ui';
import { invalidateMembers, useMembersAccess, useMeta } from './access';
import { memberError, memberFieldError } from './errors';
import { builtinRoleNames, builtinRoleScope, groupLabels, itemLabels, subjectTypeLabels } from './labels';
import styles from './Members.module.css';
import {
  type Cell,
  countChanges,
  emptyPermissions,
  groupCell,
  itemCell,
  splitColumns,
  toggle,
  type VisibleGroup,
  visibleCatalog,
} from './permissions';
import r from './RoleEditor.module.css';
import { Chip } from './ui';

/** The custom role being edited, or nothing for a new one. */
interface CustomRoleEditorProps {
  org: string;
  role?: CustomRole;
  catalog: CatalogGroup[];
}

/** Edits a custom role: name, description, grantees and the permission table. */
export function CustomRoleEditor({ org, role, catalog }: CustomRoleEditorProps) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const meta = useMeta();
  const access = useMembersAccess(org);
  const readOnly = access.roles !== 'edit';

  // What the form was loaded with; grants change the role without touching the form.
  const [base, setBase] = useState(() => ({
    name: role?.name ?? '',
    description: role?.description ?? '',
    permissions: role?.permissions ?? emptyPermissions(),
    version: role?.version,
  }));
  const [name, setName] = useState(base.name);
  const [description, setDescription] = useState(base.description);
  const [perms, setPerms] = useState<RolePermissions>(base.permissions);
  const [nameProblem, setNameProblem] = useState<string>();
  const [deleting, setDeleting] = useState(false);
  const [revoking, setRevoking] = useState<SubjectGrant | null>(null);

  const groups = visibleCatalog(catalog, meta);
  const changes =
    Number(name.trim() !== base.name) +
    Number(description.trim() !== base.description) +
    countChanges(base.permissions, perms);

  const create = useMutation({ ...createRoleMutation() });
  const update = useMutation({ ...updateRoleMutation() });
  const del = useMutation({ ...deleteRoleMutation() });
  const save = role ? update : create;

  const blocker = useBlocker({
    shouldBlockFn: () => !readOnly && changes > 0,
    enableBeforeUnload: () => !readOnly && changes > 0,
    withResolver: true,
  });

  const toList = () => navigate({ to: '/o/$org/members/roles', params: { org }, ignoreBlocker: true });

  const submit = () => {
    const n = [...name.trim()].length;
    const problem = n === 0 ? tr('名称不能为空') : n > 64 ? tr('名称最多 64 个字符') : undefined;
    setNameProblem(problem);
    if (problem) return;
    // The whole role is replaced: perms still hold every stored item, shown or not.
    const body = { name: name.trim(), description: description.trim(), permissions: perms };
    const count = changes;
    if (role) {
      update.mutate(
        { path: { org, role: role.id }, body: { ...body, version: base.version } },
        {
          onSuccess: (saved) => {
            void invalidateMembers(qc);
            const next = {
              name: saved.name,
              description: saved.description,
              permissions: saved.permissions,
              version: saved.version,
            };
            setBase(next);
            setName(next.name);
            setDescription(next.description);
            setPerms(next.permissions);
            toast(tr('已保存 {count} 项改动', { count }));
          },
        },
      );
    } else {
      create.mutate(
        { path: { org }, body },
        {
          onSuccess: (created) => {
            void invalidateMembers(qc);
            toast(tr('已新建身份 {name}', { name: created.name }));
            void navigate({
              to: '/o/$org/members/roles/$role',
              params: { org, role: created.id },
              ignoreBlocker: true,
            });
          },
        },
      );
    }
  };

  const nameError =
    nameProblem ??
    (save.error instanceof ApiError && save.error.code === 'name_taken'
      ? tr('名称已被占用')
      : memberFieldError(save.error, 'body.name'));
  const formError = save.error && !nameError ? memberError(save.error) : undefined;
  const title = role ? role.name : tr('新建身份');

  return (
    <section
      className={clsx(layout.island, r.page)}
      aria-label={role ? tr('编辑身份') : tr('新建身份')}
      data-surface
    >
      <div className={r.head}>
        <h2 className={r.title}>{title}</h2>
        {role && <Tag variant="quiet">{tr('自定义')}</Tag>}
        {readOnly && <Tag variant="weak">{tr('只读')}</Tag>}
        {role && role.grantees.length > 0 && <span className={styles.meta}>{granteeSummary(role)}</span>}
        <span className={layout.spacer} />
        {role && !readOnly && (
          <Button variant="dangerText" onClick={() => setDeleting(true)}>
            {tr('删除身份')}
          </Button>
        )}
      </div>
      {formError && (
        <p role="alert" className={layout.errorText}>
          {formError}
        </p>
      )}
      {readOnly ? (
        <dl className={r.attrs}>
          <dt>{tr('说明')}</dt>
          <dd className={role?.description ? undefined : styles.none}>{role?.description || EMPTY}</dd>
        </dl>
      ) : (
        <div className={r.fields}>
          <Field label={tr('名称')} error={nameError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                autoComplete="off"
                autoFocus={!role}
                aria-describedby={describedBy}
                invalid={invalid}
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                  setNameProblem(undefined);
                  save.reset();
                }}
              />
            )}
          </Field>
          <Field label={tr('说明')} error={memberFieldError(save.error, 'body.description')}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                autoComplete="off"
                aria-describedby={describedBy}
                invalid={invalid}
                value={description}
                onChange={(e) => {
                  setDescription(e.target.value);
                  save.reset();
                }}
              />
            )}
          </Field>
        </div>
      )}
      {role && <Grantees org={org} role={role} readOnly={readOnly} onRevoke={setRevoking} />}
      <PermissionSection
        groups={groups}
        perms={perms}
        readOnly={readOnly}
        onToggle={(row, column, checked) => {
          save.reset();
          setPerms((p) => toggle(p, row, column, checked));
        }}
      />
      {!readOnly && (
        <div className={r.foot}>
          {changes > 0 && <span className={styles.meta}>{tr('{changes} 项未保存的改动', { changes })}</span>}
          <span className={layout.spacer} />
          <Button size="lg" onClick={() => void toList()}>
            {tr('取消')}
          </Button>
          <Button
            variant="primary"
            size="lg"
            disabled={role ? changes === 0 : false}
            pending={save.isPending}
            onClick={submit}
          >
            {tr('保存')}
          </Button>
        </div>
      )}
      {role && (
        <ConfirmDialog
          open={deleting}
          onOpenChange={(o) => {
            setDeleting(o);
            if (!o) del.reset();
          }}
          title={tr('删除身份 {name}？', { name: role.name })}
          description={deleteDescription(role)}
          confirmLabel={tr('删除身份')}
          danger
          pending={del.isPending}
          error={memberError(del.error)}
          onConfirm={() =>
            del.mutate(
              { path: { org, role: role.id } },
              {
                onSuccess: () => {
                  setDeleting(false);
                  void invalidateMembers(qc, getRoleOptions({ path: { org, role: role.id } }).queryKey);
                  toast(tr('已删除身份 {name}', { name: role.name }));
                  void toList();
                },
              },
            )
          }
        />
      )}
      {role && <RevokeGrantDialog org={org} role={role} grant={revoking} onClose={() => setRevoking(null)} />}
      <ConfirmDialog
        open={blocker.status === 'blocked'}
        onOpenChange={(o) => {
          if (!o && blocker.status === 'blocked') blocker.reset();
        }}
        title={tr('放弃未保存的改动？')}
        description={tr('{changes} 项改动尚未保存', { changes })}
        confirmLabel={tr('放弃')}
        onConfirm={() => blocker.status === 'blocked' && blocker.proceed()}
      />
    </section>
  );
}

/** 授予 1 个用户组，生效于 2 名用户. */
function granteeSummary(role: CustomRole): string {
  const users = role.grantees.filter((g) => g.subject.type === 'user').length;
  const groups = role.grantees.filter((g) => g.subject.type === 'group').length;
  const parts: string[] = [];
  if (users) parts.push(tr('{users} 名用户', { users }));
  if (groups) parts.push(tr('{count} 个用户组', { count: groups }));
  return tr('授予{who}，生效于 {count} 名用户', {
    who: parts[1] ? tr('{a}与{b}', { a: parts[0] ?? '', b: parts[1] }) : (parts[0] ?? ''),
    count: role.user_count,
  });
}

function deleteDescription(role: CustomRole): string {
  const tail = tr('路径策略不受影响，删除后不可恢复。');
  if (role.user_count === 0) return tail;
  const names = role.grantees.map((g) => g.subject.name).join(tr('、'));
  const groups = role.grantees.some((g) => g.subject.type === 'group');
  const who = groups ? tr('{names}的 {count} 名用户', { names, count: role.user_count }) : names;
  return tr('{who}将失去该身份的设置权限，{tail}', { who, tail });
}

/** 授予对象: who holds the role, with 授予用户或用户组 and a remove button per grantee. */
function Grantees({
  org,
  role,
  readOnly,
  onRevoke,
}: {
  org: string;
  role: CustomRole;
  readOnly: boolean;
  onRevoke: (g: SubjectGrant) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const access = useMembersAccess(org);
  const { data: members } = useQuery({
    ...listMembersOptions({ path: { org } }),
    enabled: !readOnly && access.users !== 'none',
  });
  const { data: groups } = useQuery({
    ...listGroupsOptions({ path: { org } }),
    enabled: !readOnly && access.groups !== 'none',
  });
  const grant = useMutation({ ...grantRoleMutation(), onSuccess: () => void invalidateMembers(qc) });

  const held = new Set(role.grantees.map((g) => `${g.subject.type}:${g.subject.id}`));
  const userChoices = (members?.members ?? []).filter((m) => !held.has(`user:${m.id}`));
  const groupChoices = (groups?.groups ?? []).filter((g) => !held.has(`group:${g.id}`));

  const give = (type: 'user' | 'group', id: string, name: string) =>
    grant.mutate(
      { path: { org }, body: { role: role.id, subject_type: type, subject_id: id } },
      { onSuccess: () => toast(tr('已把身份授予 {name}', { name })) },
    );

  return (
    <div className={r.grantees}>
      <span className={r.label}>{tr('授予对象')}</span>
      <div className={styles.chips}>
        {role.grantees.map((g) => (
          <Chip
            key={g.binding_id ?? `${g.subject.type}:${g.subject.id}`}
            kind={subjectTypeLabels[g.subject.type]}
            removeLabel={readOnly ? undefined : tr('收回 {name} 的身份', { name: g.subject.name })}
            onRemove={readOnly || !g.binding_id ? undefined : () => onRevoke(g)}
          >
            {g.subject.name}
          </Chip>
        ))}
        {role.grantees.length === 0 && readOnly && <span className={styles.none}>{EMPTY}</span>}
        {!readOnly && userChoices.length + groupChoices.length > 0 && (
          <Menu
            trigger={
              <Button size="sm" variant="secondary" pending={grant.isPending}>
                {tr('授予用户或用户组')}
              </Button>
            }
          >
            {groupChoices.length > 0 && <div className={styles.menuLabel}>{tr('用户组')}</div>}
            {groupChoices.map((g) => (
              <MenuItem key={g.id} onClick={() => give('group', g.id, g.name)}>
                {g.name}
                <span className={styles.menuSub}>
                  {tr('{memberCount} 名成员', { memberCount: g.member_count })}
                </span>
              </MenuItem>
            ))}
            {groupChoices.length > 0 && userChoices.length > 0 && <MenuSeparator />}
            {userChoices.length > 0 && <div className={styles.menuLabel}>{tr('用户')}</div>}
            {userChoices.map((m) => (
              <MenuItem key={m.id} onClick={() => give('user', m.id, m.username)}>
                {m.username}
              </MenuItem>
            ))}
          </Menu>
        )}
      </div>
      {grant.error && <p className={styles.error}>{memberError(grant.error)}</p>}
    </div>
  );
}

function RevokeGrantDialog({
  org,
  role,
  grant,
  onClose,
}: {
  org: string;
  role: CustomRole;
  grant: SubjectGrant | null;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const revoke = useMutation({ ...revokeRoleMutation(), onSuccess: () => void invalidateMembers(qc) });
  const name = grant?.subject.name ?? '';
  return (
    <ConfirmDialog
      open={grant !== null}
      onOpenChange={(o) => {
        if (!o) {
          onClose();
          revoke.reset();
        }
      }}
      title={tr('收回 {name} 的身份 {role}？', { name, role: role.name })}
      description={
        grant?.subject.type === 'group'
          ? tr('{name}中的用户将失去该身份的设置权限', { name })
          : tr('{name}将失去该身份的设置权限', { name })
      }
      confirmLabel={tr('收回')}
      danger
      pending={revoke.isPending}
      error={memberError(revoke.error)}
      onConfirm={() => {
        if (!grant?.binding_id) return;
        revoke.mutate(
          { path: { org, binding: grant.binding_id } },
          {
            onSuccess: () => {
              onClose();
              toast(tr('已收回 {name} 的身份', { name }));
            },
          },
        );
      }}
    />
  );
}

/** 设置权限: the groups split into two tables side by side. */
function PermissionSection({
  groups,
  perms,
  readOnly,
  onToggle,
}: {
  groups: VisibleGroup[];
  perms: RolePermissions;
  readOnly: boolean;
  onToggle?: (row: { group: string } | { item: string }, column: 'view' | 'edit', checked: boolean) => void;
}) {
  const [left, right] = splitColumns(groups);
  return (
    <div className={r.permissions}>
      <span className={r.label}>{tr('设置权限')}</span>
      <div className={r.columns}>
        {[left, right]
          .filter((col) => col.length > 0)
          .map((col) => (
            <div key={col[0]?.group} className={r.column}>
              <PermissionTable groups={col} perms={perms} readOnly={readOnly} onToggle={onToggle} />
            </div>
          ))}
      </div>
    </div>
  );
}

function PermissionTable({
  groups,
  perms,
  readOnly,
  onToggle,
}: {
  groups: VisibleGroup[];
  perms: RolePermissions;
  readOnly: boolean;
  onToggle?: (row: { group: string } | { item: string }, column: 'view' | 'edit', checked: boolean) => void;
}) {
  const box = (label: string, cell: Cell, onChange: (checked: boolean) => void) => (
    <span className={r.cell}>
      <Checkbox
        checked={cell.checked}
        indeterminate={cell.indeterminate}
        disabled={readOnly || cell.locked}
        onCheckedChange={onChange}
        aria-label={label}
      />
      {cell.followsEdit && !readOnly && <span className={styles.meta}>{tr('随「修改」勾选')}</span>}
    </span>
  );
  return (
    <div className={styles.scroll}>
      <table className={clsx(layout.table, layout.dense)}>
        <thead>
          <tr>
            <th scope="col" className={styles.w52}>
              {tr('设置组与设置项')}
            </th>
            <th scope="col" className={styles.w28}>
              {tr('查看')}
            </th>
            <th scope="col" className={styles.w20}>
              {tr('修改')}
            </th>
          </tr>
        </thead>
        <tbody>
          {groups.flatMap((g) => {
            const label = groupLabels[g.group] ?? g.group;
            const rows = [
              <tr key={g.group} className={r.groupRow}>
                <th scope="row">
                  {label}
                  <span className={clsx(layout.count, r.itemCount)}>
                    {tr('{plain} 项', { plain: g.items.length })}
                  </span>
                </th>
                <td>
                  {box(tr('{label} 查看', { label }), groupCell(perms, g, 'view'), (c) =>
                    onToggle?.({ group: g.group }, 'view', c),
                  )}
                </td>
                <td>
                  {box(tr('{label} 修改', { label }), groupCell(perms, g, 'edit'), (c) =>
                    onToggle?.({ group: g.group }, 'edit', c),
                  )}
                </td>
              </tr>,
            ];
            for (const item of g.items) {
              const itemLabel = itemLabels[item] ?? item;
              rows.push(
                <tr key={item}>
                  <th scope="row" className={r.itemRow}>
                    {itemLabel}
                  </th>
                  <td>
                    {box(tr('{label} 查看', { label: itemLabel }), itemCell(perms, item, 'view'), (c) =>
                      onToggle?.({ item }, 'view', c),
                    )}
                  </td>
                  <td>
                    {box(tr('{label} 修改', { label: itemLabel }), itemCell(perms, item, 'edit'), (c) =>
                      onToggle?.({ item }, 'edit', c),
                    )}
                  </td>
                </tr>,
              );
            }
            return rows;
          })}
        </tbody>
      </table>
    </div>
  );
}

/** A built-in role: read only. */
export function BuiltinRoleView({ role, catalog }: { role: BuiltinRole; catalog: CatalogGroup[] }) {
  const meta = useMeta();
  const name = builtinRoleNames[role.id] ?? role.id;
  const groups = visibleCatalog(catalog, meta);
  const perms = emptyPermissions();
  if (role.id === 'org_admin' || role.id === 'auditor') {
    for (const g of catalog) perms.groups[g.group] = role.id === 'org_admin' ? 'edit' : 'view';
  }
  return (
    <section className={clsx(layout.island, r.page)} aria-label={name} data-surface>
      <div className={r.head}>
        <h2 className={r.title}>{name}</h2>
        <Tag variant="quiet">{tr('内置')}</Tag>
        <Tag variant="weak">{tr('只读')}</Tag>
      </div>
      <dl className={r.attrs}>
        <dt>{tr('可查看与可修改的范围')}</dt>
        <dd>{builtinRoleScope[role.id]}</dd>
      </dl>
      <div className={r.grantees}>
        <span className={r.label}>{tr('授予对象')}</span>
        <div className={styles.chips}>
          {role.grantees.map((g) => (
            <Chip key={`${g.subject.type}:${g.subject.id}`} kind={subjectTypeLabels[g.subject.type]}>
              {g.subject.name}
            </Chip>
          ))}
          {role.grantees.length === 0 && <span className={styles.none}>{EMPTY}</span>}
        </div>
      </div>
      {role.id !== 'instance_admin' && <PermissionSection groups={groups} perms={perms} readOnly />}
    </section>
  );
}
