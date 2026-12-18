import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { UserRoundKey } from 'lucide-react';
import { useState } from 'react';
import {
  listCredentialsOptions,
  listCredentialsQueryKey,
  listDatabasesOptions,
  listDatabasesQueryKey,
  revokeCredentialMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Credential, NewCredential } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { ProjectPicker, type Selection } from '@/features/project/ProjectPicker';
import { dateTime, EMPTY, relativeTime } from '@/lib/format';
import { Button, ConfirmDialog, Dialog, EmptyState, layout, Tag, useToast } from '@/ui';
import { useDatabaseProjects } from './access';
import { NewCredentialDialog, RequestDialog } from './CredentialDialogs';
import { dbError, dbMessage, gatewayProblem, kindLabels, untilLabel } from './dbLabels';
import styles from './Sync.module.css';
import { SyncTabs } from './SyncTabs';

type Open =
  | { type: 'request' }
  | { type: 'revoke'; credential: Credential }
  | { type: 'failure'; credential: Credential }
  | null;

/** 同步与轮换 › 动态凭据: temporary accounts not yet dropped. */
export function CredentialList({
  org,
  selection,
  onSelect,
}: {
  org: string;
  selection: Selection;
  onSelect: (next: Selection) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const projects = useDatabaseProjects(org);
  const names = selection.all ? [] : selection.projects;
  const { data, isPending } = useQuery(listCredentialsOptions({ path: { org }, query: { project: names } }));
  const { data: dbs } = useQuery(listDatabasesOptions({ path: { org }, query: { project: names } }));
  const list = data?.credentials ?? [];
  const requestable = (dbs?.databases ?? []).filter((d) => d.can.request && d.dynamic);
  const many = selection.all || names.length > 1;
  const [open, setOpen] = useState<Open>(null);
  const [created, setCreated] = useState<NewCredential>();
  const close = () => setOpen(null);

  const revoke = useMutation({
    ...revokeCredentialMutation(),
    onSuccess: () => {
      const name = open?.type === 'revoke' ? open.credential.username : '';
      close();
      toast(`已收回临时账号 ${name}`);
      void qc.invalidateQueries({ queryKey: listCredentialsQueryKey({ path: { org } }) });
      void qc.invalidateQueries({ queryKey: listDatabasesQueryKey({ path: { org } }) });
    },
  });

  const add = requestable.length > 0 && (
    <Button variant="primary" onClick={() => setOpen({ type: 'request' })}>
      申请动态凭据
    </Button>
  );
  const actions = list.some((c) => c.can.revoke);

  const rowsShown = useList(list, (c) => [c.username, c.database, c.project, c.requester]);
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label="动态凭据" data-surface>
      <div className={styles.frameHead}>
        <SyncTabs org={org} current="credentials" projects={names} />
        {list.length > 0 && (
          <ListSearch inline label="搜索临时账号" value={rowsShown.q} onChange={rowsShown.setQuery} />
        )}
        <span className={layout.spacer} />
        {list.length > 0 && add}
      </div>
      {projects.visible.length > 1 && (
        <div className={styles.toolbar}>
          <ProjectPicker projects={projects.visible} value={selection} onChange={onSelect} />
        </div>
      )}

      {!isPending && list.length === 0 ? (
        <EmptyState
          icon={<UserRoundKey size={22} strokeWidth={1.6} />}
          title="暂无临时账号"
          action={add || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                {many && <th scope="col">项目</th>}
                <th scope="col">账号</th>
                <th scope="col">数据库连接</th>
                <th scope="col">申请人</th>
                <th scope="col">申请时间</th>
                <th scope="col">到期</th>
                {actions && (
                  <th scope="col" className={styles.colActions}>
                    <span className="sr-only">操作</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {rowsShown.rows.map((c) => (
                <tr key={c.id}>
                  {many && <td className={styles.project}>{c.project}</td>}
                  <th scope="row" className={styles.name}>
                    {c.username}
                  </th>
                  <td>
                    <span className={styles.mono}>{c.database}</span>
                    <span className={styles.meta}> {kindLabels[c.database_kind]}</span>
                  </td>
                  <td>{c.requester}</td>
                  <td title={dateTime(c.created_at)}>{relativeTime(c.created_at)}</td>
                  <td>
                    <Status credential={c} onFailure={() => setOpen({ type: 'failure', credential: c })} />
                  </td>
                  {actions && (
                    <td>
                      {c.can.revoke && (
                        <div className={styles.rowActions}>
                          <Button
                            size="sm"
                            variant="dangerText"
                            aria-label={`提前收回 ${c.username}`}
                            onClick={() => {
                              revoke.reset();
                              setOpen({ type: 'revoke', credential: c });
                            }}
                          >
                            提前收回
                          </Button>
                        </div>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          <ListPager page={rowsShown.current} pages={rowsShown.pages} onPage={rowsShown.setPage} />
        </div>
      )}

      <RequestDialog
        org={org}
        open={open?.type === 'request'}
        databases={requestable}
        onOpenChange={(o) => !o && close()}
        onCreated={setCreated}
      />
      <NewCredentialDialog credential={created} onClose={() => setCreated(undefined)} />
      <ConfirmDialog
        open={open?.type === 'revoke'}
        onOpenChange={(o) => !o && close()}
        title={open?.type === 'revoke' ? `提前收回 ${open.credential.username}？` : ''}
        description="EnvArk 结束这个账号的连接，并从数据库中删除账号。"
        confirmLabel="收回"
        danger
        pending={revoke.isPending}
        error={revoke.isError ? dbError(revoke.error) : undefined}
        onConfirm={() => open?.type === 'revoke' && revoke.mutate({ path: { org, id: open.credential.id } })}
      />
      <FailureDialog
        credential={open?.type === 'failure' ? open.credential : undefined}
        onOpenChange={(o) => !o && close()}
      />
    </section>
  );
}

function Status({ credential: c, onFailure }: { credential: Credential; onFailure: () => void }) {
  if (c.status === 'active') return <span title={dateTime(c.expires_at)}>{untilLabel(c.expires_at)}</span>;
  if (c.status === 'revoking') return <Tag variant="quiet">收回中</Tag>;
  return (
    <button
      type="button"
      className={styles.failTag}
      onClick={onFailure}
      aria-label={`查看 ${c.username} 的失败原因`}
    >
      <Tag variant="danger">收回失败</Tag>
    </button>
  );
}

/** Why dropping the account failed; EnvArk keeps trying. */
function FailureDialog({
  credential: c,
  onOpenChange,
}: {
  credential?: Credential;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog
      open={c !== undefined}
      onOpenChange={onOpenChange}
      title={c ? `收回失败：${c.username}` : ''}
      width={520}
      actions={
        <Button variant="primary" size="lg" onClick={() => onOpenChange(false)}>
          关闭
        </Button>
      }
    >
      {c && (
        <dl className={styles.fixed}>
          <dt>原因</dt>
          <dd>
            {c.error ? (gatewayProblem(c.error.detail) ?? dbMessage(c.error.code, c.error.detail)) : EMPTY}
          </dd>
          {c.error?.detail && (
            <>
              <dt>数据库返回</dt>
              <dd className={styles.answer}>{c.error.detail}</dd>
            </>
          )}
          <dt>重试</dt>
          <dd>每 5 分钟重试一次，直到删除账号</dd>
        </dl>
      )}
    </Dialog>
  );
}
