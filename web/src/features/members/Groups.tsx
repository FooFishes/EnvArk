import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
  useSuspenseQuery,
} from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { Users } from 'lucide-react';
import { type FormEvent, useId, useState } from 'react';
import {
  addGroupMemberMutation,
  deleteGroupMutation,
  getGroupOptions,
  grantRoleMutation,
  listGroupsOptions,
  listMembersOptions,
  listRolesOptions,
  removeGroupMemberMutation,
  revokeRoleMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Grant, GroupSummary } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import {
  Button,
  buttonClass,
  ConfirmDialog,
  EmptyState,
  Field,
  layout,
  Menu,
  MenuItem,
  SearchInput,
  Tag,
  useToast,
} from '@/ui';
import { invalidateMembers, useMembersAccess } from './access';
import { memberError, memberFieldError } from './errors';
import { NewGroupDialog, RenameGroupDialog } from './GroupDialogs';
import g from './Groups.module.css';
import { actionLabels, builtinRoleNames, grantableBuiltins, roleName } from './labels';
import styles from './Members.module.css';
import { roleNames } from './UserList';
import { UserSuggest } from './UserSuggest';
import {
  Avatar,
  longDate,
  MembersFrame,
  matchesFilter,
  Pager,
  paginate,
  ScopeView,
  SectionHead,
  useEnvColors,
} from './ui';

export interface GroupsSearch {
  q?: string;
  /** The selected group's id. */
  group?: string;
  page?: number;
}

