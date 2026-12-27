import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { KeyRound } from 'lucide-react';
import { useId, useState } from 'react';
import { deletePolicyMutation, listPoliciesOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { Policy } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { dateTime, untilLabel } from '@/lib/format';
import {
  Button,
  buttonClass,
  ConfirmDialog,
  EmptyState,
  FilterChip,
  layout,
  SearchInput,
  Tag,
  useToast,
} from '@/ui';
import { invalidateMembers, useMembersAccess } from './access';
import { memberError } from './errors';
import { actionLabels, subjectTypeLabels } from './labels';
import styles from './Members.module.css';
import { machineKindLabels } from './machines/labels';
import { MachineLink } from './machines/MachineLink';
import { ActionTags, MembersFrame, matchesFilter, Pager, paginate, ScopeView, useEnvColors } from './ui';

export type PolicySubjectFilter = 'group' | 'user' | 'machine';

export interface PolicyListSearch {
  q?: string;
  type?: PolicySubjectFilter;
  page?: number;
}

/** 路径策略: every grant of keys inside projects, with who holds it. */
export function PolicyList({
  org,
  search,
  onSearchChange,
}: {
  org: string;
  search: PolicyListSearch;
  onSearchChange: (next: Partial<PolicyListSearch>) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const filterId = useId();
  const access = useMembersAccess(org);
  const color = useEnvColors(org);
  const { data } = useSuspenseQuery(listPoliciesOptions({ path: { org } }));
  const [text, setText] = useState(search.q ?? '');
  const [revoking, setRevoking] = useState<Policy | null>(null);
  const del = useMutation({ ...deletePolicyMutation(), onSuccess: () => void invalidateMembers(qc) });
  const edit = access.policies === 'edit';

  const matched = data.policies.filter((p) => matchesFilter(text, p.subject.name, p.project.name));
  const groups = matched.filter((p) => p.subject.type === 'group');
  const users = matched.filter((p) => p.subject.type === 'user');
  const machines = matched.filter((p) => p.subject.type === 'machine');
  const byType = { group: groups, user: users, machine: machines };
  const shown = search.type ? byType[search.type] : matched;
  const { rows, pages, current } = paginate(shown, search.page ?? 1);

  const newButton = (size: 'md' | 'lg') =>
    edit && (
      <Link
        to="/o/$org/members/policies/new"
        params={{ org }}
        className={buttonClass({ variant: 'primary', size })}
      >
        {tr('新建路径策略')}
      </Link>
    );

  return (
    <MembersFrame
      org={org}
      current="policies"
      label={tr('路径策略')}
      action={edit ? data.policies.length > 0 && newButton('md') : <Tag variant="weak">{tr('只读')}</Tag>}
    >
      {data.policies.length === 0 ? (
        <div className={styles.empty}>
          <EmptyState
            icon={<KeyRound size={22} strokeWidth={1.8} />}
            title={tr('暂无路径策略')}
            action={newButton('lg')}
          />
        </div>
      ) : (
        <>
          <div className={styles.toolbar}>
            <label className="sr-only" htmlFor={filterId}>
              {tr('筛选授权对象或项目')}
            </label>
            <SearchInput
              id={filterId}
              className={styles.filter}
              placeholder={tr('筛选授权对象或项目')}
              autoComplete="off"
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                onSearchChange({ q: e.target.value || undefined, page: undefined });
              }}
            />
            <FilterChip
              pressed={!search.type}
              onClick={() => onSearchChange({ type: undefined, page: undefined })}
            >
              {tr('全部（{count}）', { count: matched.length })}
            </FilterChip>
            <FilterChip
              pressed={search.type === 'group'}
              onClick={() => onSearchChange({ type: 'group', page: undefined })}
            >
              {tr('用户组（{count}）', { count: groups.length })}
            </FilterChip>
            <FilterChip
              pressed={search.type === 'user'}
              onClick={() => onSearchChange({ type: 'user', page: undefined })}
            >
              {tr('用户（{count}）', { count: users.length })}
            </FilterChip>
            {(access.machines !== 'none' || machines.length > 0) && (
              <FilterChip
                pressed={search.type === 'machine'}
                onClick={() => onSearchChange({ type: 'machine', page: undefined })}
              >
                {tr('机器身份（{count}）', { count: machines.length })}
              </FilterChip>
            )}
          </div>
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table, styles.tallRows)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w18}>
                    {tr('授权对象')}
                  </th>
                  <th scope="col" className={styles.w16}>
                    {tr('项目')}
                  </th>
                  <th scope="col" className={styles.w22}>
                    {tr('授权范围')}
                  </th>
                  <th scope="col" className={styles.w36}>
                    {tr('动作权限')}
                  </th>
                  <th scope="col" className={styles.w10}>
                    <span className="sr-only">{tr('操作')}</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((p) => (
                  <tr key={p.id}>
                    <th scope="row">
                      <span className={styles.stack}>
                        <SubjectLink org={org} policy={p} />
                        <span className={styles.meta}>{subjectMeta(p)}</span>
                      </span>
                    </th>
                    <td className={styles.project}>{p.project.name}</td>
                    <td>
                      <ScopeView scope={p.scope} color={(env) => color(p.project.name, env)} />
                    </td>
                    <td>
                      <span className={styles.stack}>
                        <ActionTags scope={p.scope} actions={p.actions} />
                        {isTemporary(p) && (
                          <span
                            className={styles.meta}
                            title={p.expires_at ? dateTime(p.expires_at) : undefined}
                          >
                            {tr('临时授权：{p}', { p: termLabel(p) })}
                          </span>
                        )}
                      </span>
                    </td>
                    <td className={styles.right}>
                      {edit && (
                        <Button size="sm" variant="dangerText" onClick={() => setRevoking(p)}>
                          {tr('收回')}
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
                {rows.length === 0 && (
                  <tr>
                    <td colSpan={5} className={styles.none}>
                      {tr('没有匹配的路径策略')}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <Pager page={current} pages={pages} onPage={(page) => onSearchChange({ page })} />
        </>
      )}
      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={(o) => {
          if (!o) {
            setRevoking(null);
            del.reset();
          }
        }}
        title={revoking ? tr('收回{name}的路径策略？', { name: revoking.subject.name }) : ''}
        description={revoking ? revokeDescription(revoking) : undefined}
        confirmLabel={tr('收回')}
        danger
        pending={del.isPending}
        error={memberError(del.error)}
        onConfirm={() => {
          if (!revoking) return;
          const name = revoking.subject.name;
          del.mutate(
            { path: { org, policy: revoking.id } },
            {
              onSuccess: () => {
                setRevoking(null);
                toast(tr('已收回{name}的路径策略', { name }));
              },
            },
          );
        }}
      />
    </MembersFrame>
  );
}

function revokeDescription(p: Policy): string {
  const actions = actionLabels(p.scope, p.actions).join(tr('、'));
  return tr('{name}将失去{project}中{scope}的{actions}权限。', {
    name: p.subject.name,
    project: p.project.name,
    scope: p.scope,
    actions,
  });
}

/** A temporary grant (临时授权) is taken back at its expiry or after one use. */
export const isTemporary = (p: Policy) => Boolean(p.expires_at) || p.single_use;

/** When a temporary grant is taken back: 2 天后到期，单次有效. */
export function termLabel(p: Policy): string {
  const parts = [];
  if (p.expires_at) parts.push(tr('{expiresAt}到期', { expiresAt: untilLabel(p.expires_at) }));
  if (p.single_use)
    parts.push(
      p.objects !== undefined
        ? tr('单次有效，已使用 {count} / {objects}', { count: p.used?.length ?? 0, objects: p.objects })
        : tr('单次有效'),
    );
  return parts.join(tr('，'));
}

/** 用户组, 用户, or the kind of machine identity: AppRole, OIDC 信任规则. */
export function subjectMeta(p: Policy): string {
  if (p.subject.type === 'machine' && p.subject.kind) return machineKindLabels[p.subject.kind];
  return subjectTypeLabels[p.subject.type] ?? p.subject.type;
}

export function SubjectLink({ org, policy }: { org: string; policy: Policy }) {
  const access = useMembersAccess(org);
  const s = policy.subject;
  if (s.type === 'machine' && s.kind && access.machines !== 'none') {
    return <MachineLink org={org} id={s.id} name={s.name} kind={s.kind} />;
  }
  if (s.type === 'user' && access.users !== 'none') {
    return (
      <Link
        to="/o/$org/members/users/$user"
        params={{ org, user: s.name }}
        className={clsx(styles.link, styles.name)}
      >
        {s.name}
      </Link>
    );
  }
  if (s.type === 'group' && access.groups !== 'none') {
    return (
      <Link
        to="/o/$org/members/groups"
        params={{ org }}
        search={{ group: s.id }}
        className={clsx(styles.link, styles.name)}
      >
        {s.name}
      </Link>
    );
  }
  return <span className={styles.name}>{s.name}</span>;
}
