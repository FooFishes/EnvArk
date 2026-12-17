import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  useSuspenseQuery,
} from '@tanstack/react-query';
import clsx from 'clsx';
import { HardDrive } from 'lucide-react';
import { type ReactNode, useEffect, useId, useRef, useState } from 'react';
import {
  clearBackupPublicKeyMutation,
  deleteBackupTargetMutation,
  getBackupOptions,
  getBackupQueryKey,
  getBackupStatusQueryKey,
  getOrgAccessOptions,
  listBackupSnapshotsInfiniteOptions,
  listBackupSnapshotsInfiniteQueryKey,
  startBackupMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Overview, Snapshot, Target } from '@/api/gen/types.gen';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { ListSearch, matchesFilter, useListState } from '@/features/lists/list';
import { permission } from '@/features/session/session';
import { errorMessage, messageFor } from '@/lib/errors';
import { bytes, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, EmptyState, layout, Tag, useToast } from '@/ui';
import styles from './Backup.module.css';
import { day, kindLabels, shortKey, snapshotTime } from './labels';
import { PublicKeyDialog } from './PublicKeyDialog';
import { RetentionDialog } from './RetentionDialog';
import { TargetDialog } from './TargetDialog';

/** How often the page refreshes while a snapshot is being taken. */
const POLL_MS = 2000;

type Open =
  | { type: 'target'; target?: Target }
  | { type: 'remove'; target: Target }
  | { type: 'key' }
  | { type: 'clearKey' }
  | { type: 'retention' }
  | null;

/** 备份与恢复: storage targets, the backup public key and schedule, and the snapshots. */
export function BackupPage({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const path = { org };
  const { data: access } = useQuery(getOrgAccessOptions({ path }));
  const edit = permission(access, 'instance.backup') === 'edit';
  const { data } = useSuspenseQuery({
    ...getBackupOptions({ path }),
    refetchInterval: (q) => (q.state.data?.running ? POLL_MS : false),
  });
  const [open, setOpen] = useState<Open>(null);
  const close = () => setOpen(null);

  const refresh = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: getBackupQueryKey({ path }) }),
      qc.invalidateQueries({ queryKey: listBackupSnapshotsInfiniteQueryKey({ path }) }),
      qc.invalidateQueries({ queryKey: getBackupStatusQueryKey({ path }) }),
    ]);

  // When a snapshot finishes, its rows and the notice above the page change.
  const wasRunning = useRef(data.running);
  useEffect(() => {
    if (wasRunning.current && !data.running) void refresh();
    wasRunning.current = data.running;
  });

  const start = useMutation({
    ...startBackupMutation(),
    onSuccess: () => {
      toast('已开始备份');
      void refresh();
    },
  });
  const remove = useMutation({
    ...deleteBackupTargetMutation(),
    onSuccess: (_, v) => {
      const name = open?.type === 'remove' ? open.target.name : '';
      close();
      toast(`已移除存储目标 ${name}`);
      void qc.invalidateQueries({ queryKey: getBackupQueryKey({ path: { org: v.path.org } }) });
    },
  });
  const clearKey = useMutation({
    ...clearBackupPublicKeyMutation(),
    onSuccess: () => {
      close();
      toast('已清除备份公钥');
      void qc.invalidateQueries({ queryKey: getBackupQueryKey({ path }) });
    },
  });

  const action = edit ? (
    <Button
      variant="primary"
      pending={start.isPending || data.running}
      disabled={data.targets.length === 0}
      onClick={() => start.mutate({ path })}
    >
      立即备份
    </Button>
  ) : (
    <Tag variant="weak">只读</Tag>
  );

  return (
    <InstanceFrame org={org} current="backup" action={action}>
      {start.isError && (
        <p role="alert" className={styles.alert}>
          {errorMessage(start.error)}
        </p>
      )}
      <div className={styles.top}>
        <Targets
          targets={data.targets}
          edit={edit}
          onAdd={() => setOpen({ type: 'target' })}
          onChange={(target) => setOpen({ type: 'target', target })}
          onRemove={(target) => {
            remove.reset();
            setOpen({ type: 'remove', target });
          }}
        />
        <KeyAndSchedule
          overview={data}
          edit={edit}
          onSet={() => setOpen({ type: 'key' })}
          onClear={() => {
            clearKey.reset();
            setOpen({ type: 'clearKey' });
          }}
          onRetention={() => setOpen({ type: 'retention' })}
        />
      </div>
      <Snapshots org={org} polling={data.running} />

      {edit && (
        <>
          <TargetDialog
            key={open?.type === 'target' ? (open.target?.id ?? 'new') : 'closed'}
            org={org}
            open={open?.type === 'target'}
            target={open?.type === 'target' ? open.target : undefined}
            onOpenChange={(o) => !o && close()}
          />
          <PublicKeyDialog
            org={org}
            open={open?.type === 'key'}
            overview={data}
            onOpenChange={(o) => !o && close()}
          />
          <RetentionDialog
            org={org}
            open={open?.type === 'retention'}
            current={data.retention}
            version={data.retention_version}
            onOpenChange={(o) => !o && close()}
          />
          <ConfirmDialog
            open={open?.type === 'remove'}
            onOpenChange={(o) => !o && close()}
            title={open?.type === 'remove' ? `移除存储目标 ${open.target.name}？` : ''}
            description="已推送到这里的快照保留在原处，之后的快照不再推送到这里。"
            confirmLabel="移除"
            danger
            pending={remove.isPending}
            error={remove.isError ? errorMessage(remove.error) : undefined}
            onConfirm={() =>
              open?.type === 'remove' && remove.mutate({ path: { org, target: open.target.id } })
            }
          />
          <ConfirmDialog
            open={open?.type === 'clearKey'}
            onOpenChange={(o) => !o && close()}
            title="清除备份公钥？"
            description="之后的快照只由根密钥加密；已有快照仍需对应私钥才能恢复。"
            confirmLabel="清除"
            danger
            pending={clearKey.isPending}
            error={clearKey.isError ? errorMessage(clearKey.error) : undefined}
            onConfirm={() => clearKey.mutate({ path })}
          />
        </>
      )}
    </InstanceFrame>
  );
}

