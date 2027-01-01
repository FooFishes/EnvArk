import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type ReactNode, useId, useState } from 'react';
import {
  listAgentsOptions,
  listAgentsQueryKey,
  revokeAgentMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { AgentProject, AuthorizedAgent } from '@/api/gen/types.gen';
import { AgentIcon } from '@/features/agents/AuthorizePage';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY, relativeTime } from '@/lib/format';
import { Button, ConfirmDialog, layout, Tag, useToast } from '@/ui';
import styles from './Profile.module.css';

/** payment-api（dev、qa）, or the name alone for every environment. */
const projectText = (p: AgentProject) =>
  p.environments
    ? tr('{project}（{environments}）', {
        project: p.project,
        environments: p.environments.join(tr('、')),
      })
    : p.project;

/** 已授权的 Agent: who works on the user's behalf over MCP and where, each revocable. */
export function Agents() {
  const headingId = useId();
  const qc = useQueryClient();
  const toast = useToast();
  const { data, isPending, error } = useQuery(listAgentsOptions());
  const [revoking, setRevoking] = useState<AuthorizedAgent | null>(null);

  const revoke = useMutation({
    ...revokeAgentMutation(),
    onSuccess: () => {
      setRevoking(null);
      void qc.invalidateQueries({ queryKey: listAgentsQueryKey() });
      toast(tr('已撤销 Agent 授权'));
    },
  });

  const agents = data?.agents ?? [];
  let placeholder: ReactNode = null;
  if (error) {
    placeholder = <span className={layout.errorText}>{errorMessage(error)}</span>;
  } else if (!isPending && agents.length === 0) {
    placeholder = EMPTY;
  }

  return (
    <section className={styles.section} aria-labelledby={headingId}>
      <div className={styles.sectionHead}>
        <h2 id={headingId} className={styles.sectionTitle}>
          {tr('已授权的 Agent')}
        </h2>
        <span className={styles.tileMeta}>{tr('通过 MCP 以你的身份操作，看不到密钥的值')}</span>
      </div>
      {placeholder && <p className={layout.muted}>{placeholder}</p>}
      <ul className={styles.tiles}>
        {agents.map((a) => {
          const where = a.projects ? a.projects.map(projectText).join(tr('、')) : tr('全部项目');
          return (
            <li key={a.id} className={styles.tile}>
              <span className={styles.tileIcon}>
                <AgentIcon host={a.host} size={18} />
              </span>
              <div className={styles.tileText}>
                <span className={styles.tileName} title={a.host ?? a.name}>
                  {a.name} <Tag variant="weak">{a.write ? tr('可写入') : tr('只读')}</Tag>
                  {a.manage && (
                    <>
                      {' '}
                      <Tag variant="weak">{tr('可管理组织')}</Tag>
                    </>
                  )}
                </span>
                <span className={styles.tileMeta} title={where}>
                  {a.org_name} · {where || tr('项目均已删除')}
                </span>
                <span className={styles.tileMeta}>
                  <span>
                    {tr('最近使用于')}{' '}
                    <time dateTime={a.last_used_at} title={dateTime(a.last_used_at)}>
                      {relativeTime(a.last_used_at)}
                    </time>
                  </span>
                </span>
              </div>
              <Button size="sm" variant="dangerText" onClick={() => setRevoking(a)}>
                {tr('撤销')}
              </Button>
            </li>
          );
        })}
      </ul>
      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={(o) => {
          if (!o) {
            setRevoking(null);
            revoke.reset();
          }
        }}
        title={tr('撤销 {name} 的授权？', { name: revoking?.name ?? '' })}
        description={tr('撤销后它立即无法访问 EnvArk，等你填写或确认的请求一并失效；再次使用需重新授权')}
        confirmLabel={tr('撤销')}
        danger
        pending={revoke.isPending}
        error={revoke.error ? errorMessage(revoke.error) : undefined}
        onConfirm={() => revoking && revoke.mutate({ path: { id: revoking.id } })}
      />
    </section>
  );
}
