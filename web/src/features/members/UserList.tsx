import { useSuspenseQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { type MouseEvent, useId, useState } from 'react';
import { listMembersOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { Grant } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { EMPTY, relativeTime } from '@/lib/format';
import { morphPath, morphSource } from '@/lib/morph';
import { Button, FilterChip, layout, SearchInput, Tag } from '@/ui';
import { AddUserDialog } from './AddUserDialog';
import { useMembersAccess } from './access';
import { mfaText, roleName } from './labels';
import styles from './Members.module.css';
import { PendingInvitations } from './PendingInvitations';
import { Avatar, MembersFrame, matchesFilter, Pager, paginate } from './ui';

export type UserFilter = 'no_mfa' | 'disabled';

export interface UserListSearch {
  q?: string;
  filter?: UserFilter;
  page?: number;
}

/** Role names of a user, each once: 组织管理员、发版负责人. */
export function roleNames(grants: Grant[]): string {
  return [...new Set(grants.map((g) => roleName(g.role)))].join(tr('、'));
}

/** 用户: everyone in the organization with roles, groups, second factor and status. */
export function UserList({
  org,
  search,
  onSearchChange,
}: {
  org: string;
  search: UserListSearch;
  onSearchChange: (next: Partial<UserListSearch>) => void;
}) {
  const navigate = useNavigate();
  const filterId = useId();
  const access = useMembersAccess(org);
  const { data } = useSuspenseQuery(listMembersOptions({ path: { org } }));
  // The input keeps its own text so typing never waits for the address to update.
  const [text, setText] = useState(search.q ?? '');
  const [adding, setAdding] = useState(false);

  const matched = data.members.filter((m) => matchesFilter(text, m.username, m.display_name, m.email));
  const noMfa = matched.filter((m) => m.mfa.length === 0);
  const disabled = matched.filter((m) => m.disabled);
  const shown = search.filter === 'no_mfa' ? noMfa : search.filter === 'disabled' ? disabled : matched;
  const { rows, pages, current } = paginate(shown, search.page ?? 1);

  const open = (user: string) => navigate({ to: '/o/$org/members/users/$user', params: { org, user } });
  const onRowClick = (e: MouseEvent, user: string) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void open(user);
  };

  return (
    <MembersFrame
      org={org}
      current="users"
      label={tr('用户')}
      action={
        access.users === 'edit' ? (
          <Button variant="primary" onClick={() => setAdding(true)}>
            {tr('添加用户')}
          </Button>
        ) : (
          <Tag variant="weak">{tr('只读')}</Tag>
        )
      }
    >
      <div className={styles.toolbar}>
        <label className="sr-only" htmlFor={filterId}>
          {tr('筛选用户')}
        </label>
        <SearchInput
          id={filterId}
          className={styles.filter}
          placeholder={tr('筛选用户')}
          autoComplete="off"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            onSearchChange({ q: e.target.value || undefined, page: undefined });
          }}
        />
        <FilterChip
          pressed={!search.filter}
          onClick={() => onSearchChange({ filter: undefined, page: undefined })}
        >
          {tr('全部（{count}）', { count: matched.length })}
        </FilterChip>
        <FilterChip
          pressed={search.filter === 'no_mfa'}
          onClick={() => onSearchChange({ filter: 'no_mfa', page: undefined })}
        >
          {tr('未绑定两步验证（{count}）', { count: noMfa.length })}
        </FilterChip>
        <FilterChip
          pressed={search.filter === 'disabled'}
          onClick={() => onSearchChange({ filter: 'disabled', page: undefined })}
        >
          {tr('已停用（{count}）', { count: disabled.length })}
        </FilterChip>
      </div>
      <PendingInvitations org={org} canEdit={access.users === 'edit'} />
      <div className={styles.scroll}>
        <table className={clsx(layout.table, styles.table, styles.tallRows)}>
          <thead>
            <tr>
              <th scope="col" className={styles.w22}>
                {tr('用户||one')}
              </th>
              <th scope="col" className={styles.w25}>
                {tr('身份')}
              </th>
              <th scope="col" className={styles.w18}>
                {tr('用户组')}
              </th>
              <th scope="col" className={styles.w11}>
                {tr('两步验证||short')}
              </th>
              <th scope="col" className={styles.w10}>
                {tr('状态')}
              </th>
              <th scope="col" className={styles.w14}>
                {tr('最近登录')}
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((m) => {
              const mfa = mfaText(m.mfa);
              return (
                <tr key={m.id} className={layout.rowLink} onClick={(e) => onRowClick(e, m.username)}>
                  <th scope="row">
                    <Link
                      to="/o/$org/members/users/$user"
                      params={{ org, user: m.username }}
                      className={clsx(styles.userCell, styles.link)}
                    >
                      <Avatar name={m.username} muted={m.disabled} />
                      <span className={styles.userText}>
                        <span
                          className={styles.name}
                          {...morphSource(morphPath(org, 'members', 'users', m.username))}
                        >
                          {m.username}
                        </span>
                        {m.email && <span className={styles.meta}>{m.email}</span>}
                      </span>
                    </Link>
                  </th>
                  <td title={roleNames(m.roles)}>{roleNames(m.roles)}</td>
                  <td className={m.groups.length ? undefined : styles.none}>
                    {m.groups.length ? m.groups.map((g) => g.name).join(tr('、')) : EMPTY}
                  </td>
                  <td className={mfa ? undefined : styles.none}>{mfa ?? tr('未绑定')}</td>
                  <td>{m.disabled ? <Tag variant="weak">{tr('已停用')}</Tag> : <Tag>{tr('正常')}</Tag>}</td>
                  <td className={m.disabled || !m.last_login_at ? styles.none : undefined}>
                    {relativeTime(m.last_login_at)}
                  </td>
                </tr>
              );
            })}
            {rows.length === 0 && (
              <tr>
                <td colSpan={6} className={styles.none}>
                  {tr('没有匹配的用户')}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <Pager page={current} pages={pages} onPage={(page) => onSearchChange({ page })} />
      {access.users === 'edit' && <AddUserDialog org={org} open={adding} onOpenChange={setAdding} />}
    </MembersFrame>
  );
}