function Targets({
  targets,
  edit,
  onAdd,
  onChange,
  onRemove,
}: {
  targets: Target[];
  edit: boolean;
  onAdd: () => void;
  onChange: (t: Target) => void;
  onRemove: (t: Target) => void;
}) {
  const titleId = useId();
  return (
    <section className={styles.section} aria-labelledby={titleId}>
      <div className={styles.sectionHead}>
        <h2 id={titleId} className={styles.sectionTitle}>
          存储目标
        </h2>
        {targets.length > 0 && <span className={styles.meta}>{targets.length} 个</span>}
        <span className={layout.spacer} />
        {edit && targets.length > 0 && (
          <Button variant="secondary" size="sm" onClick={onAdd}>
            添加存储目标
          </Button>
        )}
      </div>
      {targets.length === 0 ? (
        <div className={styles.empty}>
          <EmptyState
            icon={<HardDrive size={22} strokeWidth={1.8} />}
            title="暂无存储目标"
            action={
              edit && (
                <Button variant="primary" size="lg" onClick={onAdd}>
                  添加存储目标
                </Button>
              )
            }
          />
        </div>
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, layout.dense, styles.table)}>
            <thead>
              <tr>
                <th scope="col" className={styles.colName}>
                  名称
                </th>
                <th scope="col" className={styles.colKind}>
                  类型
                </th>
                <th scope="col">位置</th>
                {edit && (
                  <th scope="col" className={styles.colActions}>
                    <span className="sr-only">操作</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {targets.map((t) => (
                <tr key={t.id}>
                  <th scope="row" className={styles.name}>
                    {t.name}
                  </th>
                  <td>{kindLabels[t.kind]}</td>
                  <td className={styles.value} title={t.location}>
                    {t.location}
                  </td>
                  {edit && (
                    <td>
                      <div className={styles.rowActions}>
                        <Button size="sm" aria-label={`修改 ${t.name}`} onClick={() => onChange(t)}>
                          修改
                        </Button>
                        <Button
                          size="sm"
                          variant="dangerText"
                          aria-label={`移除 ${t.name}`}
                          onClick={() => onRemove(t)}
                        >
                          移除
                        </Button>
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function KeyAndSchedule({
  overview,
  edit,
  onSet,
  onClear,
  onRetention,
}: {
  overview: Overview;
  edit: boolean;
  onSet: () => void;
  onClear: () => void;
  onRetention: () => void;
}) {
  const titleId = useId();
  const key = overview.public_key;
  return (
    <section className={styles.section} aria-labelledby={titleId}>
      <div className={styles.sectionHead}>
        <h2 id={titleId} className={styles.sectionTitle}>
          备份公钥与计划
        </h2>
        <span className={layout.spacer} />
        {edit && key && (
          <Button variant="dangerText" size="sm" onClick={onClear}>
            清除备份公钥
          </Button>
        )}
        {edit && (
          <Button variant="secondary" size="sm" onClick={onSet}>
            {key ? '更换备份公钥' : '设置备份公钥'}
          </Button>
        )}
      </div>
      <dl className={styles.props}>
        <dt>备份公钥</dt>
        <dd>
          {key ? (
            <>
              <span className={styles.mono} title={key}>
                {shortKey(key)}
              </span>
              {overview.public_key_set_at && (
                <span className={styles.meta}>{day(overview.public_key_set_at)}添加</span>
              )}
            </>
          ) : (
            EMPTY
          )}
        </dd>
        {key && (
          <>
            <dt>对应私钥</dt>
            <dd>不在服务端保存</dd>
          </>
        )}
        <dt>频率</dt>
        <dd>每 {overview.interval_hours} 小时</dd>
        <dt>下一次快照</dt>
        <dd>{overview.next_at ? snapshotTime(overview.next_at) : EMPTY}</dd>
        <dt>保留份数</dt>
        <dd>
          <span>每个存储目标 {overview.retention} 份</span>
          {edit && (
            <Button variant="link" size="sm" aria-label="修改保留份数" onClick={onRetention}>
              修改
            </Button>
          )}
        </dd>
      </dl>
    </section>
  );
}

function Result({ s }: { s: Snapshot }) {
  if (s.status === 'running') return <Tag variant="quiet">进行中</Tag>;
  if (s.status === 'success' && s.pruned_at) return <Tag variant="weak">已清理</Tag>;
  if (s.status === 'success')
    return (
      <span className={styles.result}>
        <Tag>成功</Tag>
        {s.prune_error_code && (
          <span className={styles.reason}>旧快照未清理：{messageFor(s.prune_error_code)}</span>
        )}
      </span>
    );
  return (
    <span className={styles.result}>
      <Tag variant="danger">失败</Tag>
      {s.error_code && <span className={styles.reason}>{messageFor(s.error_code)}</span>}
    </span>
  );
}

function Snapshots({ org, polling }: { org: string; polling: boolean }) {
  const titleId = useId();
  const path = { org };
  const list = useInfiniteQuery({
    ...listBackupSnapshotsInfiniteOptions({ path }),
    initialPageParam: { path },
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: polling ? POLL_MS : false,
  });
  const loaded = list.data?.pages.flatMap((p) => p.snapshots) ?? [];
  const search = useListState();
  const rows = loaded.filter((s) =>
    matchesFilter(search.q, s.target_name, s.object, snapshotTime(s.started_at)),
  );

  let body: ReactNode;
  if (list.isPending) body = <p className={styles.none}>正在加载</p>;
  else if (list.isError)
    body = (
      <p role="alert" className={styles.alert}>
        {errorMessage(list.error)}
      </p>
    );
  else if (loaded.length === 0) body = <p className={styles.none}>暂无快照</p>;
  else
    body = (
      <div className={styles.scroll}>
        <table className={clsx(layout.table, layout.dense, styles.table)}>
          <thead>
            <tr>
              <th scope="col">时间</th>
              <th scope="col">大小</th>
              <th scope="col">存储目标</th>
              <th scope="col">结果</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((s) => (
              <tr key={s.id}>
                <th scope="row">{snapshotTime(s.started_at)}</th>
                <td>{s.size === undefined ? EMPTY : bytes(s.size)}</td>
                <td className={styles.value}>{s.target_name}</td>
                <td>
                  <Result s={s} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );

  return (
    <section className={styles.section} aria-labelledby={titleId}>
      <div className={styles.sectionHead}>
        <h2 id={titleId} className={styles.sectionTitle}>
          快照记录
        </h2>
      </div>
      {loaded.length > 0 && <ListSearch label="搜索快照" value={search.q} onChange={search.setQuery} />}
      {body}
      {list.hasNextPage && (
        <div className={styles.more}>
          <Button
            variant="secondary"
            size="sm"
            pending={list.isFetchingNextPage}
            onClick={() => void list.fetchNextPage()}
          >
            加载更多
          </Button>
        </div>
      )}
    </section>
  );
}
