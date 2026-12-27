import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { Hourglass } from 'lucide-react';
import { useState } from 'react';
import { deletePolicyMutation, listPoliciesOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { Policy } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { tr } from '@/i18n';
import { dateTime, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, EmptyState, layout, Tag, useToast } from '@/ui';
import { invalidateMembers, useMembersAccess } from './access';
import { memberError } from './errors';
import { actionLabels } from './labels';
import styles from './Members.module.css';
import { SubjectLink, subjectMeta, termLabel } from './PolicyList';
import { ActionTags, MembersFrame, ScopeView, useEnvColors } from './ui';

/** The expiry time and the objects a single-use grant was used on, on hover. */
function termTitle(p: Policy): string | undefined {
  const lines = [];
  if (p.expires_at) lines.push(tr('{expiresAt} 到期', { expiresAt: dateTime(p.expires_at) }));
  if (p.used?.length) lines.push(tr('已使用：{used}', { used: p.used.join(tr('、')) }));
  return lines.length ? lines.join('\n') : undefined;
}

/** The query of temporary grants only. */
export const jitOptions = (org: string) => listPoliciesOptions({ path: { org }, query: { temporary: true } });

/** 临时授权: grants taken back at their expiry or after one use, soonest first. */
export function JitList({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const access = useMembersAccess(org);
  const color = useEnvColors(org);
  const { data } = useSuspenseQuery(jitOptions(org));
  const [revoking, setRevoking] = useState<Policy | null>(null);
  const del = useMutation({ ...deletePolicyMutation(), onSuccess: () => void invalidateMembers(qc) });
  const edit = access.jit === 'edit' || access.policies === 'edit';

  // Soonest expiry first; grants with no expiry (single use only) last.
  const rows = [...data.policies].sort(
    (a, b) =>
      (a.expires_at ? Date.parse(a.expires_at) : Number.POSITIVE_INFINITY) -
      (b.expires_at ? Date.parse(b.expires_at) : Number.POSITIVE_INFINITY),
  );

  const list = useList(rows, (p) => [p.subject.name, p.project.name, p.scope]);

  return (
    <MembersFrame
      org={org}
      current="jit"
      label={tr('临时授权')}
      action={!edit && <Tag variant="weak">{tr('只读')}</Tag>}
    >
      {rows.length === 0 ? (
        <div className={styles.empty}>
          <EmptyState icon={<Hourglass size={22} strokeWidth={1.8} />} title={tr('暂无临时授权')} />
        </div>
      ) : (
        <>
          <ListSearch label={tr('搜索临时授权')} value={list.q} onChange={list.setQuery} />
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table, styles.tallRows)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w16}>
                    {tr('授权对象')}
                  </th>
                  <th scope="col" className={styles.w14}>
                    {tr('项目')}
                  </th>
                  <th scope="col" className={styles.w20}>
                    {tr('授权范围')}
                  </th>
                  <th scope="col" className={styles.w22}>
                    {tr('动作权限')}
                  </th>
                  <th scope="col" className={styles.w16}>
                    {tr('收回||term')}
                  </th>
                  <th scope="col" className={styles.w10}>
                    {tr('授予人')}
                  </th>
                  {edit && (
                    <th scope="col" className={styles.colAction}>
                      <span className="sr-only">{tr('操作')}</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {list.rows.map((p) => (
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
                      <ActionTags scope={p.scope} actions={p.actions} />
                    </td>
                    <td title={termTitle(p)}>{termLabel(p)}</td>
                    <td className={p.created_by ? undefined : styles.none}>{p.created_by || EMPTY}</td>
                    {edit && (
                      <td className={styles.right}>
                        <Button
                          size="sm"
                          variant="dangerText"
                          aria-label={tr('提前收回{name}的临时授权', { name: p.subject.name })}
                          onClick={() => setRevoking(p)}
                        >
                          {tr('提前收回')}
                        </Button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <ListPager page={list.current} pages={list.pages} onPage={list.setPage} />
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
        title={revoking ? tr('提前收回{name}的临时授权？', { name: revoking.subject.name }) : ''}
        description={
          revoking
            ? tr('{name}将立即失去{project}中{scope}的{actions}权限。', {
                name: revoking.subject.name,
                project: revoking.project.name,
                scope: revoking.scope,
                actions: actionLabels(revoking.scope, revoking.actions).join(tr('、')),
              })
            : undefined
        }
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
                toast(tr('已收回{name}的临时授权', { name }));
              },
            },
          );
        }}
      />
    </MembersFrame>
  );
}
