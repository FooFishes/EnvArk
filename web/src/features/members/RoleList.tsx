import { useSuspenseQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { type MouseEvent, useId, useState } from 'react';
import { listRolesOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { SubjectGrant } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import { morphPath, morphSource } from '@/lib/morph';
import { buttonClass, FilterChip, layout, SearchInput, Tag } from '@/ui';
import { useMembersAccess, useMeta } from './access';
import { builtinRoleNames, builtinRoleScope } from './labels';
import styles from './Members.module.css';
import { permissionSummary } from './permissions';
import { MembersFrame, matchesFilter, Pager, paginate } from './ui';

export type RoleKind = 'builtin' | 'custom';

export interface RoleListSearch {
  q?: string;
  kind?: RoleKind;
  page?: number;
}

interface Row {
  id: string;
  name: string;
  builtin: boolean;
  scope: string;
  grantees: string;
}

export function granteeNames(grantees: SubjectGrant[]): string {
  return grantees.map((g) => g.subject.name).join(tr('、'));
}

/** 身份: built-in roles, read only, and the organization's custom roles. */
export function RoleList({
  org,
  search,
  onSearchChange,
}: {
  org: string;
  search: RoleListSearch;
  onSearchChange: (next: Partial<RoleListSearch>) => void;
}) {
  const navigate = useNavigate();
  const filterId = useId();
  const meta = useMeta();
  const access = useMembersAccess(org);
  const { data } = useSuspenseQuery(listRolesOptions({ path: { org } }));
  const [text, setText] = useState(search.q ?? '');
  const edit = access.roles === 'edit';

  const all: Row[] = [
    ...data.builtin.map((r) => ({
      id: r.id,
      name: builtinRoleNames[r.id] ?? r.id,
      builtin: true,
      scope: builtinRoleScope[r.id] ?? '',
      grantees: granteeNames(r.grantees),
    })),
    ...data.custom.map((r) => ({
      id: r.id,
      name: r.name,
      builtin: false,
      scope: permissionSummary(r.permissions, meta),
      grantees: granteeNames(r.grantees),
    })),
  ];
  const matched = all.filter((r) => matchesFilter(text, r.name, r.grantees));
  const builtin = matched.filter((r) => r.builtin);
  const custom = matched.filter((r) => !r.builtin);
  const shown = search.kind === 'builtin' ? builtin : search.kind === 'custom' ? custom : matched;
  const { rows, pages, current } = paginate(shown, search.page ?? 1);

  const onRowClick = (e: MouseEvent, role: string) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void navigate({ to: '/o/$org/members/roles/$role', params: { org, role } });
  };

  return (
    <MembersFrame
      org={org}
      current="roles"
      label={tr('身份')}
      action={
        edit && (
          <Link
            to="/o/$org/members/roles/new"
            params={{ org }}
            className={buttonClass({ variant: 'primary' })}
          >
            {tr('新建身份')}
          </Link>
        )
      }
    >
      <div className={styles.toolbar}>
        <label className="sr-only" htmlFor={filterId}>
          {tr('筛选身份')}
        </label>
        <SearchInput
          id={filterId}
          className={styles.filter}
          placeholder={tr('筛选身份')}
          autoComplete="off"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            onSearchChange({ q: e.target.value || undefined, page: undefined });
          }}
        />
        <FilterChip
          pressed={!search.kind}
          onClick={() => onSearchChange({ kind: undefined, page: undefined })}
        >
          {tr('全部（{count}）', { count: matched.length })}
        </FilterChip>
        <FilterChip
          pressed={search.kind === 'builtin'}
          onClick={() => onSearchChange({ kind: 'builtin', page: undefined })}
        >
          {tr('内置（{count}）', { count: builtin.length })}
        </FilterChip>
        <FilterChip
          pressed={search.kind === 'custom'}
          onClick={() => onSearchChange({ kind: 'custom', page: undefined })}
        >
          {tr('自定义（{count}）', { count: custom.length })}
        </FilterChip>
      </div>
      <div className={styles.scroll}>
        <table className={clsx(layout.table, styles.table, styles.tallRows)}>
          <thead>
            <tr>
              <th scope="col" className={styles.w20}>
                {tr('身份||one')}
              </th>
              <th scope="col" className={styles.w50}>
                {tr('可查看与可修改的范围')}
              </th>
              <th scope="col" className={styles.w20}>
                {tr('授予对象')}
              </th>
              <th scope="col" className={styles.w10}>
                <span className="sr-only">{tr('操作')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id} className={layout.rowLink} onClick={(e) => onRowClick(e, r.id)}>
                <th scope="row">
                  <span className={styles.nameLine}>
                    <Link
                      to="/o/$org/members/roles/$role"
                      params={{ org, role: r.id }}
                      className={clsx(styles.link, styles.name)}
                      {...morphSource(morphPath(org, 'members', 'roles', r.id))}
                    >
                      {r.name}
                    </Link>
                    {r.builtin && <Tag variant="quiet">{tr('内置')}</Tag>}
                  </span>
                </th>
                <td className={r.scope ? undefined : styles.none} title={r.scope}>
                  {r.scope || EMPTY}
                </td>
                <td className={r.grantees ? undefined : styles.none} title={r.grantees}>
                  {r.grantees || EMPTY}
                </td>
                <td className={styles.right}>
                  {!r.builtin && edit ? (
                    <Link
                      to="/o/$org/members/roles/$role"
                      params={{ org, role: r.id }}
                      className={buttonClass({ size: 'sm', variant: 'secondary' })}
                    >
                      {tr('编辑')}
                    </Link>
                  ) : (
                    <Tag variant="weak">{tr('只读')}</Tag>
                  )}
                </td>
              </tr>
            ))}
            {rows.length === 0 && (
              <tr>
                <td colSpan={4} className={styles.none}>
                  {tr('没有匹配的身份')}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <Pager page={current} pages={pages} onPage={(page) => onSearchChange({ page })} />
    </MembersFrame>
  );
}
