import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { KeyRound } from 'lucide-react';
import { useState } from 'react';
import {
  deleteRotationMutation,
  listDatabasesOptions,
  listDatabasesQueryKey,
  listRotationsOptions,
  listRotationsQueryKey,
  runRotationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Rotation } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { ProjectPicker, type Selection } from '@/features/project/ProjectPicker';
import { dateTime, EMPTY, keyPath, relativeTime } from '@/lib/format';
import { Button, ConfirmDialog, Dialog, EmptyState, layout, Tag, useToast } from '@/ui';
import { useDatabaseProjects } from './access';
import { dbError, dbMessage, gatewayProblem, untilLabel } from './dbLabels';
import { PeriodDialog, RotationDialog } from './RotationDialogs';
import styles from './Sync.module.css';
import { SyncTabs } from './SyncTabs';

type Open =
  | { type: 'add' }
  | { type: 'period'; rotation: Rotation }
  | { type: 'delete'; rotation: Rotation }
  | { type: 'failure'; rotation: Rotation }
  | null;

/** 同步与轮换 › 自动轮换: the keys whose database password EnvArk changes on a schedule. */
export function RotationList({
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
  const { data, isPending } = useQuery(listRotationsOptions({ path: { org }, query: { project: names } }));
  const { data: dbs } = useQuery(listDatabasesOptions({ path: { org }, query: { project: names } }));
  const list = data?.rotations ?? [];
  const managed = (dbs?.databases ?? []).filter((d) => d.can.manage);
  const many = selection.all || names.length > 1;
  const [open, setOpen] = useState<Open>(null);
  const close = () => setOpen(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: listRotationsQueryKey({ path: { org } }) });
    void qc.invalidateQueries({ queryKey: listDatabasesQueryKey({ path: { org } }) });
  };

  const run = useMutation({
    ...runRotationMutation(),
    onSuccess: (r) => {
      toast(`已轮换 ${r.key}`);
      refresh();
    },
    onError: (err) => {
      toast(dbError(err));
      refresh();
    },
  });
  const remove = useMutation({
    ...deleteRotationMutation(),
    onSuccess: () => {
      const key = open?.type === 'delete' ? open.rotation.key : '';
      close();
      toast(`已关闭自动轮换 ${key}`);
      refresh();
    },
  });

  const add = managed.length > 0 && (
    <Button variant="primary" onClick={() => setOpen({ type: 'add' })}>
      开启自动轮换
    </Button>
  );
  const actions = list.some((r) => r.can.manage);

  const rowsShown = useList(list, (r) => [r.key, r.project, r.environment, r.database, r.username]);
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label="自动轮换" data-surface>
      <div className={styles.frameHead}>
        <SyncTabs org={org} current="rotations" projects={names} />
        {list.length > 0 && (
          <ListSearch inline label="搜索自动轮换" value={rowsShown.q} onChange={rowsShown.setQuery} />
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
          icon={<KeyRound size={22} strokeWidth={1.6} />}
          title="暂无自动轮换"
          text="按周期修改数据库账号的密码，新密码写入密钥"
          action={add || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                {many && <th scope="col">项目</th>}
                <th scope="col">密钥</th>
                <th scope="col">数据库连接</th>
                <th scope="col">账号</th>
                <th scope="col">周期</th>
                <th scope="col">下次轮换</th>
                <th scope="col" className={styles.colResult}>
                  最近一次轮换
                </th>
                {actions && (
                  <th scope="col" className={styles.colActions}>
                    <span className="sr-only">操作</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {rowsShown.rows.map((r) => (
                <tr key={r.id}>
                  {many && <td className={styles.project}>{r.project}</td>}
                  <th
                    scope="row"
                    className={styles.value}
                    title={`${r.environment} ${keyPath(r.folder, r.key)}`}
                  >
                    <span className={styles.name}>{r.environment}</span> {keyPath(r.folder, r.key)}
                  </th>
                  <td className={styles.mono}>{r.database}</td>
                  <td className={styles.mono}>{r.username}</td>
                  <td>{`${r.period_days} 天`}</td>
                  <td title={dateTime(r.next_at)}>{untilLabel(r.next_at)}</td>
                  <td>
                    <Result rotation={r} onFailure={() => setOpen({ type: 'failure', rotation: r })} />
                  </td>
                  {actions && (
                    <td>
                      {r.can.manage && (
                        <div className={styles.rowActions}>
                          <Button
                            size="sm"
                            aria-label={`立即轮换 ${r.key}`}
                            pending={run.isPending && run.variables?.path.id === r.id}
                            onClick={() => run.mutate({ path: { org, id: r.id } })}
                          >
                            立即轮换
                          </Button>
                          <Button
                            size="sm"
                            aria-label={`修改 ${r.key} 的周期`}
                            onClick={() => setOpen({ type: 'period', rotation: r })}
                          >
                            修改周期
                          </Button>
                          <Button
                            size="sm"
                            variant="dangerText"
                            aria-label={`关闭 ${r.key} 的自动轮换`}
                            onClick={() => {
                              remove.reset();
                              setOpen({ type: 'delete', rotation: r });
                            }}
                          >
                            关闭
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

      <RotationDialog
        org={org}
        open={open?.type === 'add'}
        databases={managed}
        onOpenChange={(o) => !o && close()}
      />
      <PeriodDialog
        org={org}
        rotation={open?.type === 'period' ? open.rotation : undefined}
        onClose={close}
      />
      <ConfirmDialog
        open={open?.type === 'delete'}
        onOpenChange={(o) => !o && close()}
        title={open?.type === 'delete' ? `关闭 ${open.rotation.key} 的自动轮换？` : ''}
        description="数据库中的密码与密钥的值保持不变，之后可以手动修改这条密钥。"
        confirmLabel="关闭"
        danger
        pending={remove.isPending}
        error={remove.isError ? dbError(remove.error) : undefined}
        onConfirm={() => open?.type === 'delete' && remove.mutate({ path: { org, id: open.rotation.id } })}
      />
      <FailureDialog
        rotation={open?.type === 'failure' ? open.rotation : undefined}
        onOpenChange={(o) => !o && close()}
      />
    </section>
  );
}

function Result({ rotation: r, onFailure }: { rotation: Rotation; onFailure: () => void }) {
  const at = r.last_rotated_at ? relativeTime(r.last_rotated_at) : EMPTY;
  if (r.status === 'success')
    return (
      <span className={styles.result}>
        <Tag>成功</Tag>
        <span className={styles.meta}>{at}</span>
      </span>
    );
  return (
    <span className={styles.result}>
      <button
        type="button"
        className={styles.failTag}
        onClick={onFailure}
        aria-label={`查看 ${r.key} 的失败原因`}
      >
        <Tag variant="danger">失败</Tag>
      </button>
      <span className={styles.meta}>{at}</span>
    </span>
  );
}

/** Why the last rotation failed, and when it is tried again. */
function FailureDialog({
  rotation: r,
  onOpenChange,
}: {
  rotation?: Rotation;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog
      open={r !== undefined}
      onOpenChange={onOpenChange}
      title={r ? `轮换失败：${r.key}` : ''}
      width={520}
      actions={
        <Button variant="primary" size="lg" onClick={() => onOpenChange(false)}>
          关闭
        </Button>
      }
    >
      {r && (
        <dl className={styles.fixed}>
          <dt>原因</dt>
          <dd>
            {r.error ? (gatewayProblem(r.error.detail) ?? dbMessage(r.error.code, r.error.detail)) : EMPTY}
          </dd>
          {r.error?.detail && (
            <>
              <dt>数据库返回</dt>
              <dd className={styles.answer}>{r.error.detail}</dd>
            </>
          )}
          <dt>下次重试</dt>
          <dd>{untilLabel(r.next_at)}</dd>
        </dl>
      )}
    </Dialog>
  );
}