/** 用户组: the list on the left, the selected group on the right. */
export function Groups({
  org,
  search,
  onSearchChange,
}: {
  org: string;
  search: GroupsSearch;
  onSearchChange: (next: Partial<GroupsSearch>) => void;
}) {
  const filterId = useId();
  const access = useMembersAccess(org);
  const { data } = useSuspenseQuery(listGroupsOptions({ path: { org } }));
  const [text, setText] = useState(search.q ?? '');
  const [creating, setCreating] = useState(false);

  const matched = data.groups.filter((x) => matchesFilter(text, x.name, x.description));
  const { rows, pages, current } = paginate(matched, search.page ?? 1);
  const selected = data.groups.find((x) => x.id === search.group) ?? rows[0] ?? data.groups[0];
  const edit = access.groups === 'edit';
  // Fetched here, so switching groups keeps them.
  const color = useEnvColors(org);
  const { data: members } = useQuery({
    ...listMembersOptions({ path: { org } }),
    enabled: edit && access.users !== 'none',
  });
  const { data: roles } = useQuery({
    ...listRolesOptions({ path: { org } }),
    enabled: access.roles === 'edit',
  });

  const newButton = (size: 'md' | 'lg') =>
    edit && (
      <Button variant="primary" size={size} onClick={() => setCreating(true)}>
        {tr('新建用户组')}
      </Button>
    );

  return (
    <MembersFrame
      org={org}
      current="groups"
      label={tr('用户组')}
      action={edit ? data.groups.length > 0 && newButton('md') : <Tag variant="weak">{tr('只读')}</Tag>}
    >
      {data.groups.length === 0 ? (
        <div className={styles.empty}>
          <EmptyState
            icon={<Users size={22} strokeWidth={1.8} />}
            title={tr('暂无用户组')}
            action={newButton('lg')}
          />
        </div>
      ) : (
        <div className={g.split}>
          <div className={g.list}>
            <div className={g.listHead}>
              <label className="sr-only" htmlFor={filterId}>
                {tr('筛选用户组')}
              </label>
              <SearchInput
                id={filterId}
                className={g.listFilter}
                placeholder={tr('筛选用户组')}
                autoComplete="off"
                value={text}
                onChange={(e) => {
                  setText(e.target.value);
                  onSearchChange({ q: e.target.value || undefined, page: undefined });
                }}
              />
              <span className={styles.meta}>{tr('{count} 个用户组', { count: matched.length })}</span>
            </div>
            <div className={styles.scroll}>
              <table className={clsx(layout.table, styles.table)}>
                <thead>
                  <tr>
                    <th scope="col" className={styles.w34}>
                      {tr('用户组||one')}
                    </th>
                    <th scope="col" className={styles.w22}>
                      {tr('成员')}
                    </th>
                    <th scope="col" className={styles.w22}>
                      {tr('身份')}
                    </th>
                    <th scope="col" className={styles.w22}>
                      {tr('路径策略||short')}
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((x) => (
                    <GroupRow
                      key={x.id}
                      group={x}
                      selected={x.id === selected?.id}
                      onSelect={() => onSearchChange({ group: x.id })}
                      org={org}
                    />
                  ))}
                  {rows.length === 0 && (
                    <tr>
                      <td colSpan={4} className={styles.none}>
                        {tr('没有匹配的用户组')}
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
            <Pager page={current} pages={pages} onPage={(page) => onSearchChange({ page })} />
          </div>
          {selected && (
            <GroupDetail
              key={selected.id}
              org={org}
              id={selected.id}
              users={(members?.members ?? []).map((m) => m.username)}
              customRoles={(roles?.custom ?? []).map((r) => ({ id: r.id, name: r.name }))}
              color={color}
              onDeleted={() => onSearchChange({ group: undefined })}
            />
          )}
        </div>
      )}
      {edit && (
        <NewGroupDialog
          org={org}
          open={creating}
          onOpenChange={setCreating}
          onCreated={(x) => onSearchChange({ group: x.group.id, q: undefined, page: undefined })}
        />
      )}
    </MembersFrame>
  );
}

function GroupRow({
  org,
  group,
  selected,
  onSelect,
}: {
  org: string;
  group: GroupSummary;
  selected: boolean;
  onSelect: () => void;
}) {
  return (
    <tr
      className={clsx(layout.rowLink, selected && g.selected)}
      aria-selected={selected}
      onClick={(e) => {
        if (!(e.target as HTMLElement).closest('a')) onSelect();
      }}
    >
      <th scope="row">
        <Link
          to="/o/$org/members/groups"
          params={{ org }}
          search={(prev) => ({ ...prev, group: group.id })}
          replace
          className={clsx(styles.link, styles.name)}
          aria-current={selected ? 'true' : undefined}
        >
          {group.name}
        </Link>
      </th>
      <td className={layout.count}>{group.member_count}</td>
      <td className={layout.count}>{group.role_count}</td>
      <td className={layout.count}>{group.policy_count}</td>
    </tr>
  );
}

/** One group: its members, the roles and path policies granted to it. */
function GroupDetail({
  org,
  id,
  users,
  customRoles,
  color,
  onDeleted,
}: {
  org: string;
  id: string;
  /** Every username in the organization, for 添加成员. */
  users: string[];
  customRoles: { id: string; name: string }[];
  color: (project: string, env: string) => string;
  onDeleted: () => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const titleId = useId();
  const access = useMembersAccess(org);
  const edit = access.groups === 'edit';
  const { data } = useQuery({
    ...getGroupOptions({ path: { org, group: id } }),
    placeholderData: keepPreviousData,
  });
  const [draft, setDraft] = useState('');
  const [renaming, setRenaming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [revoking, setRevoking] = useState<Grant | null>(null);

  const refresh = () => invalidateMembers(qc);
  const add = useMutation({ ...addGroupMemberMutation(), onSuccess: () => void refresh() });
  const remove = useMutation({ ...removeGroupMemberMutation(), onSuccess: () => void refresh() });
  const grant = useMutation({ ...grantRoleMutation(), onSuccess: () => void refresh() });
  const revoke = useMutation({ ...revokeRoleMutation(), onSuccess: () => void refresh() });
  const del = useMutation(deleteGroupMutation());

  if (!data) return <div className={g.detail} />;
  const group = data.group;
  const inGroup = new Set(data.members.map((m) => m.username));
  const suggestions = users.filter((u) => !inGroup.has(u));
  const granted = new Set(data.roles.map((r) => r.role.id));
  const roleChoices = [
    ...grantableBuiltins.map((x) => ({ id: x, name: builtinRoleNames[x] ?? x })),
    ...customRoles,
  ].filter((r) => !granted.has(r.id));

  const submitAdd = (e?: FormEvent) => {
    e?.preventDefault();
    const user = draft.trim();
    if (!user) return;
    remove.reset();
    add.mutate(
      { path: { org, group: id }, body: { user } },
      {
        onSuccess: () => {
          setDraft('');
          toast(tr('已把 {user} 加入 {name}', { user, name: group.name }));
        },
      },
    );
  };

  const addError = memberFieldError(add.error, 'body.user') ?? memberError(add.error);
  const sectionError = memberError(remove.error ?? grant.error);
  const deleteText = deleteDescription(group);

  return (
    <section className={g.detail} aria-labelledby={titleId}>
      <div className={g.detailHead}>
        <h2 id={titleId} className={g.title}>
          {group.name}
        </h2>
        <span className={styles.meta}>{tr('{memberCount} 名成员', { memberCount: group.member_count })}</span>
        <span className={layout.spacer} />
        {edit && (
          <>
            <Button onClick={() => setRenaming(true)}>{tr('重命名')}</Button>
            <Button variant="dangerText" onClick={() => setDeleting(true)}>
              {tr('删除用户组')}
            </Button>
          </>
        )}
      </div>
      {edit && (
        <form className={g.addRow} onSubmit={submitAdd}>
          <Field label={tr('添加成员')} error={addError} className={g.addField}>
            {({ id: inputId, describedBy, invalid }) => (
              <UserSuggest
                id={inputId}
                value={draft}
                users={suggestions}
                invalid={invalid}
                aria-describedby={describedBy}
                placeholder={tr('输入用户名')}
                onChange={(v) => {
                  setDraft(v);
                  add.reset();
                }}
              />
            )}
          </Field>
          <Button type="submit" variant="secondary" pending={add.isPending} disabled={!draft.trim()}>
            {tr('添加')}
          </Button>
        </form>
      )}
      {sectionError && (
        <p role="alert" className={styles.error}>
          {sectionError}
        </p>
      )}
      <div className={styles.scroll}>
        <table className={clsx(layout.table, styles.table)}>
          <thead>
            <tr>
              <th scope="col" className={styles.w30}>
                {tr('用户||one')}
              </th>
              <th scope="col" className={styles.w30}>
                {tr('身份')}
              </th>
              <th scope="col" className={styles.w22}>
                {tr('加入时间')}
              </th>
              <th scope="col" className={styles.w18}>
                <span className="sr-only">{tr('操作')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {data.members.map((m) => (
              <tr key={m.id}>
                <th scope="row">
                  {access.users !== 'none' ? (
                    <Link
                      to="/o/$org/members/users/$user"
                      params={{ org, user: m.username }}
                      className={clsx(styles.userCell, styles.link, styles.name)}
                    >
                      <Avatar name={m.username} muted={m.disabled} />
                      {m.username}
                    </Link>
                  ) : (
                    <span className={clsx(styles.userCell, styles.name)}>
                      <Avatar name={m.username} muted={m.disabled} />
                      {m.username}
                    </span>
                  )}
                </th>
                <td title={roleNames(m.roles)}>{roleNames(m.roles)}</td>
                <td className={styles.meta}>{longDate(m.added_at)}</td>
                <td className={styles.right}>
                  {edit && (
                    <Button
                      size="sm"
                      pending={remove.isPending && remove.variables?.path.user === m.username}
                      onClick={() => {
                        add.reset();
                        grant.reset();
                        remove.mutate(
                          { path: { org, group: id, user: m.username } },
                          {
                            onSuccess: () =>
                              toast(
                                tr('已把 {username} 移出 {name}', { username: m.username, name: group.name }),
                              ),
                          },
                        );
                      }}
                    >
                      {tr('移出')}
                    </Button>
                  )}
                </td>
              </tr>
            ))}
            {data.members.length === 0 && (
              <tr>
                <td colSpan={4} className={styles.none}>
                  {EMPTY}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <div className={g.block}>
        <SectionHead
          label={tr('授予本组的身份')}
          action={
            access.roles === 'edit' &&
            roleChoices.length > 0 && (
              <Menu align="end" trigger={<Button size="sm">{tr('授予身份')}</Button>}>
                {roleChoices.map((r) => (
                  <MenuItem
                    key={r.id}
                    onClick={() => {
                      remove.reset();
                      grant.mutate(
                        { path: { org }, body: { role: r.id, subject_type: 'group', subject_id: id } },
                        { onSuccess: () => toast(tr('已授予身份 {name}', { name: r.name })) },
                      );
                    }}
                  >
                    {r.name}
                  </MenuItem>
                ))}
              </Menu>
            )
          }
        />
        {data.roles.length === 0 && <span className={styles.none}>{EMPTY}</span>}
        {data.roles.map((r) => (
          <div key={r.binding_id ?? r.role.id} className={g.line}>
            {access.roles !== 'none' ? (
              <Link
                to="/o/$org/members/roles/$role"
                params={{ org, role: r.role.id }}
                className={clsx(styles.link, styles.name)}
              >
                {roleName(r.role)}
              </Link>
            ) : (
              <span className={styles.name}>{roleName(r.role)}</span>
            )}
            <span className={layout.spacer} />
            {access.roles === 'edit' && r.binding_id && (
              <Button size="sm" variant="dangerText" onClick={() => setRevoking(r)}>
                {tr('收回')}
              </Button>
            )}
          </div>
        ))}
      </div>
      <div className={g.block}>
        <SectionHead
          label={tr('授予本组的路径策略')}
          action={
            access.policies === 'edit' && (
              <Link
                to="/o/$org/members/policies/new"
                params={{ org }}
                search={{ subject_type: 'group', subject: id }}
                className={buttonClass({ size: 'sm' })}
              >
                {tr('新建路径策略')}
              </Link>
            )
          }
        />
        {data.policies.length === 0 && <span className={styles.none}>{EMPTY}</span>}
        {data.policies.map((p) => (
          <div key={p.id} className={g.line}>
            <span className={clsx(styles.project, g.policyProject)}>{p.project.name}</span>
            <ScopeView scope={p.scope} color={(env) => color(p.project.name, env)} />
            <span className={layout.spacer} />
            <span className={styles.meta}>{actionLabels(p.scope, p.actions).join(tr('、'))}</span>
          </div>
        ))}
        {data.policies.length > 0 && access.policies !== 'none' && (
          <Link
            to="/o/$org/members/policies"
            params={{ org }}
            search={{ q: group.name }}
            className={clsx(buttonClass({ variant: 'link' }), g.more)}
          >
            {tr('在路径策略中查看')}
          </Link>
        )}
      </div>
      <RenameGroupDialog key={group.id} org={org} group={group} open={renaming} onOpenChange={setRenaming} />
      <ConfirmDialog
        open={deleting}
        onOpenChange={(o) => {
          setDeleting(o);
          if (!o) del.reset();
        }}
        title={tr('删除用户组 {name}？', { name: group.name })}
        description={deleteText}
        confirmLabel={tr('删除用户组')}
        danger
        pending={del.isPending}
        error={memberError(del.error)}
        onConfirm={() =>
          del.mutate(
            { path: { org, group: id } },
            {
              onSuccess: () => {
                // The deleted group's own detail is not fetched again.
                void invalidateMembers(qc, getGroupOptions({ path: { org, group: id } }).queryKey);
                setDeleting(false);
                toast(tr('已删除用户组 {name}', { name: group.name }));
                onDeleted();
              },
            },
          )
        }
      />
      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={(o) => {
          if (!o) {
            setRevoking(null);
            revoke.reset();
          }
        }}
        title={revoking ? tr('收回身份 {role}？', { role: roleName(revoking.role) }) : ''}
        description={tr('{name}的 {count} 名成员将失去该身份的设置权限', {
          name: group.name,
          count: group.member_count,
        })}
        confirmLabel={tr('收回')}
        danger
        pending={revoke.isPending}
        error={memberError(revoke.error)}
        onConfirm={() => {
          if (!revoking?.binding_id) return;
          const name = roleName(revoking.role);
          revoke.mutate(
            { path: { org, binding: revoking.binding_id } },
            {
              onSuccess: () => {
                setRevoking(null);
                toast(tr('已收回身份 {name}', { name }));
              },
            },
          );
        }}
      />
    </section>
  );
}

/** What deleting a group takes with it: its grants; the accounts stay. */
function deleteDescription(group: GroupSummary): string {
  const grants: string[] = [];
  if (group.role_count > 0) grants.push(tr('{roleCount} 个身份', { roleCount: group.role_count }));
  if (group.policy_count > 0)
    grants.push(tr('{policyCount} 条路径策略', { policyCount: group.policy_count }));
  const what = grants[1] ? tr('{a}与{b}', { a: grants[0] ?? '', b: grants[1] }) : grants[0];
  if (group.member_count > 0 && what) {
    return tr('本组 {count} 名成员将失去本组授予的{what}，账号本身保留，删除后不可恢复。', {
      count: group.member_count,
      what,
    });
  }
  if (what) return tr('本组授予的{what}一起删除，删除后不可恢复。', { what });
  if (group.member_count > 0)
    return tr('本组 {count} 名成员的账号保留，删除后不可恢复。', { count: group.member_count });
  return tr('删除后不可恢复。');
}
